package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// G959: a predefined card shows "Enable provider" only once the list has
// loaded (before that, an existing provider looks absent), and a create in
// flight cannot be sent twice.
func TestProvidersPredefinedEnableOnce(t *testing.T) {
	prev := frQsProbe
	frQsProbe = func() []string { return nil }
	t.Cleanup(func() { frQsProbe = prev })

	releaseList := make(chan struct{})
	listAsked := make(chan struct{}, 1)
	releaseCreate := make(chan struct{})
	var mu sync.Mutex
	var list []map[string]any
	posts := 0
	serve := func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case r.Method == http.MethodGet && strings.TrimSuffix(r.URL.Path, "/") == "/api/providers":
			select {
			case listAsked <- struct{}{}:
			default:
			}
			<-releaseList
			mu.Lock()
			out := append([]map[string]any(nil), list...)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(out)
		case r.Method == http.MethodPost && r.URL.Path == "/api/providers":
			mu.Lock()
			posts++
			mu.Unlock()
			<-releaseCreate
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			b["enabled"] = true
			mu.Lock()
			list = append(list, b)
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(b)
		default:
			return false
		}
		return true
	}
	sh := newSettingsHarnessWith(t, "providers", 760, serve)
	st := sh.a.provState()
	st.active = "deepseek"
	enable := provT("settings.providersUi.enableProvider")
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
			sh.frames(1)
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s", what)
	}

	// The list is still loading: the card must not offer to create the
	// provider, which may already exist.
	select {
	case <-listAsked:
	case <-time.After(5 * time.Second):
		t.Fatal("GET /api/providers was never asked")
	}
	sh.frames(5)
	if st.loaded {
		t.Fatal("loaded before GET /api/providers answered")
	}
	if sh.tt.HasText(enable) {
		t.Fatal("Enable provider shows before the list loaded")
	}

	close(releaseList)
	until("Enable provider after load", func() bool { return st.loaded && sh.tt.HasText(enable) })

	// Clicking sends one create; while it is in flight the button is
	// disabled, so a second click sends nothing.
	sh.click(t, enable)
	until("POST /api/providers", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return posts == 1
	})
	if !st.creating["deepseek"] {
		t.Fatal("creating is not marked in flight")
	}
	sh.click(t, enable)
	sh.frames(5)
	mu.Lock()
	got := posts
	mu.Unlock()
	if got != 1 {
		t.Fatalf("a second click sent %d creates, want 1", got)
	}

	close(releaseCreate)
	until("created provider in the list", func() bool {
		return st.byID("deepseek") != nil && !st.creating["deepseek"]
	})
	sh.frames(5)
	if sh.tt.HasText(enable) {
		t.Fatal("Enable provider still shows for the created provider")
	}
	if !sh.tt.HasText(provT("settings.providersUi.active")) {
		t.Fatal("the created provider's card has no Active switch")
	}
	mu.Lock()
	got = posts
	mu.Unlock()
	if got != 1 {
		t.Fatalf("sent %d creates, want 1", got)
	}
}
