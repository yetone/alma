package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func TestPjCrystalPrefillNoticeAndToastAboveModal(t *testing.T) {
	a, _ := liveApp()
	st := &a.pj().crystal
	st.id, st.shownID = "cry-1", "cry-1"
	st.drafts, st.wasFocused = map[string]string{}, map[string]bool{}
	st.detail = &api.PjCrystalDetail{
		PjCrystal:     api.PjCrystal{ID: "cry-1", Name: "ebpf", Stage: "candidate", Origin: "nucleus"},
		ChecklistSpec: []string{"definition", "includes"},
		Checklist: map[string]api.PjChecklistEntry{
			"includes": {Value: "low-overhead kernel tracing", Sources: []string{"turn:m1"}},
		},
		Materials: []api.PjCrystalMaterial{{ID: 1, Kind: "turn", Preview: "ebpf test"}},
	}
	st.prefillNotice = "材料里没有能填进空字段的内容。"
	a.showToast("Toast above crystal dialog")

	tt := ui.NewTester(a.View, 1200, 800)
	for i := 0; i < 6; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if !tt.HasText("材料里没有能填进空字段的内容。") {
		t.Fatalf("inline crystal prefill notice missing from dialog: %q", tt.Texts())
	}
	if !tt.HasText("Toast above crystal dialog") {
		t.Fatalf("toast missing when crystal dialog is open: %q", tt.Texts())
	}
}

func TestPjCrystalDockDismissedCollapsible(t *testing.T) {
	a, _ := liveApp()
	st := &a.pj().dock
	st.open = true
	st.data = &api.PjCrystalOverview{
		SlotCapacity: 3,
		Backpack: []api.PjCrystal{
			{ID: "cry-bp", Name: "active-nucleus", Stage: "candidate", Origin: "nucleus", Dormant: 1},
		},
		Dismissed: []api.PjCrystal{
			{ID: "cry-dm-1", Name: "noisy-term", Stage: "dismissed", Origin: "nucleus"},
		},
	}

	tt := ui.NewTester(a.View, 1200, 800)
	for i := 0; i < 6; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if !tt.HasText("Dismissed (1)") {
		t.Fatalf("dismissed section count missing when collapsed: %q", tt.Texts())
	}
	if tt.HasText("noisy-term") {
		t.Fatalf("dismissed item should be hidden while collapsed: %q", tt.Texts())
	}

	if err := tt.Click("Dismissed (1)"); err != nil {
		t.Fatalf("click dismissed section toggle failed: %v", err)
	}
	for i := 0; i < 4; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if !tt.HasText("noisy-term") {
		t.Fatalf("dismissed item missing after clicking section toggle: %q", tt.Texts())
	}

	if err := tt.Click("Dismissed (1)"); err != nil {
		t.Fatalf("second click dismissed section toggle failed: %v", err)
	}
	for i := 0; i < 4; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if tt.HasText("noisy-term") {
		t.Fatalf("dismissed item should collapse after second click: %q", tt.Texts())
	}
}

func TestPjCrystalDialogDismissedReadOnlyAndRestore(t *testing.T) {
	a, _ := liveApp()
	st := &a.pj().crystal
	st.id, st.shownID = "cry-dm", "cry-dm"
	st.drafts, st.wasFocused = map[string]string{}, map[string]bool{}
	st.detail = &api.PjCrystalDetail{
		PjCrystal:     api.PjCrystal{ID: "cry-dm", Name: "noisy-term", Stage: "dismissed", Origin: "nucleus"},
		ChecklistSpec: []string{"definition"},
		Checklist: map[string]api.PjChecklistEntry{
			"definition": {Value: "ignored definition", Sources: []string{"turn:m1"}},
		},
		Materials: []api.PjCrystalMaterial{{ID: 1, Kind: "turn", Preview: "noisy mention"}},
	}

	tt := ui.NewTester(a.View, 1200, 800)
	for i := 0; i < 6; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if !tt.HasText("Nucleus · dismissed") {
		t.Fatalf("dismissed stage pill missing: %q", tt.Texts())
	}
	if !tt.HasText("Restore to backpack") {
		t.Fatalf("restore button missing on dismissed dialog: %q", tt.Texts())
	}
	if tt.HasText("Crystallize") {
		t.Fatalf("Crystallize button should not render on dismissed dialog: %q", tt.Texts())
	}
	if tt.HasText("Object type") {
		t.Fatalf("Object type selector should not render on dismissed dialog: %q", tt.Texts())
	}
	if tt.HasText("AI prefill (draft only)") {
		t.Fatalf("AI prefill button should not render on dismissed dialog: %q", tt.Texts())
	}
}

func TestPjCrystalDialogCandidateShowsDismissButton(t *testing.T) {
	a, _ := liveApp()
	st := &a.pj().crystal
	st.id, st.shownID = "cry-cand", "cry-cand"
	st.drafts, st.wasFocused = map[string]string{}, map[string]bool{}
	st.detail = &api.PjCrystalDetail{
		PjCrystal: api.PjCrystal{ID: "cry-cand", Name: "candidate-term", Stage: "candidate", Origin: "nucleus"},
	}

	tt := ui.NewTester(a.View, 1200, 800)
	for i := 0; i < 6; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if !tt.HasText("Dismiss") {
		t.Fatalf("Dismiss button missing on candidate dialog: %q", tt.Texts())
	}
	if !tt.HasText("Cancel (to backpack)") {
		t.Fatalf("Cancel (to backpack) button missing on candidate dialog: %q", tt.Texts())
	}
	if !tt.HasText("Crystallize") {
		t.Fatalf("Crystallize button missing on candidate dialog: %q", tt.Texts())
	}
}

func TestPjCrystalOnEventDismissNoNewsDot(t *testing.T) {
	a, _ := liveApp()
	st := &a.pj().dock
	st.open = false
	st.hasNews = false

	a.pjCrystalOnEvent(api.Event{Type: "crystal_dismissed"})
	a.pjCrystalOnEvent(api.Event{Type: "crystal_restored"})
	if st.hasNews {
		t.Fatalf("crystal_dismissed/crystal_restored should not light up hasNews")
	}

	a.pjCrystalOnEvent(api.Event{Type: "crystal_promoted"})
	if !st.hasNews {
		t.Fatalf("other crystal events should still light up hasNews when dock is closed")
	}
}

func TestPjCrystalDialogDismissErrorDoesNotCloseAndShowsError(t *testing.T) {
	reloaded := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/crystal/cry-err/dismiss":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"dismiss failed"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/crystal/cry-err":
			select {
			case reloaded <- struct{}{}:
			default:
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"cry-err","name":"err-term","stage":"candidate","origin":"nucleus"}`))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	a, _ := liveApp()
	a.client = &api.Client{Base: srv.URL, HTTP: srv.Client()}

	st := &a.pj().crystal
	st.id, st.shownID = "cry-err", "cry-err"
	st.drafts, st.wasFocused = map[string]string{}, map[string]bool{}
	st.detail = &api.PjCrystalDetail{
		PjCrystal: api.PjCrystal{ID: "cry-err", Name: "err-term", Stage: "candidate", Origin: "nucleus"},
	}

	tt := ui.NewTester(a.View, 1200, 800)
	for i := 0; i < 6; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	posted := make(chan func(), 16)
	a.post = func(fn func()) { posted <- fn }
	if err := tt.Click("Dismiss"); err != nil {
		t.Fatalf("click Dismiss failed: %v", err)
	}

	deadline := time.After(3 * time.Second)
	for {
		select {
		case fn := <-posted:
			fn()
		case <-reloaded:
			goto done
		case <-deadline:
			t.Fatal("timed out waiting for dismiss error callback and reload")
		}
	}
done:
	if st.id != "cry-err" {
		t.Fatalf("dialog should remain open on dismiss error, got id=%q", st.id)
	}
	for i := 0; i < 4; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if !tt.HasText("dismiss failed") {
		t.Fatalf("expected error message to be shown on dismiss failure: %q", tt.Texts())
	}
}

func TestPjCrystalDialogStaleDismissDoesNotCloseSwitchedDialog(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	dockReloaded := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/crystal/cry-old/dismiss":
			started <- struct{}{}
			<-release
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/crystal/overview"):
			select {
			case dockReloaded <- struct{}{}:
			default:
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"slotCapacity":3,"slots":[],"backpack":[],"formal":[],"dismissed":[]}`))
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	a, _ := liveApp()
	a.client = &api.Client{Base: srv.URL, HTTP: srv.Client()}

	st := &a.pj().crystal
	st.id, st.shownID = "cry-old", "cry-old"
	st.drafts, st.wasFocused = map[string]string{}, map[string]bool{}
	st.detail = &api.PjCrystalDetail{
		PjCrystal: api.PjCrystal{ID: "cry-old", Name: "old-term", Stage: "candidate", Origin: "nucleus"},
	}

	tt := ui.NewTester(a.View, 1200, 800)
	for i := 0; i < 6; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	posted := make(chan func(), 8)
	a.post = func(fn func()) { posted <- fn }
	if err := tt.Click("Dismiss"); err != nil {
		t.Fatalf("click Dismiss failed: %v", err)
	}

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for dismiss request to start")
	}

	// Drain any unrelated UI updates queued before the dismiss request finishes.
	for draining := true; draining; {
		select {
		case fn := <-posted:
			fn()
		default:
			draining = false
		}
	}

	// Switch to a different crystal and keep dock open before the old dismiss request returns.
	a.pj().dock.open = true
	st.id, st.shownID = "cry-new", "cry-new"
	st.detail = &api.PjCrystalDetail{
		PjCrystal: api.PjCrystal{ID: "cry-new", Name: "new-term", Stage: "candidate", Origin: "nucleus"},
	}
	close(release)

	deadline := time.After(3 * time.Second)
	for {
		select {
		case fn := <-posted:
			fn()
		case <-dockReloaded:
			goto reloaded
		case <-deadline:
			t.Fatal("expected open dock to reload after stale dismiss completed")
		}
	}
reloaded:
	if st.id != "cry-new" {
		t.Fatalf("stale dismiss callback closed switched dialog: got st.id=%q, want %q", st.id, "cry-new")
	}
}
