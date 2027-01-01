package app

import (
	"context"
	"errors"
	"net"
	"net/url"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A localhost link in a conversation on another computer opens through
// that computer, wherever the link stands: the agent's reply, a code span,
// a command's output, the right-click menu (X: @Hikamous_desu). On this
// computer, and for any other address, it opens as it is.
func TestLoopbackLinkGoesThroughItsComputer(t *testing.T) {
	was, dial, base := openCodeURL, rcLoopDial, bdRemoteBase
	bdRemoteBase = func(id string) string { return "http://127.0.0.1:1/api/herdr-remote/t/" + id }
	var opened []string
	openCodeURL = func(u string) { opened = append(opened, u) }
	rcLoopDial = func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("not in this test") }
	t.Cleanup(func() {
		openCodeURL, rcLoopDial, bdRemoteBase, hdcTestSelect = was, dial, base, nil
		rcLoopForwards.Lock()
		rcLoopForwards.m = map[string]int{}
		rcLoopForwards.Unlock()
	})
	remote := &hdcSel{HostID: "mini", HostName: "Studio Mac", Remote: true, Store: &herdr.Store{Backend: &herdr.Backend{HostID: "mini"}}}
	local := &hdcSel{HostID: "local", Store: &herdr.Store{Backend: &herdr.Backend{HostID: "local"}}}
	further := &hdcSel{HostID: "mini", Remote: true, Machine: "box", Store: remote.Store}
	sel := remote
	hdcTestSelect = func(*App) *hdcSel { return sel }
	forwardTo := func(computer, port string) string { // this computer's port that reaches that one's
		rcLoopForwards.Lock()
		defer rcLoopForwards.Unlock()
		if n := rcLoopForwards.m[computer+"\x00"+port]; n != 0 {
			return itoa(n)
		}
		return ""
	}
	forward := func(port string) string { return forwardTo("mini", port) }

	// Something of this computer answers on the same ports, so a link that
	// opened here would land on the wrong page.
	busy := func() string {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ln.Close() })
		return itoa(ln.Addr().(*net.TCPAddr).Port)
	}
	webPort, outPort := busy(), busy()
	page, served := "http://localhost:"+webPort+"/shop?a=1", "http://0.0.0.0:"+outPort+"/"
	out := &herdr.ToolCall{ID: "t1", Name: "Bash", Done: true, Input: map[string]any{"command": "serve"}, Result: "Serving on " + served + " now"}
	click := func(t *testing.T, find string, draw func(*App, *ui.Context, *theme.Palette)) string {
		t.Helper()
		a := &App{}
		a.post = func(f func()) { f() }
		opened = nil
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Padding(20).Width(700).Children(func() { draw(a, c, theme.For(false)) })
		}, 800, 400)
		tt.Frame()
		r, ok := tt.Find(find)
		if !ok {
			t.Fatalf("no %q in %q", find, tt.Texts())
		}
		tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
		if len(opened) != 1 {
			t.Fatalf("a click on %q opened %q", find, opened)
		}
		return opened[0]
	}
	code := func(md string) func(*App, *ui.Context, *theme.Palette) {
		return func(a *App, c *ui.Context, p *theme.Palette) { markdown.View(c, md, &a.hdcMarkdown(p).reply) }
	}
	tool := func(a *App, c *ui.Context, p *theme.Palette) { a.hdcToolDetail(c, p, out) }

	got := click(t, page, code("See `"+page+"` first."))
	p, err := url.Parse(got)
	if port := forward(webPort); err != nil || port == "" || p.Host != "localhost:"+port || p.RequestURI() != "/shop?a=1" {
		t.Fatalf("a reply's localhost opened %q", got)
	}
	got = click(t, served, tool)
	if port := forward(outPort); port == "" || got != "http://127.0.0.1:"+port+"/" {
		t.Fatalf("a command's 0.0.0.0 opened %q", got)
	}
	const lan = "http://10.0.0.111:8788/"
	if got := click(t, lan, code("See `"+lan+"` first.")); got != lan {
		t.Fatalf("another address was changed: %q", got)
	}

	// The right-click menu's system browser.
	a := &App{}
	if got := linkFrom(a.shownLinkHost(), page); got == page {
		t.Fatal("the menu opened this computer's localhost")
	}
	a.current = "t1" // an Alma chat of this computer is on screen
	if got := linkFrom(a.shownLinkHost(), page); got != page {
		t.Fatalf("an Alma chat here: %q", got)
	}
	a = &App{}
	a.rc.parent, a.rc.host = &App{}, "mini" // an Alma chat on that computer
	a.current = "t1"
	a.mxOpenHTTP(page, 0)
	if last := opened[len(opened)-1]; last != linkFrom("mini", page) || last == page {
		t.Fatalf("a remote Alma chat's localhost opened %q", last)
	}

	// A machine of that computer's mesh has a localhost of its own.
	sel = further
	got = click(t, page, code("See `"+page+"` first."))
	if port := forwardTo("mini/box", webPort); port == "" || port == forward(webPort) || got != "http://localhost:"+port+"/shop?a=1" {
		t.Errorf("a further machine: %q", got)
	}
	got = click(t, served, tool)
	if port := forwardTo("mini/box", outPort); port == "" || port == forward(outPort) || got != "http://127.0.0.1:"+port+"/" {
		t.Errorf("a further machine, output: %q", got)
	}

	// A row of the inbox: the words are of a chat on the computer the row is
	// from, or on a machine of its mesh, whatever the sidebar has chosen.
	sel = local
	for _, c := range []struct{ host, pane, want string }{
		{"", "hc:t1", ""},
		{"", "hc:box/t1", "local/box"},
		{"mini", "hc:t1", "mini"},
		{"mini", "hc:box/t1", "mini/box"},
		{"mini", "", "mini"}, // an Alma chat
	} {
		a := &App{client: api.NewClient("http://127.0.0.1:1")}
		a.cv.page = ibxRoute
		a.ibx.cur = api.InboxItem{Host: c.host, Open: api.InboxOpen{Pane: c.pane}}
		if got := a.shownLinkHost(); got != c.want {
			t.Errorf("a row of %q on %q: its links are of %q, not %q", c.pane, c.host, got, c.want)
		}
	}

	if got := click(t, page, code("See `"+page+"` first.")); got != page {
		t.Errorf("this computer: %q", got)
	}
	if got := click(t, served, tool); got != served {
		t.Errorf("this computer, output: %q", got)
	}
}
