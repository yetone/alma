//go:build e2e

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// pjE2ESetup starts an app against the sandbox server with a project
// whose card and run config are filled in; it returns the project id.
func pjE2ESetup(t *testing.T) (*App, *ui.Tester, *pump, string) {
	base := os.Getenv("ALMA_E2E_URL")
	if base == "" {
		t.Skip("ALMA_E2E_URL not set")
	}
	ctx := context.Background()
	body, _ := json.Marshal(map[string]any{
		"id": "fake", "name": "Fake", "type": "custom", "apiKey": "x", "baseURL": "http://127.0.0.1:9/v1",
		"enabled": true, "models": []string{"fake-1", "fake-2"}, "apiFormat": "openai-chat",
	})
	if resp, err := http.Post(base+"/api/providers", "application/json", bytes.NewReader(body)); err == nil {
		resp.Body.Close()
	}
	c := api.NewClient(base)
	if err := c.UpdateSettings(ctx, map[string]any{"chat": map[string]any{"defaultModel": "fake:fake-1"}}); err != nil {
		t.Fatal(err)
	}
	dir, _ := os.MkdirTemp("", "pj-e2e-")
	t.Cleanup(func() { os.RemoveAll(dir) })
	ws, err := c.WSCreateWorkspace(ctx, dir, "Orbit", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.PjSaveProjectCard(ctx, ws.ID, "A native desktop client for Alma, written in Go on mygo.",
		"Porting the project card dialog and the references dialogs.",
		[]api.PjResume{{URI: "alma://thread/abc", Label: "Port planning"}, {URI: "alma://thread/def", Label: "Review notes"}}); err != nil {
		t.Fatal(err)
	}
	if err := c.PjSaveProjectConfig(ctx, ws.ID, api.PjConfig{
		PreferredSkills: []string{"browser"}, DefaultModel: "fake:fake-1", DefaultReasoningEffort: "medium",
		Restricted:          &api.PjRestricted{Tools: []string{"Bash", "Read"}, Models: []string{"fake:fake-1"}},
		CompletionTemplates: []api.PjTemplate{{Name: "ship", Condition: "tests exit 0 and lint clean"}},
	}); err != nil {
		t.Fatal(err)
	}
	p := &pump{ch: make(chan func(), 4096)}
	a := New()
	a.post = p.post
	tt := ui.NewTester(a.View, 1280, 820)
	tt.SetScale(2)
	a.Connect(base)
	t.Cleanup(a.Close)
	p.until(t, "connect", 20*time.Second, tt, func() bool {
		return a.connected && a.threadsReady && len(a.models) > 0 && a.sbWorkspace(ws.ID) != nil
	})
	tt.Advance(500 * time.Millisecond)
	return a, tt, p, ws.ID
}

func pjSettle(p *pump, t *testing.T, tt *ui.Tester, d time.Duration) {
	end := time.Now().Add(d)
	p.until(t, "settle", d+5*time.Second, tt, func() bool { return time.Now().After(end) })
	tt.Advance(400 * time.Millisecond)
}

// TestE2EPjCard shoots the project card: view, run-config editor with a
// picker and a select open, the icon popover, and the consult pane.
func TestE2EPjCard(t *testing.T) {
	a, tt, p, ws := pjE2ESetup(t)
	for _, scheme := range []string{"light", "dark"} {
		tt.SetDark(scheme == "dark")
		sh := func(n string) { shot(t, tt, scheme+"-card-"+n) }
		a.pjOpenProjectCard(ws)
		p.until(t, "card", 10*time.Second, tt, func() bool { return a.pj().card.data != nil })
		pjSettle(p, t, tt, 300*time.Millisecond)
		sh("1-view")
		st := &a.pj().card
		st.ident.pop = true
		pjSettle(p, t, tt, 300*time.Millisecond)
		sh("2-icon")
		st.ident.view = "site"
		pjSettle(p, t, tt, 100*time.Millisecond)
		sh("3-icon-site")
		st.ident.pop = false
		a.pjBeginCfgEdit()
		pjSettle(p, t, tt, 600*time.Millisecond)
		sh("4-edit")
		st.picker("tools").toggle()
		pjSettle(p, t, tt, 300*time.Millisecond)
		sh("5-picker")
		st.picker("tools").open = false
		st.picker("model").toggle()
		pjSettle(p, t, tt, 300*time.Millisecond)
		sh("6-select")
		st.picker("model").open = false
		st.cfgEditing = false
		a.pjOpenConsult()
		pjSettle(p, t, tt, 600*time.Millisecond)
		sh("7-consult")
		st.consult.clearOpen = true // no messages: the dialog still renders
		pjSettle(p, t, tt, 300*time.Millisecond)
		sh("8-consult-clear")
		st.consult.clearOpen = false
		a.pjCardClose()
		pjSettle(p, t, tt, 400*time.Millisecond)
	}
}

// TestE2EPjDialogs shoots the references, snippet/bundle, time clues,
// scratch and crystal dock surfaces.
func TestE2EPjDialogs(t *testing.T) {
	a, tt, p, _ := pjE2ESetup(t)
	for _, scheme := range []string{"light", "dark"} {
		tt.SetDark(scheme == "dark")
		sh := func(n string) { shot(t, tt, scheme+"-"+n) }
		step := func(n string, open func(), close func()) {
			open()
			pjSettle(p, t, tt, 700*time.Millisecond)
			sh(n)
			close()
			pjSettle(p, t, tt, 300*time.Millisecond)
		}
		step("1-clues", a.pjOpenTimeClues, func() { a.pj().clues.open = false })
		step("2-scratch", a.pjOpenScratch, func() { a.pj().scratch.open = false })
		step("3-snippet", func() { a.pjOpenSnippetDialog("t1", []string{"m1", "m2"}, nil) }, func() { a.pj().snip.open = false })
		step("4-bundle", func() { a.pjOpenBundleDialog("t1", []string{"m1", "m2", "m3"}, nil) }, func() { a.pj().bundle.open = false })
		step("5-msgrefs", func() { a.pjOpenMessageRefs("alma://thread/t1", "") }, func() { a.pj().msgRefs.open = false })
		step("6-link", func() { a.pjOpenRefLink("alma://thread/t1", "Port planning", "", nil) }, func() { a.pj().link.open = false })
		step("7-dock", func() { a.pj().dock.open = true; a.pjDockLoad() }, func() { a.pj().dock.open = false })
	}
}
