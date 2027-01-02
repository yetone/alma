package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The Web widget document gets its CSP and boot script before its styles and
// content, so the policy covers every resource and the script is listening
// before widget scripts run.
func TestBpgWebDocInjectsCSPAndBootScript(t *testing.T) {
	doc := bpgWebDoc(bpgFullDoc(`<select id="period"></select><script>window.widget = 1</script>`,
		bpgThemeSnap{dark: true, vars: ":root{--background:#000}"}), "tok123")
	csp := strings.Index(doc, `<meta http-equiv="Content-Security-Policy" content="default-src 'none';`)
	style := strings.Index(doc, "<style>")
	boot := strings.Index(doc, "alma-check")
	content := strings.Index(doc, "window.widget = 1")
	if csp < 0 || style < 0 || boot < 0 || content < 0 {
		t.Fatalf("missing part: csp=%d style=%d boot=%d content=%d", csp, style, boot, content)
	}
	if !(csp < boot && boot < style && style < content) {
		t.Fatalf("order csp=%d boot=%d style=%d content=%d", csp, boot, style, content)
	}
	if n := strings.Count(doc, "Content-Security-Policy"); n != 1 {
		t.Fatalf("CSP meta appears %d times", n)
	}
	for _, want := range []string{
		"script-src 'unsafe-inline' https://cdnjs.cloudflare.com https://cdn.jsdelivr.net https://unpkg.com https://esm.sh",
		"connect-src https://cdnjs.cloudflare.com https://cdn.jsdelivr.net https://unpkg.com https://esm.sh",
		"base-uri 'none'", "form-action 'none'", "alma-theme", "alma-ready", "alma-check", "alma-leave", `tok = "tok123"`,
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("document lacks %q", want)
		}
	}
	for _, bad := range []string{"allow-same-origin", "connect-src 'self'", "localhost", "127.0.0.1", "__ALMA_TOKEN__", "alma-scroll"} {
		if strings.Contains(doc, bad) {
			t.Errorf("document unexpectedly contains %q", bad)
		}
	}
}

// OverlayVisible reports dialogs, menus, popovers, toasts and interactive
// overlays; pointer-through tooltips and decorative layers do not hide frames.
func TestBpgOverlayVisible(t *testing.T) {
	check := func(name string, build func(c *ui.Context), want bool) {
		t.Helper()
		var got bool
		tt := ui.NewTester(func(c *ui.Context) {
			build(c)
			got = c.OverlayVisible()
		}, 200, 200)
		tt.Frame()
		if got != want {
			t.Errorf("%s: OverlayVisible = %v, want %v", name, got, want)
		}
	}
	check("none", func(c *ui.Context) {}, false)
	check("dialog/panel", func(c *ui.Context) {
		ui.Overlay(c, func() { ui.Box(c).Size(10, 10) })
	}, true)
	check("pointer-through tooltip", func(c *ui.Context) {
		ui.Overlay(c, func() {
			ui.Box(c).Size(10, 10).PassThrough().IgnoreInput(true).Role(ui.RoleTooltip)
		})
	}, false)
	check("interactive tooltip", func(c *ui.Context) {
		ui.Overlay(c, func() {
			ui.Box(c).Size(10, 10).Role(ui.RoleTooltip).HandleInput(func(ui.InputEvent) bool { return false })
		})
	}, true)
	check("decorative passthrough", func(c *ui.Context) {
		ui.Overlay(c, func() {
			ui.Box(c).Size(10, 10).PassThrough().Draw(func(*ui.Painter, ui.Rect) {})
		})
	}, false)
	check("painted passthrough", func(c *ui.Context) {
		ui.Overlay(c, func() {
			ui.Box(c).Size(10, 10).PassThrough().Background(ui.RGBA(0, 0, 0, 1))
		})
	}, true)
	check("passthrough container", func(c *ui.Context) {
		ui.Overlay(c, func() {
			ui.Box(c).Size(10, 10).PassThrough().Children(func() { ui.Text(c, "toast") })
		})
	}, true)
}

func TestBpgMainFrameApp(t *testing.T) {
	root := New()
	if !root.bpgMainFrameApp() {
		t.Fatal("root app is not the main frame app")
	}
	for name, set := range map[string]func(*App){
		"dock side chat": func(a *App) { a.rc.parent = root },
		"quick chat":     func(a *App) { a.qw.parent = root },
		"new window":     func(a *App) { a.nw.parent = root },
	} {
		child := New()
		set(child)
		if child.bpgMainFrameApp() {
			t.Errorf("%s counted as the main frame app", name)
		}
	}
	child := New()
	child.qw.parent = root
	root.bpg().framesOK = true
	if child.bpg().framesOK {
		t.Fatal("frame visibility state leaked into a child app")
	}
}

func TestBpgOverlayUpContentPanels(t *testing.T) {
	a := New()
	a.find.open = true
	if !a.bpgOverlayUp() {
		t.Error("find bar not treated as an overlay")
	}
	a.find.open = false
	a.apS().full = true
	a.apS().open = true
	a.apS().arts = []*apArtifact{{id: "mermaid-inline-test", typ: "mermaid"}}
	if !a.bpgOverlayUp() {
		t.Error("full-screen artifact not treated as an overlay")
	}
	a.apS().full = false
	a.apS().open = false
	a.apS().arts = nil
}
