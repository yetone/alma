package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestHdcRewindableAndBranchable(t *testing.T) {
	b := &herdr.ChatBackend{}
	// Remote computers are rewindable and branchable too: ChatBackend proxies /api/herdr/*.
	remoteClaude := &hdcSel{Backend: b, Remote: true, Pane: herdr.ChatPane{Agent: "claude"}}
	if !hdcRewindable(remoteClaude) {
		t.Fatal("remote claude pane should be rewindable")
	}
	if !hdcBranchable(remoteClaude) {
		t.Fatal("remote claude pane should be branchable")
	}
	// agy is rewindable but not file-branchable.
	agy := &hdcSel{Backend: b, Pane: herdr.ChatPane{Agent: "agy"}}
	if !hdcRewindable(agy) {
		t.Fatal("agy should be rewindable")
	}
	if hdcBranchable(agy) {
		t.Fatal("agy should not be branchable")
	}
	// Bare shell is neither.
	shell := &hdcSel{Backend: b, Pane: herdr.ChatPane{Agent: ""}}
	if hdcRewindable(shell) || hdcBranchable(shell) {
		t.Fatal("shell should be neither rewindable nor branchable")
	}
}

func TestUx58Ends(t *testing.T) {
	t0 := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	items := []herdr.ChatItem{
		{ID: "u1", Kind: herdr.KindUser, Text: "first", Time: t0},
		{ID: "a1", Kind: herdr.KindAssistant, Text: "checking...", Time: t0.Add(2 * time.Second)},
		{ID: "t1", Kind: herdr.KindTool, Time: t0.Add(5 * time.Second)},
		{ID: "a2", Kind: herdr.KindAssistant, Text: "all done", Time: t0.Add(15 * time.Second)},
		{ID: "u2", Kind: herdr.KindUser, Text: "second", Time: t0.Add(30 * time.Second)},
		{ID: "q1", Kind: herdr.KindUser, Text: "queued", Queued: true, Time: t0.Add(32 * time.Second)},
		{ID: "a3", Kind: herdr.KindAssistant, Text: "reply two", Time: t0.Add(45 * time.Second)},
		{ID: "r1", Kind: herdr.KindRecap, Time: t0.Add(45 * time.Minute)},
	}
	ends := ux58Ends(items, false)
	if len(ends) != 2 {
		t.Fatalf("ends = %d, want 2", len(ends))
	}
	if ends["a2"].user == nil || ends["a2"].user.ID != "u1" {
		t.Fatalf("a2 turn user = %+v, want u1", ends["a2"].user)
	}
	if ends["a3"].user == nil || ends["a3"].user.ID != "u2" {
		t.Fatalf("a3 turn user = %+v, want u2", ends["a3"].user)
	}
	if got := ends["a3"].worked; got != 15*time.Second {
		t.Fatalf("a3 worked = %v, want 15s", got)
	}
	// One turn, one message: its Copy takes every reply the tool calls split it into.
	if got := ends["a2"].text; got != "checking...\n\nall done" {
		t.Fatalf("a2 turn text = %q", got)
	}
	if _, ok := ends["a1"]; ok {
		t.Fatal("a reply before the turn's tool calls must not end it")
	}
}

// A turn is one message: any part of it under the pointer shows its footer,
// under its last reply; its user message, or the next turn's, does not.
func TestUx58TurnHover(t *testing.T) {
	u := []herdr.ChatItem{{ID: "u1", Kind: herdr.KindUser}}
	a1 := []herdr.ChatItem{{ID: "a1", Kind: herdr.KindAssistant}}
	steps := []herdr.ChatItem{{ID: "t1", Kind: herdr.KindTool}}
	a2 := []herdr.ChatItem{{ID: "a2", Kind: herdr.KindAssistant}}
	q := []herdr.ChatItem{{ID: "q1", Kind: herdr.KindUser, Queued: true}}
	u2 := []herdr.ChatItem{{ID: "u2", Kind: herdr.KindUser}}
	build := func(hovered string) (end bool, next bool) {
		var turn bool
		for _, g := range [][]herdr.ChatItem{u, a1, steps, q, a2} {
			h := ux58TurnHover(g, g[0].ID == hovered, &turn)
			if g[0].ID == "a2" {
				end = h
			}
		}
		ux58TurnHover(u2, false, &turn)
		next = ux58TurnHover([]herdr.ChatItem{{ID: "a3", Kind: herdr.KindAssistant}}, false, &turn)
		return
	}
	for _, id := range []string{"a1", "t1", "a2"} {
		if end, next := build(id); !end || next {
			t.Fatalf("hover %s: end footer %v, next turn's %v; want true, false", id, end, next)
		}
	}
	for _, id := range []string{"", "u1"} {
		if end, _ := build(id); end {
			t.Fatalf("hover %q: end footer shown", id)
		}
	}
}

func TestUx58ReplyActionsHoverTips(t *testing.T) {
	theme.RegisterFonts()
	a := &App{}
	ps := &hdcPaneSt{
		key: "pane-1",
		sel: &hdcSel{Backend: &herdr.ChatBackend{}, Pane: herdr.ChatPane{Agent: "claude"}},
	}
	p := theme.Light()
	at := time.Date(2026, 12, 29, 13, 43, 0, 0, time.UTC)
	copyLabel := i18n.T("chat.messageMenu.copy", "Copy")
	replyLabel := i18n.T("chat.reply.action", "Reply")
	readLabel := i18n.T("chat.messageMenu.readAloud", "Read aloud")
	timeTip := fxSentAtFull(at.UTC().Format(time.RFC3339Nano))

	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(p.UI())
		ui.Column(c).Width(420).Height(200).Padding(80).Children(func() {
			reply := func() {}
			a.ux58ReplyActions(c, p, ps, "a1", "你好！长文已经整理好。", at, &herdr.ChatItem{ID: "u1"}, true, reply)
		})
	}, 420, 200)
	tt.Frame()

	hoverTip := func(t *testing.T, buttonLabel, tip string) {
		t.Helper()
		btn, ok := tt.Find(buttonLabel)
		if !ok {
			t.Fatalf("%q button not found; texts=%q", buttonLabel, tt.Texts())
		}
		tt.Move(btn.X+btn.W/2, btn.Y+btn.H/2)
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
		found := false
		for _, r := range tt.FindAll(tip) {
			if r.H < btn.H || tip == timeTip {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("no %q tooltip over %q; texts=%q", tip, buttonLabel, tt.Texts())
		}
	}

	hoverTip(t, copyLabel, copyLabel)
	hoverTip(t, replyLabel, replyLabel)
	hoverTip(t, readLabel, readLabel)
	if clock := clockTime(at.UTC().Format(time.RFC3339Nano)); clock != "" {
		hoverTip(t, clock, timeTip)
	}
}

func TestHdcCiteLocateUserMessage(t *testing.T) {
	items := []herdr.ChatItem{
		{ID: "u1", Kind: herdr.KindUser, Text: "Please align the Herdr message card actions"},
		{ID: "a1", Kind: herdr.KindAssistant, Text: "Sure, aligning Copy, Retry and Edit now."},
		{ID: "u2", Kind: herdr.KindUser, Text: "> Please align the Herdr message card actions\n\nAlso add Branch."},
	}
	idx, occ, ok := hdcCiteLocate(items, 2, "Please align the Herdr message card actions", nil)
	if !ok || idx != 0 || occ != 0 {
		t.Fatalf("locate user quote = (%d, %d, %v), want (0, 0, true)", idx, occ, ok)
	}
}
