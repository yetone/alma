package app

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// d6FollowServer is a stand-in personal agent for the settings page: GET
// /api/personal answers ov, PUT /api/personal/settings records each patch
// and answers the overview with the patch merged in, as the server does.
type d6FollowServer struct {
	mu      sync.Mutex
	ov      *api.D6PersonalOverview
	patches []map[string]any
}

func (d *d6FollowServer) serve(w http.ResponseWriter, r *http.Request) bool {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/personal":
		d.mu.Lock()
		b, _ := json.Marshal(d.ov)
		d.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Write(b)
		return true
	case r.Method == http.MethodPut && r.URL.Path == "/api/personal/settings":
		var patch map[string]any
		_ = json.NewDecoder(r.Body).Decode(&patch)
		d.mu.Lock()
		d.patches = append(d.patches, patch)
		if v, ok := patch["followFromAnyThread"].(bool); ok {
			d.ov.Settings.FollowFromAnyThread = v
		}
		b, _ := json.Marshal(d.ov)
		d.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Write(b)
		return true
	}
	return false
}

func (d *d6FollowServer) saved() []map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]map[string]any{}, d.patches...)
}

// TestD6FollowFromAnyThreadToggle: the Personal agent settings page's
// followFromAnyThread switch saves {"followFromAnyThread": …} once per
// click, off and on (Codex review I1).
func TestD6FollowFromAnyThreadToggle(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage(prev) })

	d := &d6FollowServer{ov: &api.D6PersonalOverview{
		Settings: api.D6PersonalSettings{ReportResults: true},
	}}
	// 2400 tall like the Bots & Rooms harness: the page is long, and a
	// switch scrolled out of the window never takes the click.
	sh := newSettingsHarnessWith(t, "personal", 2400, d.serve)
	sh.frames(5)

	label := i18n.T("settings.personal.followAnyThread", "")
	hint := i18n.T("settings.personal.followAnyThreadHint", "")
	if !sh.tt.HasText(label) || !sh.tt.HasText(hint) {
		t.Fatalf("personal page lacks the follow toggle; texts %q", sh.tt.Texts())
	}
	if st := pageState[d6State](&sh.a.sw, "personal").ov; st.Settings.FollowFromAnyThread {
		t.Fatal("a fresh overview must read followFromAnyThread as false")
	}

	// Off → on, then on → off: one patch each, carrying only this setting.
	want := true
	for range 2 {
		sh.clickSwitch(t, label)
		var got any
		for i := 0; i < 300 && got == nil; i++ {
			sh.frames(1)
			for _, p := range d.saved() {
				if v, ok := p["followFromAnyThread"]; ok {
					got = v
				}
			}
		}
		if got != want {
			t.Fatalf("patch followFromAnyThread = %v, want %v (patches %v)", got, want, d.saved())
		}
		if st := pageState[d6State](&sh.a.sw, "personal").ov; st.Settings.FollowFromAnyThread != want {
			t.Fatalf("the answer's overview left followFromAnyThread at %v", st.Settings.FollowFromAnyThread)
		}
		want = !want
	}
}
