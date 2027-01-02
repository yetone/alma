package herdr

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func chatItem(kind, text string) *herdrtranscript.Item {
	return &herdrtranscript.Item{ID: text, Kind: kind, Text: text}
}

func TestChatContentSearch(t *testing.T) {
	// Keeps the user's and the agent's words, not tools or thinking.
	got := ChatMessages([]*herdrtranscript.Item{chatItem("user", "fix the\n  login bug"), chatItem("thinking", "hmm"), chatItem("tool", "ls"), chatItem("assistant", "Done.")})
	if !slices.Equal(got, []string{"fix the login bug", "Done."}) {
		t.Fatal(got)
	}
	// The newest message holding every word, any case or accent.
	messages := []string{"the Café menu is broken", "later: the cafe MENU works now"}
	for _, c := range []struct{ q, want string }{
		{"cafe menu", "later: the cafe MENU works now"},
		{"café broken", "the Café menu is broken"},
		{"menu pizza", ""},
		{"   ", ""},
	} {
		if s, ok := FindInMessages(messages, c.q, 90); s != c.want || ok != (c.want != "") {
			t.Errorf("%q: %q %v", c.q, s, ok)
		}
	}
	// A long message cut down to the words around the match.
	long := strings.Repeat("a", 200) + " needle " + strings.Repeat("b", 200)
	s, _ := FindInMessages([]string{long}, "needle", 60)
	if !strings.HasPrefix(s, "…") || !strings.HasSuffix(s, "…") || !strings.Contains(s, "needle") || utf8.RuneCountInString(s) > 62 {
		t.Fatal(s)
	}
	// A message capped at 4000 UTF-16 units.
	if got := ChatMessages([]*herdrtranscript.Item{chatItem("user", strings.Repeat("x", 5000))}); len(got[0]) != 4000 {
		t.Fatal(len(got[0]))
	}
	// Read again only once the file changed.
	var x ChatTextIndex
	reads := 0
	read := func() ([]*herdrtranscript.Item, error) {
		reads++
		return []*herdrtranscript.Item{chatItem("user", "read "+string(rune('0'+reads)))}, nil
	}
	for _, c := range []struct {
		mtime, size int64
		want        string
	}{{1, 10, "read 1"}, {1, 10, "read 1"}, {2, 12, "read 2"}} {
		if got, _ := x.Messages("/a", c.mtime, c.size, read); !slices.Equal(got, []string{c.want}) {
			t.Fatal(got, c.want)
		}
	}
	x.Keep(map[string]bool{})
	if got, _ := x.Messages("/a", 2, 12, read); !slices.Equal(got, []string{"read 3"}) {
		t.Fatal(got)
	}
	if said, ok, _ := x.Find("/a", 2, 12, read, "READ", 90); !ok || said != (Said{Snippet: "read 3"}) || reads != 3 {
		t.Fatal(said, ok, reads)
	}
	if Fold("Ünïcödé") != "unicode" || Fold("ABC") != "abc" {
		t.Fatal(Fold("Ünïcödé"))
	}
}

func TestSearchRoute(t *testing.T) {
	dir, home := t.TempDir(), t.TempDir()
	conf := filepath.Join(home, ".claude")
	transcript := filepath.Join(conf, "projects", "-w", rtSession+".jsonl")
	os.MkdirAll(filepath.Dir(transcript), 0o755)
	lines := `{"type":"user","uuid":"u1","timestamp":"2026-12-09T01:00:00.000Z","cwd":"/w","message":{"role":"user","content":"Fix the login bug in the auth form"}}
{"type":"assistant","uuid":"a1","timestamp":"2026-12-09T01:00:01.000Z","message":{"role":"assistant","content":[{"type":"text","text":"Looking at the Café form."}]}}
`
	if err := os.WriteFile(transcript, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	r := searchRuntime(t, dir, home, conf, `{"panes":[{"pane_id":"w1:p1","tab_id":"w1:t1","workspace_id":"w1","agent":"claude","cwd":"/w","agent_session":{"agent":"claude","kind":"id","value":"`+rtSession+`"}},
		{"pane_id":"w1:p2","tab_id":"w1:t1","workspace_id":"w1","agent":null,"cwd":"/w"}]}`)
	reg := router.New("")
	s := &Service{DataDir: dir, Hub: newHub().hub, Runtime: r}
	s.Register(reg)

	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/search?q=a", "", 200), `{"hits":[]}`)
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/search?q=cafe+form", "", 200), `{"hits":[{"pane":"w1:p1","snippet":"Looking at the Café form."}]}`)
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/search?q=%20login%20BUG%20", "", 200), `{"hits":[{"pane":"w1:p1","snippet":"Fix the login bug in the auth form"}]}`)
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/search?q=pizza", "", 200), `{"hits":[]}`)
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/search?q=login+cafe", "", 200), `{"hits":[{"pane":"w1:p1","snippet":"Looking at the Café form. … Fix the login bug in the auth form","apart":true}]}`)
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/search?q=login+pizza", "", 200), `{"hits":[]}`)

	src := readNodeSource(t, "index.ts")
	for _, line := range []string{
		"app.get('/api/herdr/search', async (req: Request, res: Response) => {",
		"if (q.length < 2) return res.json({ hits: [] });",
		"res.json({ hits: await svc.searchChats(q.slice(0, 200)) });",
		"res.json({ hits: [], error: { code: 'search_failed', message: err instanceof Error ? err.message : String(err) } });",
		"const panes = ((this.hub.currentSnapshot() as { panes?: PaneSession[] } | null)?.panes ?? []).filter(p => p.agent && !this.remoteAddress(p.pane_id));",
		"const said = this.chatText.find(found.transcript.path, stat.mtimeMs, stat.size, () => found.transcript.readBefore(-1, 300).items, query);",
		"if (said) (said.apart ? apart : hits).push({ pane: p.pane_id, ...said });",
		"if (hits.length < limit) this.chatText.keep(paths);",
		"return [...hits, ...apart].slice(0, limit);",
	} {
		if !strings.Contains(src, line) {
			t.Errorf("index.ts no longer has %q", line)
		}
	}
	cs := readNodeSource(t, "content-search.ts")
	for _, line := range []string{
		"const MESSAGE_CAP = 4000;",
		"return NON_ASCII_RE.test(text) ? text.normalize('NFD').replace(/\\p{M}/gu, '').toLowerCase() : text.toLowerCase();",
		"const at = folded.length === text.length ? folded.indexOf(firstTerm) : 0;",
		"const start = Math.max(0, at - Math.floor(width / 3));",
		"return (start > 0 ? '…' : '') + text.slice(start, end).trim() + (end < text.length ? '…' : '');",
		"if (this.pieces.some(p => fold(p).includes(t))) return;",
		"Math.max(Math.floor(this.width / this.terms.length), 2 * t.length, 24)",
		"return this.pieces.reduce((out, p) => out.replace(/…$/, '') + ' … ' + p.replace(/^…/, ''));",
	} {
		if !strings.Contains(cs, line) {
			t.Errorf("content-search.ts no longer has %q", line)
		}
	}
}

// TestChatTextIndexDrops: the texts go once nobody searches, and a search
// after that reads them again.
func TestChatTextIndexDrops(t *testing.T) {
	var x ChatTextIndex
	reads := 0
	read := func() ([]*herdrtranscript.Item, error) {
		reads++
		return []*herdrtranscript.Item{{Kind: "user", Text: "Größe  one"}, {Kind: "assistant", Text: ""}, {Kind: "assistant", Text: "two\nWörter"}, {Kind: "user", Text: "three"}}, nil
	}
	find := func(q, want string) {
		t.Helper()
		if got, _, err := x.Find("/a", 1, 1, read, q, 90); err != nil || got.Snippet != want || got.Apart != strings.Contains(want, " … ") {
			t.Errorf("Find(%q) = %+v, %v; want %q", q, got, err, want)
		}
	}
	find("grosse", "")
	find("große", "Größe one")
	find("worter two", "two Wörter")
	find("three", "three")
	// In different messages: each word is shown, the newest first.
	find("one two", "two Wörter … Größe one")
	find("große one three", "three … Größe one")
	find("one four", "")
	if reads != 1 {
		t.Fatalf("read %d times", reads)
	}
	x.drop()
	if len(x.files) != 0 {
		t.Fatal("still held")
	}
	if find("three", "three"); reads != 2 {
		t.Fatalf("read %d times, want 2", reads)
	}
}

// A snippet of words apart shows each of them, however long the messages.
func TestWordsApart(t *testing.T) {
	a := newWordsApart([]string{"needle", "thread", "pin"}, 90)
	pad := strings.Repeat("hay ", 100)
	for _, text := range []string{pad + "a needle " + pad, "no such word", pad + "a pin " + pad, "a newer needle is passed over", pad + "the thread"} {
		if _, ok := a.said(); ok {
			t.Fatal("found before every word was")
		}
		a.add(text, Fold(text))
	}
	said, ok := a.said()
	if !ok || !said.Apart || !hasAll(said.Snippet, a.ts) || strings.Contains(said.Snippet, "newer") || strings.Contains(said.Snippet, "… …") || utf8.RuneCountInString(said.Snippet) > 110 {
		t.Fatalf("%+v %v", said, ok)
	}
}

// The chats with a message that holds every word come first, whatever the
// order of the panes, and the limit takes them first.
func TestSearchChatsApartLast(t *testing.T) {
	home := t.TempDir()
	conf := filepath.Join(home, ".claude")
	dir := filepath.Join(conf, "projects", "-w")
	os.MkdirAll(dir, 0o755)
	var panes []string
	for i, texts := range [][]string{{"the relay", "a timeout"}, {"a relay timeout"}, {"the relay"}, {"timeout here", "relay there"}} {
		n := string(rune('1' + i))
		id := strings.Repeat(n, 8) + "-1111-4111-8111-111111111111"
		var b strings.Builder
		for _, text := range texts {
			b.WriteString(js(obj("type", "user", "uuid", "u"+text, "cwd", "/w", "message", obj("role", "user", "content", text))) + "\n")
		}
		if err := os.WriteFile(filepath.Join(dir, id+".jsonl"), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		panes = append(panes, `{"pane_id":"w1:p`+n+`","tab_id":"w1:t`+n+`","workspace_id":"w1","agent":"claude","cwd":"/w","agent_session":{"agent":"claude","kind":"id","value":"`+id+`"}}`)
	}
	r := searchRuntime(t, t.TempDir(), home, conf, `{"panes":[`+strings.Join(panes, ",")+`]}`)
	for limit, want := range map[int]string{60: "w1:p2 w1:p1~ w1:p4~", 2: "w1:p2 w1:p1~", 1: "w1:p2"} {
		hits, err := r.SearchChats("relay timeout", limit)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, h := range hits {
			if h.Apart {
				h.Pane += "~"
			}
			got = append(got, h.Pane)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("limit %d: %v, want %s", limit, got, want)
		}
	}
}

// searchRuntime is a started runtime over the panes of snap, with Claude
// Code's sessions in conf.
func searchRuntime(t *testing.T, dir, home, conf, snap string) *Runtime {
	t.Helper()
	clock := newFakeClock()
	timers := &runtimeTimers{}
	r := NewRuntime(RuntimeOptions{
		DataDir:         dir,
		Old:             snapsClient(jobj(t, snap)),
		NoCore:          true,
		Hub:             HerdrHubOptions{Present: func(s string) bool { return s == hereSock }, Home: home, Clock: clock},
		Now:             func() float64 { return 1_800_000_000_000 },
		After:           timers.after,
		Every:           timers.everyMs,
		Getenv:          func(string) string { return "" },
		Home:            home,
		Lsof:            noLsof,
		ClaudeProcesses: noClaudes,
		ClaudeDirs:      func() []string { return []string{conf} },
		CodexHomes:      func() []string { return nil },
		Finders:         func(o SessionNamersOptions) SessionNamersOptions { return o },
	})
	r.Calls.Pause = func(int) {}
	r.Calls.Ps = func() string { return "" }
	r.Calls.Kill = func(float64, string) {}
	r.Start()
	t.Cleanup(r.Stop)
	clock.Advance(2e9)
	r.Listener.Wait()
	return r
}
