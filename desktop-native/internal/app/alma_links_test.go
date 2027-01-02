package app

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestAlmaLinkOf(t *testing.T) {
	for in, want := range map[string]string{
		"alma://thread/t2":                     "alma://thread/t2",
		" ALMA://thread/t2 ":                   "ALMA://thread/t2",
		mzOccScheme + "m1.0.0|alma://thread/x": "alma://thread/x",
		srcPlainScheme + "alma://file/ws/a.md": "alma://file/ws/a.md",
		"https://alma.now":                     "",
		"src/app.ts":                           "",
		mzOccScheme + "m1.0|https://alma.now":  "",
	} {
		if got := almaLinkOf(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// almaLinkApp is a window on t1 beside t2, over a server that keeps what it
// was asked.
func almaLinkApp(t *testing.T) (a *App, posted chan func(), asked func(string) bool) {
	t.Helper()
	prev := i18n.Language()
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage(prev) })
	var mu sync.Mutex
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.String())
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	a, _ = liveApp()
	t.Cleanup(a.Close)
	a.threads = append(a.threads, api.Thread{ID: "t2", Title: "Trip to Kyoto", UpdatedAt: time.Now().UTC().Format(time.RFC3339)})
	a.state("t2").data = &api.ThreadWithMessages{Thread: a.threads[1]}
	posted = make(chan func(), 1024)
	a.post = func(fn func()) { posted <- fn }
	a.client = api.NewClient(srv.URL)
	return a, posted, func(part string) bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.ContainsFunc(paths, func(p string) bool { return strings.Contains(p, part) })
	}
}

const almaLinkText = "See [the trip](alma://thread/t2), or [the notes](alma://file/ws1/notes.md)."

// A link to a conversation goes to it, one to a file opens it, in an agent's
// chat and in a bot's bubble as in Alma's own (GitHub: #1675, bitmanzzz).
func TestAlmaLinksOpenWhereTheyRead(t *testing.T) {
	for _, where := range []string{"agent", "bot"} {
		a, posted, asked := almaLinkApp(t)
		tt := ui.NewTester(func(c *ui.Context) {
			p := theme.Light()
			a.msgMarkdown(p)
			ui.Column(c).Width(600).Padding(20).Children(func() {
				if where == "agent" {
					markdown.View(c, almaLinkText, &a.hdcMarkdown(p).reply)
				} else {
					a.botIMMarkdownText(c, p, "b", almaLinkText, 0)
				}
			})
		}, 640, 200)
		tt.Frame()
		if err := tt.Click("the trip"); err != nil {
			t.Fatalf("%s: %v: %q", where, err, tt.Texts())
		}
		tt.Frame()
		if a.current != "t2" {
			t.Errorf("%s: a conversation's link left the window on %q", where, a.current)
		}
		if err := tt.Click("the notes"); err != nil {
			t.Fatalf("%s: %v: %q", where, err, tt.Texts())
		}
		tt.Frame()
		found := false
		for end := time.Now().Add(3 * time.Second); !found && time.Now().Before(end); {
			drain(posted, 20*time.Millisecond, nil)
			found = asked("resolve") || asked("notes.md")
		}
		if !found {
			t.Errorf("%s: a file's link asked the server nothing", where)
		}
	}
}

// In one of Alma's own replies, where a link is a card.
func TestAlmaLinksInAReply(t *testing.T) {
	a, _, _ := almaLinkApp(t)
	ts := a.state("t1")
	ts.data.Messages = []api.Message{mustMsg("u1", "user", "where is it?", 0), mustMsg("a1", "assistant", almaLinkText, 1)}
	tt := ui.NewTester(a.View, 1100, 720)
	for range 30 {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	chips := tt.FindAll("\uFFFC") // drawn as a card and a chip there
	if len(chips) != 2 {
		t.Fatalf("%d links drawn: %q", len(chips), tt.Texts())
	}
	tt.ClickAt(chips[0].X+chips[0].W/2, chips[0].Y+chips[0].H/2)
	for range 5 {
		tt.Frame()
	}
	if a.current != "t2" {
		t.Fatalf("the link left the window on %q", a.current)
	}
}

// The link menu says and does the link itself, not the mark a reply's text
// keeps before it, and opens it here.
func TestAlmaLinkMenu(t *testing.T) {
	opened, copied := brLinkHooks(t)
	a, posted, _ := almaLinkApp(t)
	was := menusApp
	menusApp = a
	t.Cleanup(func() { menusApp = was })
	for _, dest := range []string{"alma://thread/t2", mzOccScheme + "m1.0.0|alma://thread/t2", srcPlainScheme + "alma://thread/t2"} {
		a.current = "t1"
		*copied = nil
		tt := ui.NewTester(func(c *ui.Context) {
			a.msgMarkdown(theme.Light())
			ui.Column(c).Padding(20).Children(func() { ui.Link(c, "the trip", dest) })
		}, 400, 200)
		menu := func(item string) {
			t.Helper()
			tt.Frame()
			if err := tt.RightClick("the trip"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if got := tt.Menu(); !slices.Equal(got, []string{"Open Link", "Copy Link"}) {
				t.Fatalf("%s: menu %q", dest, got)
			}
			if err := tt.ChooseMenuItem(item); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		menu("Copy Link")
		if !slices.Equal(*copied, []string{"alma://thread/t2"}) {
			t.Errorf("%s: copied %q", dest, *copied)
		}
		menu("Open Link")
		drain(posted, time.Second, func() bool { return a.current == "t2" })
		if a.current != "t2" || len(*opened) != 0 {
			t.Errorf("%s: on %q, handed the system %q", dest, a.current, *opened)
		}
	}
}

// One that leads nowhere says so.
func TestAlmaLinkUnknown(t *testing.T) {
	a, _, _ := almaLinkApp(t)
	if !a.almaLinkOpen("alma://nowhere/at/all") || a.current != "t1" || len(a.toasts) != 1 {
		t.Fatalf("on %q with %d toasts", a.current, len(a.toasts))
	}
	if a.almaLinkOpen("https://alma.now") {
		t.Fatal("a web page's link was taken")
	}
}
