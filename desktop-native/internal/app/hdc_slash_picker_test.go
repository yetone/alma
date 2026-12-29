package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func newTestHdcSlashRig(t *testing.T, agent, text string, atts []*hdcAtt, own, mentions []herdr.SlashCommand) (*App, *hdcDraft, *ui.Tester) {
	t.Helper()
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	a := New()
	t.Cleanup(a.Close)

	p := theme.Light()
	pane := herdr.ChatPane{ID: "p1", Agent: agent, Cwd: "/w", AgentStatus: "idle"}
	s := &hdcState{panes: map[string]*hdcPaneSt{}, drafts: map[string]*hdcDraft{}}
	ps := &hdcPaneSt{
		key:           "local:p1",
		focusComposer: true,
		sel:           &hdcSel{HostID: "local", Backend: herdr.NewChatBackend("local", "http://127.0.0.1:1"), Pane: pane},
	}
	d := s.draft(ps.key)
	d.text = text
	d.atts = atts
	d.own, d.ownFor, d.ownAt = own, agent, time.Now()
	d.mentions, d.mentionsFor, d.mentionsAt = mentions, agent, time.Now()
	d.picker.askFor, d.picker.askAt = "local\x00"+agent+"\x00/w", time.Now()

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(640).Padding(16).Background(p.Background).Children(func() {
			a.hdcComposer(c, p, s, ps, herdr.ChatState{})
		})
	}, 672, 360)
	return a, d, tt
}

func TestHdcSlashPickerNonEmptyComposer(t *testing.T) {
	att := &hdcAtt{id: "att-1", name: "shot.png", path: "/uploads/shot.png"}
	skill := []herdr.SlashCommand{{Name: "skill:review", Description: "Review changes", Source: "skill"}}

	t.Run("with attachment and lone slash", func(t *testing.T) {
		_, d, tt := newTestHdcSlashRig(t, "claude", "/", []*hdcAtt{att}, skill, nil)
		tt.Frame()
		tt.Frame()
		if !tt.HasText("/compact") {
			t.Fatalf("expected slash picker open with attachment, texts=%q", tt.Texts())
		}
		if !tt.HasText("/skill:review") {
			t.Fatalf("expected custom skill in picker with attachment, texts=%q", tt.Texts())
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if d.text != "/compact " {
			t.Fatalf("after Enter d.text = %q, want %q", d.text, "/compact ")
		}
		if len(d.atts) != 1 || d.atts[0] != att {
			t.Fatalf("attachments mutated: %+v", d.atts)
		}
	})

	t.Run("with attachment and preceding text preserves both", func(t *testing.T) {
		_, d, tt := newTestHdcSlashRig(t, "claude", "explain this /skill:re", []*hdcAtt{att}, skill, nil)
		tt.Frame()
		tt.Frame()
		if !tt.HasText("/skill:review") {
			t.Fatalf("expected slash picker open for mid-sentence query with attachment, texts=%q", tt.Texts())
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if d.text != "explain this /skill:review " {
			t.Fatalf("after Enter d.text = %q, want %q", d.text, "explain this /skill:review ")
		}
		if len(d.atts) != 1 || d.atts[0] != att {
			t.Fatalf("attachments mutated: %+v", d.atts)
		}
	})

	t.Run("preceding text preserves prefix on selection", func(t *testing.T) {
		_, d, tt := newTestHdcSlashRig(t, "claude", "hello /co", nil, nil, nil)
		tt.Frame()
		tt.Frame()
		if !tt.HasText("/compact") {
			t.Fatalf("expected slash picker open for preceding text, texts=%q", tt.Texts())
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if d.text != "hello /compact " {
			t.Fatalf("after Enter d.text = %q, want %q", d.text, "hello /compact ")
		}
		// Trailing space closes the picker on the next frame.
		tt.Frame()
		if tt.HasText("/compact") && tt.HasText("/context") {
			t.Fatalf("expected slash picker closed after selection, texts=%q", tt.Texts())
		}
	})

	t.Run("multiline text opens picker after newline", func(t *testing.T) {
		_, d, tt := newTestHdcSlashRig(t, "claude", "first line\n/rev", nil, nil, nil)
		tt.Frame()
		tt.Frame()
		if !tt.HasText("/review") {
			t.Fatalf("expected slash picker open after newline, texts=%q", tt.Texts())
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if d.text != "first line\n/review " {
			t.Fatalf("after Enter d.text = %q, want %q", d.text, "first line\n/review ")
		}
	})

	t.Run("full-width CJK space opens picker and preserves prefix", func(t *testing.T) {
		_, d, tt := newTestHdcSlashRig(t, "claude", "请看\u3000/rev", nil, nil, nil)
		tt.Frame()
		tt.Frame()
		if !tt.HasText("/review") {
			t.Fatalf("expected slash picker open after full-width space, texts=%q", tt.Texts())
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if d.text != "请看\u3000/review " {
			t.Fatalf("after Enter d.text = %q, want %q", d.text, "请看\u3000/review ")
		}
	})

	t.Run("false positives do not open picker", func(t *testing.T) {
		for _, text := range []string{
			"foo/bar",
			"open src/main.go",
			"see https://example.com/compact",
			"check /usr/local/bin",
			"/tmp/me/shot.png",
			"hello /compact now",
		} {
			_, _, tt := newTestHdcSlashRig(t, "claude", text, nil, nil, nil)
			tt.Frame()
			tt.Frame()
			if tt.HasText("Commands") {
				t.Errorf("text %q unexpectedly opened slash picker, texts=%q", text, tt.Texts())
			}
		}
	})

	t.Run("coexists with codex dollar mention picker", func(t *testing.T) {
		mentions := []herdr.SlashCommand{{Name: "pdf", Description: "Read PDFs", Source: "skill"}}

		_, d1, tt1 := newTestHdcSlashRig(t, "codex", "use $pdf /co", nil, nil, mentions)
		tt1.Frame()
		tt1.Frame()
		if !tt1.HasText("/compact") {
			t.Fatalf("expected slash picker after $mention, texts=%q", tt1.Texts())
		}
		tt1.Key(0, ui.KeyEnter)
		tt1.Frame()
		if d1.text != "use $pdf /compact " {
			t.Fatalf("after Enter d.text = %q, want %q", d1.text, "use $pdf /compact ")
		}

		_, d2, tt2 := newTestHdcSlashRig(t, "codex", "use /compact $p", nil, nil, mentions)
		tt2.Frame()
		tt2.Frame()
		if !tt2.HasText("$pdf") {
			t.Fatalf("expected $ mention picker after /command, texts=%q", tt2.Texts())
		}
		tt2.Key(0, ui.KeyEnter)
		tt2.Frame()
		if d2.text != "use /compact $pdf " {
			t.Fatalf("after Enter d.text = %q, want %q", d2.text, "use /compact $pdf ")
		}
	})

	t.Run("coexists with claude at mention picker", func(t *testing.T) {
		mentions := []herdr.SlashCommand{{Name: "reviewer", Description: "Reviews code", Source: "agent"}}

		_, d, tt := newTestHdcSlashRig(t, "claude", "ask @agent-reviewer /re", nil, nil, mentions)
		tt.Frame()
		tt.Frame()
		if !tt.HasText("/review") {
			t.Fatalf("expected slash picker after @mention, texts=%q", tt.Texts())
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if d.text != "ask @agent-reviewer /review " {
			t.Fatalf("after Enter d.text = %q, want %q", d.text, "ask @agent-reviewer /review ")
		}
	})

	t.Run("clicking picker row preserves preceding text and attachments", func(t *testing.T) {
		_, d, tt := newTestHdcSlashRig(t, "claude", "please check /re", []*hdcAtt{att}, nil, nil)
		tt.Frame()
		tt.Frame()
		if !tt.HasText("/review") {
			t.Fatalf("expected slash picker open, texts=%q", tt.Texts())
		}
		if err := tt.Click("/review"); err != nil {
			t.Fatalf("click /review: %v", err)
		}
		tt.Frame()
		if d.text != "please check /review " {
			t.Fatalf("after Click d.text = %q, want %q", d.text, "please check /review ")
		}
		if len(d.atts) != 1 || d.atts[0] != att {
			t.Fatalf("attachments mutated: %+v", d.atts)
		}
	})

	t.Run("escape dismisses mid-sentence picker without clearing text", func(t *testing.T) {
		_, d, tt := newTestHdcSlashRig(t, "claude", "hello /co", []*hdcAtt{att}, nil, nil)
		tt.Frame()
		tt.Frame()
		if !tt.HasText("/compact") {
			t.Fatalf("expected slash picker open, texts=%q", tt.Texts())
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if !d.closed || d.closedAt != "hello /co" {
			t.Fatalf("expected picker closed at %q, got closed=%v closedAt=%q", "hello /co", d.closed, d.closedAt)
		}
		if d.text != "hello /co" || len(d.atts) != 1 {
			t.Fatalf("escape mutated draft: text=%q atts=%d", d.text, len(d.atts))
		}
	})

	t.Run("escape dismissal resets when typing another slash query", func(t *testing.T) {
		_, d, tt := newTestHdcSlashRig(t, "claude", "hello /co", nil, skill, nil)
		tt.Frame()
		tt.Frame()
		if !tt.HasText("/compact") {
			t.Fatalf("expected slash picker open, texts=%q", tt.Texts())
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if !d.closed {
			t.Fatalf("expected picker dismissed after Escape")
		}
		tt.Type(" more /sk")
		tt.Frame()
		tt.Frame()
		if d.closed {
			t.Fatalf("expected d.closed reset after typing new text")
		}
		if !tt.HasText("/skill:review") {
			t.Fatalf("expected new slash picker open for /sk, texts=%q", tt.Texts())
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if d.text != "hello /co more /skill:review " {
			t.Fatalf("after Enter d.text = %q, want %q", d.text, "hello /co more /skill:review ")
		}
	})

	t.Run("query narrowing resets stale selection index", func(t *testing.T) {
		_, d, tt := newTestHdcSlashRig(t, "claude", "/", nil, nil, nil)
		tt.Frame()
		tt.Frame()
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		if d.sel != 2 {
			t.Fatalf("expected d.sel=2 after two Down keys, got %d", d.sel)
		}
		tt.Type("cl")
		tt.Frame()
		if d.sel != 0 {
			t.Fatalf("expected d.sel reset to 0 on query change, got %d", d.sel)
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if d.text != "/clear " {
			t.Fatalf("after narrowing to cl and Enter d.text = %q, want %q", d.text, "/clear ")
		}
	})

	t.Run("mid-text and leading caret completion preserves trailing text and caret", func(t *testing.T) {
		cases := []struct {
			name      string
			text      string
			caret     int
			wantShown string
			wantText  string
			wantCaret int
		}{
			{"before existing text", "/rev fix this", 4, "/review", "/review fix this", len("/review ")},
			{"mid-sentence", "hello /co world", 9, "/compact", "hello /compact world", len("hello /compact ")},
			{"before newline", "hello /co\nline 2", 9, "/compact", "hello /compact \nline 2", len("hello /compact ")},
			{"CJK prefix and suffix", "请看 /rev 这段代码", utf8.RuneCountInString("请看 /rev"), "/review", "请看 /review 这段代码", utf8.RuneCountInString("请看 /review ")},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, d, tt := newTestHdcSlashRig(t, "claude", tc.text, nil, nil, nil)
				d.caret = tc.caret
				tt.Frame()
				tt.Frame()
				if !tt.HasText(tc.wantShown) {
					t.Fatalf("expected %q in picker for %q at caret %d, texts=%q", tc.wantShown, tc.text, tc.caret, tt.Texts())
				}
				tt.Key(0, ui.KeyEnter)
				tt.Frame()
				tt.Frame()
				if d.text != tc.wantText {
					t.Fatalf("after Enter d.text = %q, want %q", d.text, tc.wantText)
				}
				// Typing right after Enter must insert at wantCaret, proving caret synced there.
				tt.Type("X")
				tt.Frame()
				runes := []rune(tc.wantText)
				wantAfterType := string(runes[:tc.wantCaret]) + "X" + string(runes[tc.wantCaret:])
				if d.text != wantAfterType {
					t.Fatalf("typing after pick produced %q, want %q (caret %d)", d.text, wantAfterType, tc.wantCaret)
				}
			})
		}
	})

	t.Run("caret away from slash or inside path does not open picker", func(t *testing.T) {
		// Moving caret left out of "hello /co|" to "hello| /co" closes the picker.
		_, d, tt := newTestHdcSlashRig(t, "claude", "hello /co", nil, nil, nil)
		tt.Frame()
		tt.Frame()
		if !d.pop.open || !tt.HasText("/compact") {
			t.Fatalf("expected picker open at end of %q, texts=%q", d.text, tt.Texts())
		}
		for range 4 {
			tt.Key(0, ui.KeyLeft)
		}
		tt.Frame()
		if d.pop.open || tt.HasText("/compact") {
			t.Fatalf("expected picker closed after moving caret before /co, open=%v texts=%q", d.pop.open, tt.Texts())
		}
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		if tt.HasText("Commands") {
			t.Fatalf("expected picker fully dismissed after fade, texts=%q", tt.Texts())
		}

		// Caret placed inside a file path never opens the picker.
		for _, tc := range []struct {
			text  string
			caret int
		}{
			{"/Users/me/shot.png", 6},
			{"/Users/me/shot.png", 3},
			{"/Users/me/shot.png", 1},
		} {
			_, dp, ttp := newTestHdcSlashRig(t, "claude", tc.text, nil, nil, nil)
			dp.caret = tc.caret
			ttp.Frame()
			ttp.Frame()
			if dp.pop.open || ttp.HasText("Commands") {
				t.Errorf("%q at caret %d unexpectedly opened slash picker, texts=%q", tc.text, tc.caret, ttp.Texts())
			}
		}
	})

	t.Run("non-empty text selection does not open picker", func(t *testing.T) {
		_, _, tt := newTestHdcSlashRig(t, "claude", "/co", nil, nil, nil)
		tt.Frame()
		tt.Frame()
		if !tt.HasText("/compact") {
			t.Fatalf("expected picker open before Cmd+A")
		}
		tt.Key(ui.Cmd, ui.KeyA)
		tt.Frame()
		tt.Frame()
		if tt.HasText("/compact") {
			t.Fatalf("expected picker closed with active text selection, texts=%q", tt.Texts())
		}
	})

	t.Run("alma /side only appears at start without attachments", func(t *testing.T) {
		runSide := func(text string, atts []*hdcAtt) bool {
			t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
			a := New()
			defer a.Close()
			a.current, a.cv.page = "", "/agents"
			p := theme.Light()
			pane := herdr.ChatPane{ID: "p1", Agent: "claude", SessionAgent: "claude", SessionKind: "id", SessionID: "s1", Cwd: "/w", AgentStatus: "idle"}
			sel := &hdcSel{HostID: "local", Backend: herdr.NewChatBackend("local", "http://127.0.0.1:1"), Pane: pane}
			hdcTestSelect = func(*App) *hdcSel { return sel }
			defer func() { hdcTestSelect = nil }()

			s := &hdcState{panes: map[string]*hdcPaneSt{}, drafts: map[string]*hdcDraft{}}
			ps := &hdcPaneSt{key: "local:p1", focusComposer: true, sel: sel}
			d := s.draft(ps.key)
			d.text = text
			d.atts = atts
			d.ownFor, d.ownAt = "claude", time.Now()
			d.mentionsFor, d.mentionsAt = "claude", time.Now()
			d.picker.askFor, d.picker.askAt = "local\x00claude\x00/w", time.Now()

			tt := ui.NewTester(func(c *ui.Context) {
				ui.Column(c).Width(640).Padding(16).Background(p.Background).Children(func() {
					a.hdcComposer(c, p, s, ps, herdr.ChatState{})
				})
			}, 672, 360)
			tt.Frame()
			tt.Frame()
			return tt.HasText("/side")
		}
		if !runSide("/si", nil) {
			t.Fatalf("expected /side offered on leading /si with no attachments")
		}
		if !runSide("   /si", nil) {
			t.Fatalf("expected /side offered after leading spaces with no attachments")
		}
		if runSide("/si", []*hdcAtt{att}) {
			t.Fatalf("expected /side hidden when attachments are present")
		}
		if runSide("hello /si", nil) {
			t.Fatalf("expected /side hidden when preceding text is present")
		}
	})

	t.Run("submitting with attachment or preceding text after pick or escape sends prompt", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			text     string
			atts     []*hdcAtt
			escape   bool
			wantSent string
		}{
			{"attachment + text + skill", "explain this /skill:re", []*hdcAtt{att}, false, "/uploads/shot.png explain this /skill:review"},
			{"attachment + lone skill", "/skill:re", []*hdcAtt{att}, false, "/uploads/shot.png /skill:review"},
			{"escape then enter submits raw text", "hello /co", nil, true, "hello /co"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
				var mu sync.Mutex
				var prompts []string
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					if strings.HasSuffix(r.URL.Path, "/rpc") {
						var body struct {
							Method string         `json:"method"`
							Params map[string]any `json:"params"`
						}
						_ = json.NewDecoder(r.Body).Decode(&body)
						if body.Method == "agent.prompt" {
							if txt, _ := body.Params["text"].(string); txt != "" {
								mu.Lock()
								prompts = append(prompts, txt)
								mu.Unlock()
							}
						}
						_, _ = w.Write([]byte(`{"ok":true}`))
						return
					}
					_, _ = w.Write([]byte(`{}`))
				}))
				defer srv.Close()

				a := New()
				defer a.Close()
				ch := make(chan func(), 64)
				a.post = func(fn func()) { ch <- fn }
				p := theme.Light()
				pane := herdr.ChatPane{ID: "p1", Agent: "claude", SessionAgent: "claude", SessionKind: "id", Cwd: "/w", AgentStatus: "idle"}
				sel := &hdcSel{HostID: "local", Backend: herdr.NewChatBackend("local", srv.URL), Pane: pane}
				s := &hdcState{store: herdr.NewChatStore(sel.Backend, pane.ID), panes: map[string]*hdcPaneSt{}, drafts: map[string]*hdcDraft{}}
				ps := &hdcPaneSt{key: "local:p1", focusComposer: true, sel: sel}
				d := s.draft(ps.key)
				d.text = tc.text
				d.atts = append([]*hdcAtt(nil), tc.atts...)
				d.own, d.ownFor, d.ownAt = skill, "claude", time.Now()
				d.mentionsFor, d.mentionsAt = "claude", time.Now()
				d.picker.askFor, d.picker.askAt = "local\x00claude\x00/w", time.Now()

				tt := ui.NewTester(func(c *ui.Context) {
					ui.Column(c).Width(640).Padding(16).Background(p.Background).Children(func() {
						a.hdcComposer(c, p, s, ps, herdr.ChatState{})
					})
				}, 672, 360)
				tt.Frame()
				tt.Frame()

				if tc.escape {
					tt.Key(0, ui.KeyEscape)
					tt.Frame()
				} else {
					tt.Key(0, ui.KeyEnter)
					tt.Frame()
					tt.Frame()
				}
				// Now submit with Enter.
				tt.Key(0, ui.KeyEnter)
				tt.Frame()

				deadline := time.Now().Add(3 * time.Second)
				for ps.sent == 0 && time.Now().Before(deadline) {
					select {
					case fn := <-ch:
						fn()
					case <-time.After(10 * time.Millisecond):
					}
				}
				if ps.sent != 1 {
					t.Fatalf("expected ps.sent=1, got %d (d.text=%q d.err=%q)", ps.sent, d.text, d.err)
				}
				mu.Lock()
				got := append([]string(nil), prompts...)
				mu.Unlock()
				if len(got) != 1 || got[0] != tc.wantSent {
					t.Fatalf("sent prompts = %q, want [%q]", got, tc.wantSent)
				}
				if d.text != "" || len(d.atts) != 0 {
					t.Fatalf("draft not cleared after send: text=%q atts=%d", d.text, len(d.atts))
				}
			})
		}
	})
}

func TestHdsLazyComposerSlashPickerNonEmpty(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	a := New()
	defer a.Close()

	p := theme.Light()
	att := &hdcAtt{id: "att-1", name: "spec.md", path: "/uploads/spec.md"}
	own := []herdr.SlashCommand{{Name: "exa:search", Description: "Search web via Exa", Source: "command"}}

	newLazy := func(text string, atts []*hdcAtt) (*hdcDraft, *ui.Tester) {
		pane := herdr.ChatPane{ID: "", Agent: "claude", Cwd: "/w"}
		ownKey := "claude\x00/w"
		d := &hdcDraft{
			text:        text,
			atts:        atts,
			caret:       -1,
			hov:         -1,
			focus:       true,
			own:         own,
			ownFor:      ownKey,
			ownAt:       time.Now(),
			mentionsFor: ownKey,
			mentionsAt:  time.Now(),
		}
		cr := &hdsCreating{
			id:     "creating:test",
			host:   "local",
			agent:  herdr.AgentKind("claude"),
			cwd:    "/w",
			lazy:   true,
			draft:  d,
			launch: &hdsLaunch{agent: herdr.AgentKind("claude"), host: "local", asked: true, loaded: true},
		}
		ps := &hdcPaneSt{
			key: "local:creating:test",
			sel: &hdcSel{HostID: "local", Backend: herdr.NewChatBackend("local", "http://127.0.0.1:1"), Pane: pane},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(640).Padding(16).Background(p.Background).Children(func() {
				a.hdsLazyComposer(c, p, hdsSel{}, cr, ps, pane)
			})
		}, 672, 360)
		return d, tt
	}

	d, tt := newLazy("please check /exa", []*hdcAtt{att})
	tt.Frame()
	tt.Frame()
	if !tt.HasText("/exa:search") {
		t.Fatalf("expected lazy composer slash picker open with text+attachment, texts=%q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if d.text != "please check /exa:search " {
		t.Fatalf("lazy composer after Enter d.text = %q, want %q", d.text, "please check /exa:search ")
	}
	if len(d.atts) != 1 || d.atts[0] != att {
		t.Fatalf("lazy composer attachments mutated: %+v", d.atts)
	}

	// Mid-text caret completion in lazy composer preserves trailing text and attachments.
	d2, tt2 := newLazy("please /exa this", []*hdcAtt{att})
	d2.caret = len("please /exa")
	tt2.Frame()
	tt2.Frame()
	if !tt2.HasText("/exa:search") {
		t.Fatalf("expected lazy composer mid-text slash picker open, texts=%q", tt2.Texts())
	}
	tt2.Key(0, ui.KeyEnter)
	tt2.Frame()
	tt2.Frame()
	if d2.text != "please /exa:search this" {
		t.Fatalf("lazy composer mid-text after Enter d.text = %q, want %q", d2.text, "please /exa:search this")
	}
	if len(d2.atts) != 1 || d2.atts[0] != att {
		t.Fatalf("lazy composer mid-text attachments mutated: %+v", d2.atts)
	}
}
