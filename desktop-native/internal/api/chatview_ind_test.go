package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCVBannerRecipesSendsUILanguage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("threadId"); got != "thread id" {
			t.Errorf("threadId = %q", got)
		}
		if got := r.URL.Query().Get("lang"); got != "zh-TW" {
			t.Errorf("lang = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"open":[]}`))
	}))
	defer srv.Close()

	client := NewClient(srv.URL)
	if _, err := client.CVBannerRecipes(context.Background(), "thread id", "zh-TW"); err != nil {
		t.Fatal(err)
	}
}
