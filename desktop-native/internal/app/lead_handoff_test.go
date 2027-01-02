package app

import (
	"bytes"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// TestLeadHandoffRemoteDialog: with another computer chosen the folder is
// in view (not under Advanced) with Choose…, which lists that computer's
// folders in the dialog; Choose takes one, Escape goes back to the form
// (Discord: jym).
func TestLeadHandoffRemoteDialog(t *testing.T) {
	theme.RegisterFonts()
	i18n.SetLanguage("zh")
	t.Cleanup(func() { i18n.SetLanguage("en") })
	st := &herdr.Store{}
	leadHandoffStoreHook = func(string) *herdr.Store { return st }
	hdsListFoldersHook = func(dir string) (hdsFolderListing, error) {
		return hdsFolderListing{Path: `C:\Users\joe`, Home: `C:\Users\joe`, Parent: `C:\Users`, Dirs: []string{"code", "Documents", "Downloads"}}, nil
	}
	t.Cleanup(func() { leadHandoffStoreHook, hdsListFoldersHook = nil, nil })

	a, _ := liveApp()
	var mu sync.Mutex
	var queued []func()
	a.post = func(fn func()) { mu.Lock(); queued = append(queued, fn); mu.Unlock() }
	cwd := "/Users/me/code/app"
	h := &a.leadHub().handoff
	*h = leadHandoff{open: true, from: "herdr:p1", agent: "codex", cwd: cwd, sourceCwd: cwd, targets: &api.LeadTargets{
		Agents:    []api.LeadTargetAgent{{ID: "alma", Installed: true}, {ID: "codex", Installed: true}, {ID: "claude", Installed: true}},
		Computers: []api.LeadTargetComputer{{ID: "pc1", Label: "Windows PC"}},
		Cwd:       &cwd,
	}}
	h.computer = "pc1"
	h.cwd = "~/code/app"
	tt := ui.NewTester(func(c *ui.Context) {
		p := theme.Dark()
		ui.Box(c).Fill().Background(p.Background).Children(func() { a.leadHandoffDialog(c, p) })
	}, 640, 600)
	tt.SetScale(2)
	tt.SetDark(true)
	settle := func() {
		for range 40 {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
			time.Sleep(5 * time.Millisecond)
			mu.Lock()
			q := queued
			queued = nil
			mu.Unlock()
			for _, fn := range q {
				fn()
			}
		}
	}
	shot := func(name string) {
		if dir := os.Getenv("ALMA_SHOT_DIR"); dir != "" {
			var b bytes.Buffer
			_ = png.Encode(&b, tt.Image())
			_ = os.WriteFile(filepath.Join(dir, name), b.Bytes(), 0o644)
		}
	}
	settle()
	shot("handoff-remote.png")
	if !tt.HasText(i18n.T("lead.handoff.folder", "Folder")) || tt.HasText(i18n.T("lead.handoff.advanced", "Advanced")) {
		t.Fatalf("the folder should be in view, no Advanced: %q", tt.Texts())
	}
	if err := tt.Click(i18n.T("herdr.newWorkspace.browse", "Choose…")); err != nil {
		t.Fatal(err)
	}
	settle()
	shot("handoff-remote-browse.png")
	if !h.browsing || !tt.HasText("Documents") {
		t.Fatalf("the browser should list that computer's folders: %q", tt.Texts())
	}
	if err := tt.Click("code"); err != nil {
		t.Fatal(err)
	}
	settle()
	if err := tt.Click(i18n.T("herdr.newWorkspace.choose", "Choose")); err != nil {
		t.Fatal(err)
	}
	settle()
	if h.browsing || h.cwd != `C:\Users\joe\code` {
		t.Fatalf("chosen: browsing %v cwd %q", h.browsing, h.cwd)
	}
}

// TestLeadHandoffSameRemoteComputerDialog: handing off a chat on a paired
// computer (hq) auto-selects hq and pre-fills its folder in view; switching
// to This computer keeps the folder visible with ~/… and Choose…, and
// switching back restores hq's folder.
func TestLeadHandoffSameRemoteComputerDialog(t *testing.T) {
	theme.RegisterFonts()
	i18n.SetLanguage("en")
	st := &herdr.Store{}
	leadHandoffStoreHook = func(string) *herdr.Store { return st }
	t.Cleanup(func() { leadHandoffStoreHook = nil })

	a, _ := liveApp()
	hq := "0123456789abcdef"
	hqDir := "/Users/me/workspace/projects/alma"
	h := &a.leadHub().handoff
	*h = leadHandoff{open: true, from: "herdr:" + hq + "/w1:p2"}
	h.applyTargets(&api.LeadTargets{
		Agents: []api.LeadTargetAgent{
			{ID: "alma", Installed: true},
			{ID: "claude", Installed: true},
			{ID: "codex", Installed: true},
			{ID: "pi", Installed: true},
			{ID: "agy", Installed: true},
		},
		Computers:    []api.LeadTargetComputer{{ID: hq, Label: "hq"}},
		Computer:     &hq,
		Cwd:          &hqDir,
		DefaultAgent: "pi",
	}, "", "/Users/laptop")

	tt := ui.NewTester(func(c *ui.Context) {
		p := theme.Dark()
		ui.Box(c).Fill().Background(p.Background).Children(func() { a.leadHandoffDialog(c, p) })
	}, 640, 600)
	tt.SetScale(2)
	tt.SetDark(true)
	settle := func() {
		for range 30 {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
	}
	shot := func(name string) {
		if dir := os.Getenv("ALMA_SHOT_DIR"); dir != "" {
			var b bytes.Buffer
			_ = png.Encode(&b, tt.Image())
			_ = os.WriteFile(filepath.Join(dir, name), b.Bytes(), 0o644)
		}
	}
	settle()
	shot("handoff-same-remote.png")
	if h.computer != hq || h.cwd != hqDir {
		t.Fatalf("initial state: computer=%q cwd=%q", h.computer, h.cwd)
	}
	if !tt.HasText("Folder") || !tt.HasText("Choose…") || tt.HasText("Advanced") {
		t.Fatalf("folder with Choose… should be visible on hq: %q", tt.Texts())
	}
	// Switching to This computer maps the folder to ~/… and keeps Folder + Choose… up front.
	if err := tt.Click("This computer"); err != nil {
		t.Fatal(err)
	}
	settle()
	shot("handoff-remote-to-local.png")
	if h.computer != "" || h.cwd != "~/workspace/projects/alma" {
		t.Fatalf("after clicking This computer: computer=%q cwd=%q", h.computer, h.cwd)
	}
	if !tt.HasText("Folder") || !tt.HasText("Choose…") || tt.HasText("Advanced") {
		t.Fatalf("switching away from hq should keep Folder up front: %q", tt.Texts())
	}
	// Switching back to hq restores hq's exact path.
	if err := tt.Click("hq"); err != nil {
		t.Fatal(err)
	}
	settle()
	if h.computer != hq || h.cwd != hqDir {
		t.Fatalf("after clicking hq back: computer=%q cwd=%q", h.computer, h.cwd)
	}
}

// rectPixelsDiffer reports whether any pixel inside r differs between a and b.
func rectPixelsDiffer(a, b *image.RGBA, r ui.Rect, scale float32) bool {
	x0 := max(0, int(r.X*scale))
	y0 := max(0, int(r.Y*scale))
	x1 := min(a.Bounds().Max.X, int((r.X+r.W)*scale))
	y1 := min(a.Bounds().Max.Y, int((r.Y+r.H)*scale))
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				return true
			}
		}
	}
	return false
}

// TestMgBtnSpinWithoutIconRendersAnimatedLoader: mgBtn with Spin: true and no
// Icon falls back to a spinning luLoaderCircle instead of rendering no loader
// at all (which left Hand off and other busy buttons dimmed with no spinner).
func TestMgBtnSpinWithoutIconRendersAnimatedLoader(t *testing.T) {
	theme.RegisterFonts()
	spinning := false
	tt := ui.NewTester(func(c *ui.Context) {
		p := theme.Dark()
		ui.Box(c).Fill().Background(p.Background).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			mgBtn(c.Key("btn"), p, btnOpt{V: btnPrimary, Label: "Hand off", Spin: spinning, Disabled: spinning})
		})
	}, 260, 100)
	tt.SetScale(2)
	tt.SetDark(true)
	tt.Frame()
	idleRect, ok := tt.Find("Hand off")
	if !ok {
		t.Fatalf("idle button not found: %q", tt.Texts())
	}

	spinning = true
	tt.Frame()
	busyRect, ok := tt.Find("Hand off")
	if !ok {
		t.Fatalf("busy button not found: %q", tt.Texts())
	}
	if busyRect.W <= idleRect.W+8 {
		t.Fatalf("expected busy button to include spinner icon width: idle=%.1f busy=%.1f", idleRect.W, busyRect.W)
	}
	img1 := tt.Image()
	tt.Advance(225 * time.Millisecond)
	tt.Frame()
	img2 := tt.Image()
	if !rectPixelsDiffer(img1, img2, busyRect, 2) {
		t.Fatalf("spinner inside busy mgBtn did not animate across frames (rect=%+v)", busyRect)
	}
}

// TestLeadHandoffBusySpinnerAndCancel: clicking Hand off immediately shows the
// busy state ("Handing off…" + spinning loader), disables the form, ignores
// Escape while submitting, and Cancel aborts the in-flight request without
// navigating when a late response cannot arrive.
func TestLeadHandoffBusySpinnerAndCancel(t *testing.T) {
	theme.RegisterFonts()
	i18n.SetLanguage("en")

	started := make(chan struct{}, 1)
	canceled := make(chan struct{}, 1)
	unblock := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/lead/handoff" {
			http.NotFound(w, r)
			return
		}
		// Drain the POST body so net/http starts its background read to notice client disconnect.
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
			select {
			case canceled <- struct{}{}:
			default:
			}
		case <-unblock:
		}
	}))
	defer func() {
		close(unblock)
		srv.Close()
	}()

	a, _ := liveApp()
	a.client = api.NewClient(srv.URL)
	var mu sync.Mutex
	var queued []func()
	a.post = func(fn func()) { mu.Lock(); queued = append(queued, fn); mu.Unlock() }

	hq := "0123456789abcdef"
	hqDir := "/Users/me/workspace/projects/alma"
	h := &a.leadHub().handoff
	*h = leadHandoff{open: true, from: "herdr:" + hq + "/hc:t14t"}
	h.applyTargets(&api.LeadTargets{
		Agents: []api.LeadTargetAgent{
			{ID: "alma", Installed: true},
			{ID: "claude", Installed: true},
			{ID: "codex", Installed: true},
			{ID: "pi", Installed: true},
			{ID: "agy", Installed: true},
		},
		Computers:    []api.LeadTargetComputer{{ID: hq, Label: "hq"}},
		Computer:     &hq,
		Cwd:          &hqDir,
		DefaultAgent: "pi",
	}, "", "/Users/laptop")

	tt := ui.NewTester(func(c *ui.Context) {
		p := theme.Dark()
		ui.Box(c).Fill().Background(p.Background).Children(func() { a.leadHandoffDialog(c, p) })
	}, 640, 600)
	tt.SetScale(2)
	tt.SetDark(true)
	pump := func(steps int) {
		for range steps {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
			mu.Lock()
			q := queued
			queued = nil
			mu.Unlock()
			for _, fn := range q {
				fn()
			}
		}
	}
	pump(30)

	// Footer submit button is the lowest "Hand off" (header title is the top one).
	var submitBtn ui.Rect
	for _, r := range tt.FindAll("Hand off") {
		if r.Y > submitBtn.Y {
			submitBtn = r
		}
	}
	if submitBtn.W == 0 {
		t.Fatalf("submit button not found: %q", tt.Texts())
	}
	tt.ClickAt(submitBtn.X+submitBtn.W/2, submitBtn.Y+submitBtn.H/2)
	pump(4)

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("POST /api/lead/handoff was not sent after clicking Hand off")
	}
	if !h.busy {
		t.Fatal("expected h.busy == true while request is in flight")
	}
	if !tt.HasText("Handing off…") {
		t.Fatalf("expected busy submit label 'Handing off…', got texts: %q", tt.Texts())
	}
	busyRect, ok := tt.Find("Handing off…")
	if !ok {
		t.Fatalf("busy submit button rect missing: %q", tt.Texts())
	}
	if dir := os.Getenv("ALMA_SHOT_DIR"); dir != "" {
		var b bytes.Buffer
		_ = png.Encode(&b, tt.Image())
		_ = os.WriteFile(filepath.Join(dir, "handoff-busy.png"), b.Bytes(), 0o644)
	}
	// Verify the spinner animates while busy.
	img1 := tt.Image()
	tt.Advance(225 * time.Millisecond)
	tt.Frame()
	img2 := tt.Image()
	if !rectPixelsDiffer(img1, img2, busyRect, 2) {
		t.Fatalf("expected animated spinner in busy Hand off button (rect=%+v)", busyRect)
	}

	// Form controls are disabled while submitting: clicking Codex must not switch h.agent.
	if r, ok := tt.Find("Codex"); ok {
		tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
		pump(2)
	}
	if h.agent != "pi" {
		t.Fatalf("expected agent to remain 'pi' while busy, got %q", h.agent)
	}

	// Escape must not accidentally dismiss while submitting.
	tt.Key(0, ui.KeyEscape)
	pump(2)
	if !h.open || !h.busy {
		t.Fatalf("Escape dismissed busy handoff: open=%v busy=%v", h.open, h.busy)
	}

	// Explicit Cancel aborts the request and closes the dialog cleanly.
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	pump(4)
	if h.open || h.busy {
		t.Fatalf("Cancel should close and clear busy: open=%v busy=%v", h.open, h.busy)
	}
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("Cancel did not abort the in-flight POST /api/lead/handoff request")
	}
}

// TestLeadHandoffSubmitOpensTarget: a completed handoff closes the modal and
// navigates to the newly created target pane.
func TestLeadHandoffSubmitOpensTarget(t *testing.T) {
	theme.RegisterFonts()
	i18n.SetLanguage("en")

	hq := "0123456789abcdef"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/lead/handoff":
			_, _ = w.Write([]byte(`{"target":{"ref":"herdr:` + hq + `/hc:t99","agent":"pi","kind":"herdr","computer":{"id":"` + hq + `","label":"hq"},"title":"Fix","at":1,"open":{"pane":"hc:t99","computer":{"id":"` + hq + `","label":"hq"}}},"child":null}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	a, _ := liveApp()
	a.client = api.NewClient(srv.URL)
	var mu sync.Mutex
	var queued []func()
	a.post = func(fn func()) { mu.Lock(); queued = append(queued, fn); mu.Unlock() }

	hqDir := "/Users/me/workspace/projects/alma"
	h := &a.leadHub().handoff
	*h = leadHandoff{open: true, from: "herdr:" + hq + "/hc:t14t"}
	h.applyTargets(&api.LeadTargets{
		Agents:       []api.LeadTargetAgent{{ID: "pi", Installed: true}},
		Computers:    []api.LeadTargetComputer{{ID: hq, Label: "hq"}},
		Computer:     &hq,
		Cwd:          &hqDir,
		DefaultAgent: "pi",
	}, "", "/Users/laptop")

	a.leadHandoffSubmit()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		q := queued
		queued = nil
		mu.Unlock()
		for _, fn := range q {
			fn()
		}
		if !h.open && !h.busy {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if h.open || h.busy || h.err != "" {
		t.Fatalf("handoff did not complete cleanly: open=%v busy=%v err=%q", h.open, h.busy, h.err)
	}
	wantRoute := herdr.PaneRoute(hq, "hc:t99")
	if got := a.cvRoute(); got != wantRoute {
		t.Fatalf("route after handoff = %q, want %q", got, wantRoute)
	}
}

// TestLeadOpenRemoteHost: when viewing a remote computer's Alma chat and
// opening a pane that computer reports as local (Computer == nil), leadOpen
// opens it on that remote host in the root App rather than on "local".
func TestLeadOpenRemoteHost(t *testing.T) {
	root, _ := liveApp()
	remote := New()
	remote.rc.parent = root
	remote.rc.host = "0123456789abcdef"

	remote.leadOpen(api.LeadOpen{Pane: "hc:t42"})
	want := herdr.PaneRoute("0123456789abcdef", "hc:t42")
	if got := root.cvRoute(); got != want {
		t.Fatalf("root route = %q, want %q", got, want)
	}
}

// TestLeadHandoffAllAgentsAndRemoteProbe: all 10 agents render cleanly, and
// switching to a paired computer whose agents were not initially probed fetches
// GET /api/lead/targets?computer=<id> and swaps the Agent chips to that machine's
// installed agents.
func TestLeadHandoffAllAgentsAndRemoteProbe(t *testing.T) {
	theme.RegisterFonts()
	i18n.SetLanguage("en")

	probed := make(chan string, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/lead/targets" {
			comp := r.URL.Query().Get("computer")
			probed <- comp
			_, _ = w.Write([]byte(`{"agents":[{"id":"alma","label":"Alma","installed":true}],` +
				`"computers":[{"id":"pc1","label":"Linux Box","state":"ready","agents":[` +
				`{"id":"claude","label":"Claude Code","installed":false},` +
				`{"id":"opencode","label":"OpenCode","installed":true},` +
				`{"id":"grok","label":"Grok Build","installed":true}]}],` +
				`"computer":null,"cwd":"/src","projectId":null,"defaultAgent":"claude"}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	a, _ := liveApp()
	a.client = api.NewClient(srv.URL)
	var mu sync.Mutex
	var queued []func()
	a.post = func(fn func()) { mu.Lock(); queued = append(queued, fn); mu.Unlock() }

	cwd := "/Users/me/src"
	h := &a.leadHub().handoff
	*h = leadHandoff{open: true, from: "herdr:p1", seq: 1}
	h.applyTargets(&api.LeadTargets{
		Agents: []api.LeadTargetAgent{
			{ID: "alma", Label: "Alma", Installed: true},
			{ID: "claude", Label: "Claude Code", Installed: true},
			{ID: "codex", Label: "Codex", Installed: true},
			{ID: "pi", Label: "pi", Installed: true},
			{ID: "omp", Label: "omp", Installed: true},
			{ID: "amp", Label: "Amp", Installed: true},
			{ID: "opencode", Label: "OpenCode", Installed: true},
			{ID: "devin", Label: "Devin", Installed: true},
			{ID: "agy", Label: "Antigravity", Installed: true},
			{ID: "grok", Label: "Grok Build", Installed: true},
		},
		Computers:    []api.LeadTargetComputer{{ID: "pc1", Label: "Linux Box", State: "ready"}},
		Cwd:          &cwd,
		DefaultAgent: "claude",
	}, "", "/Users/me")

	tt := ui.NewTester(func(c *ui.Context) {
		p := theme.Dark()
		ui.Box(c).Fill().Background(p.Background).Children(func() { a.leadHandoffDialog(c, p) })
	}, 640, 720)
	tt.SetScale(2)
	tt.SetDark(true)
	pump := func(n int) {
		for range n {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
			time.Sleep(5 * time.Millisecond)
			mu.Lock()
			q := queued
			queued = nil
			mu.Unlock()
			for _, fn := range q {
				fn()
			}
		}
	}
	pump(25)
	for _, want := range []string{"Alma", "Claude Code", "Codex", "pi", "omp", "Amp", "OpenCode", "Devin", "Antigravity", "Grok Build"} {
		if !tt.HasText(want) {
			t.Fatalf("missing agent chip %q in dialog texts: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("Linux Box"); err != nil {
		t.Fatal(err)
	}
	select {
	case gotComp := <-probed:
		if gotComp != "pc1" {
			t.Fatalf("probed computer = %q, want pc1", gotComp)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("selecting unprobed computer did not trigger GET /api/lead/targets?computer=pc1")
	}
	pump(20)
	if h.computer != "pc1" || h.agent != "opencode" {
		t.Fatalf("after remote probe: computer=%q agent=%q, want pc1 / opencode", h.computer, h.agent)
	}
	if tt.HasText("Claude Code") || !tt.HasText("OpenCode") || !tt.HasText("Grok Build") {
		t.Fatalf("remote computer chips not updated: %q", tt.Texts())
	}
}

// TestLeadHandoffBackDialog: a conversation linked by a handoff can be
// chosen itself; the agent, the computer and the folder go then, and only
// its ref and the note are sent. Without links the dialog has no such
// choice.
func TestLeadHandoffBackDialog(t *testing.T) {
	theme.RegisterFonts()
	i18n.SetLanguage("en")
	st := &herdr.Store{}
	leadHandoffStoreHook = func(string) *herdr.Store { return st }
	t.Cleanup(func() { leadHandoffStoreHook = nil })

	a, _ := liveApp()
	cwd := "/Users/me/code/app"
	h := &a.leadHub().handoff
	*h = leadHandoff{open: true, from: "herdr:w1:p2"}
	targets := func(back ...api.LeadLinkRef) *api.LeadTargets {
		return &api.LeadTargets{
			Agents:       []api.LeadTargetAgent{{ID: "alma", Installed: true}, {ID: "claude", Installed: true}, {ID: "codex", Installed: true}, {ID: "pi", Installed: true}},
			Computers:    []api.LeadTargetComputer{{ID: "ab12", Label: "Mac mini"}},
			Cwd:          &cwd,
			DefaultAgent: "codex",
			Back:         back,
		}
	}
	h.applyTargets(targets(), "", "/Users/me")

	dark := false
	tt := ui.NewTester(func(c *ui.Context) {
		p := theme.Light()
		if dark {
			p = theme.Dark()
		}
		ui.Box(c).Fill().Background(p.Background).Children(func() { a.leadHandoffDialog(c, p) })
	}, 640, 600)
	tt.SetScale(2)
	settle := func() {
		for range 40 {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
	}
	shot := func(name string) {
		if dir := os.Getenv("ALMA_SHOT_DIR"); dir != "" {
			var b bytes.Buffer
			_ = png.Encode(&b, tt.Image())
			_ = os.WriteFile(filepath.Join(dir, name), b.Bytes(), 0o644)
		}
	}
	settle()
	if tt.HasText("New chat") || !tt.HasText("Agent") {
		t.Fatalf("nothing is linked, so there is nothing to go back to: %q", tt.Texts())
	}

	h.applyTargets(targets(
		api.LeadLinkRef{Ref: "herdr:w1:p1", Agent: "claude", Title: "Fix the upload test"},
		api.LeadLinkRef{Ref: "herdr:ab12/w3:p4", Agent: "pi", Title: "Measure how long the first picture takes on a slow line, then write it down", Computer: &api.LeadComputer{ID: "ab12", Label: "Mac mini"}},
	), "", "/Users/me")
	for _, dark = range []bool{false, true} {
		tt.SetDark(dark)
		h.back = ""
		settle()
		shot(map[bool]string{false: "handoff-back-new-light.png", true: "handoff-back-new-dark.png"}[dark])
		if !tt.HasText("New chat") || !tt.HasText("Agent") || !tt.HasText("Computer") || !tt.HasText("Advanced") {
			t.Fatalf("a new chat should ask for its agent: %q", tt.Texts())
		}
		if got := h.to(); got.Ref != "" || got.Agent != "codex" || got.Cwd != cwd {
			t.Fatalf("a new chat goes to %+v", got)
		}
		if err := tt.Click("Fix the upload test"); err != nil {
			t.Fatal(err)
		}
		settle()
		shot(map[bool]string{false: "handoff-back-light.png", true: "handoff-back-dark.png"}[dark])
		if tt.HasText("Agent") || tt.HasText("Computer") || tt.HasText("Advanced") || !tt.HasText("Note") {
			t.Fatalf("a linked chat keeps its own agent, computer and folder: %q", tt.Texts())
		}
		if got := h.to(); got != (api.LeadTo{Ref: "herdr:w1:p1"}) || !h.ready() {
			t.Fatalf("a linked chat goes to %+v, ready %v", got, h.ready())
		}
	}
	if err := tt.Click("New chat"); err != nil {
		t.Fatal(err)
	}
	settle()
	if h.back != "" || !tt.HasText("Agent") {
		t.Fatalf("back to a new chat: %q %q", h.back, tt.Texts())
	}
	// A linked chat needs no agent here at all.
	h.agent = ""
	if h.ready() {
		t.Fatal("a new chat without an agent is not ready")
	}
	if h.back = "herdr:w1:p1"; !h.ready() {
		t.Fatal("a linked chat is ready without an agent")
	}
}
