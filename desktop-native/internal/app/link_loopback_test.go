package app

import (
	"context"
	"errors"
	"net"
	"net/url"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A localhost link in a conversation on another computer opens through
// that computer, wherever the link stands: the agent's reply, a code span,
// a command's output, the right-click menu (X: @Hikamous_desu). On this
// computer, and for any other address, it opens as it is.
func TestLoopbackLinkGoesThroughItsComputer(t *testing.T) {
	was, dial := openCodeURL, rcLoopDial
	var opened []string
	openCodeURL = func(u string) { opened = append(opened, u) }
	rcLoopDial = func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("not in this test") }
	t.Cleanup(func() {
		openCodeURL, rcLoopDial, hdcTestSelect = was, dial, nil
		rcLoopForwards.Lock()
		rcLoopForwards.m = map[string]int{}
		rcLoopForwards.Unlock()
	})
	remote := &hdcSel{HostID: "mini", HostName: "Studio Mac", Remote: true, Store: &herdr.Store{Backend: &herdr.Backend{HostID: "mini"}}}
	local := &hdcSel{HostID: "local", Store: &herdr.Store{Backend: &herdr.Backend{HostID: "local"}}}
	further := &hdcSel{HostID: "mini", Remote: true, Machine: "box", Store: remote.Store}
	sel := remote
	hdcTestSelect = func(*App) *hdcSel { return sel }
	forward := func(port string) string { // this computer's port that reaches mini's
		rcLoopForwards.Lock()
		defer rcLoopForwards.Unlock()
		if n := rcLoopForwards.m["mini\x00"+port]; n != 0 {
			return itoa(n)
		}
		return ""
	}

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

	for name, s := range map[string]*hdcSel{"this computer": local, "a further machine": further} {
		sel = s
		if got := click(t, page, code("See `"+page+"` first.")); got != page {
			t.Errorf("%s: %q", name, got)
		}
		if got := click(t, served, tool); got != served {
			t.Errorf("%s, output: %q", name, got)
		}
	}
}
