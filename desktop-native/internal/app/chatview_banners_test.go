package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

func TestRecipeReadyFetchesBackgroundThreadInUILanguage(t *testing.T) {
	prev := i18n.Tag()
	t.Cleanup(func() { i18n.SetLanguage(prev) })
	i18n.SetLanguage("en")

	var gotThread, gotLang string
	var suggestionRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/refs/recipes":
			gotThread, gotLang = r.URL.Query().Get("threadId"), r.URL.Query().Get("lang")
			_, _ = w.Write([]byte(`{"open":[{"id":"r","title":"English recipe","slots":[],"extractPrompt":"English prompt"}]}`))
		case "/api/project-suggestions":
			suggestionRequests.Add(1)
		}
	}))
	defer server.Close()

	a := &App{ctx: context.Background(), client: api.NewClient(server.URL), current: "other"}
	data, _ := json.Marshal(map[string]any{"threadId": "background", "recipe": map[string]any{"id": "r"}})
	a.cvIndOnEvent(api.Event{Type: "recipe_ready", Data: data})
	waitForRecipeTitle(t, a, "background", "English recipe")
	if gotThread != "background" || gotLang != "en" {
		t.Fatalf("background recipe request = thread %q, lang %q", gotThread, gotLang)
	}
	if got := suggestionRequests.Load(); got != 0 {
		t.Fatalf("recipe_ready fetched project suggestions %d times", got)
	}
}

func TestRecipeFetchRejectsStaleLanguageResponse(t *testing.T) {
	prev := i18n.Tag()
	t.Cleanup(func() { i18n.SetLanguage(prev) })
	i18n.SetLanguage("en")

	started := make(chan struct{})
	release := make(chan struct{})
	newDone := make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/refs/recipes":
			if r.URL.Query().Get("lang") == "en" {
				once.Do(func() { close(started) })
				<-release
				_, _ = w.Write([]byte(`{"open":[{"id":"r","title":"English recipe","slots":[],"extractPrompt":"English prompt"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"open":[{"id":"r","title":"Japanese recipe","slots":[],"extractPrompt":"Japanese prompt"}]}`))
			close(newDone)
		case "/api/project-suggestions":
			_, _ = w.Write([]byte(`{"suggestions":[]}`))
		}
	}))
	defer server.Close()

	a := &App{ctx: context.Background(), client: api.NewClient(server.URL)}
	a.cvRecipeFetch("thread")
	<-started
	a.cvIndThread("thread").recipes = []api.CVBannerRecipe{{ID: "old", Title: "Old recipe"}}
	i18n.SetLanguage("ja")
	a.cvRecipeFetch("thread")
	if got := len(a.cvIndThread("thread").recipes); got != 0 {
		t.Fatalf("old-language recipes remained clickable: %d", got)
	}
	<-newDone
	waitForRecipeTitle(t, a, "thread", "Japanese recipe")
	close(release)
	time.Sleep(50 * time.Millisecond)
	if got := a.cvIndThread("thread").recipes[0].Title; got != "Japanese recipe" {
		t.Fatalf("late English response restored %q", got)
	}
}

func TestRecipeFetchRetriesTransientFailure(t *testing.T) {
	prev := i18n.Tag()
	t.Cleanup(func() { i18n.SetLanguage(prev) })
	i18n.SetLanguage("en")

	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/refs/recipes" {
			return
		}
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"open":[{"id":"r","title":"Retried recipe","slots":[],"extractPrompt":"Retried prompt"}]}`))
	}))
	defer server.Close()

	a := &App{ctx: context.Background(), client: api.NewClient(server.URL)}
	a.cvRecipeFetch("thread")
	waitForRecipeTitle(t, a, "thread", "Retried recipe")
	if got := calls.Load(); got != 2 {
		t.Fatalf("recipe retry calls = %d, want 2", got)
	}
}

func TestRecipeFetchKeepsDismissedRecipeHiddenWhileStateWriteSettles(t *testing.T) {
	prev := i18n.Tag()
	t.Cleanup(func() { i18n.SetLanguage(prev) })
	i18n.SetLanguage("en")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/refs/recipes":
			_, _ = w.Write([]byte(`{"open":[{"id":"r","title":"English recipe","slots":[],"extractPrompt":"English prompt"}]}`))
		case "/api/refs/recipes/state":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/api/project-suggestions":
			_, _ = w.Write([]byte(`{"suggestions":[]}`))
		}
	}))
	defer server.Close()

	a := &App{ctx: context.Background(), client: api.NewClient(server.URL)}
	a.cvIndThread("thread").recipes = []api.CVBannerRecipe{{ID: "r"}}
	a.cvRecipeDrop("thread", "r", "extracted")
	a.cvBannerFetch("thread")
	waitForRecipeFetch(t, a, "thread")
	if got := len(a.cvIndThread("thread").recipes); got != 0 {
		t.Fatalf("hidden extracted recipe reappeared: %d", got)
	}
}

func waitForRecipeTitle(t *testing.T, a *App, id, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		r := a.cvIndThread(id).recipes
		if len(r) > 0 && r[0].Title == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("recipe %q did not become %q", id, want)
}

func waitForRecipeFetch(t *testing.T, a *App, id string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if a.cvIndThread(id).recipeSeq >= 2 {
			time.Sleep(20 * time.Millisecond)
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("recipe fetch did not start")
}
