package providers

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestFetchGoogleModelsDiscoversEmbeddingOnSecondPage(t *testing.T) {
	r := newRig(t)
	const token = "a+b/="
	r.up.handle = func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Query().Get("pageToken") {
		case "":
			io.WriteString(w, `{"models":[{"name":"models/gemini-chat","supportedGenerationMethods":["generateContent"]}],"nextPageToken":"a+b/="}`)
		case token:
			io.WriteString(w, `{"models":[{"name":"models/gemini-embedding-2","supportedGenerationMethods":["embedContent"]}]}`)
		default:
			http.Error(w, "wrong page token", http.StatusBadRequest)
		}
	}
	r.insert(t, map[string]any{"id": "google", "type": "google", "baseURL": r.url + "/v1beta", "apiKey": "test-key"})
	if code, body := r.fetchModels(t, "google"); code != http.StatusOK {
		t.Fatalf("fetch: %d %v", code, body)
	}
	requests := r.up.take()
	if len(requests) != 2 || requests[1].URL.Query().Get("pageToken") != token || requests[1].Header.Get("x-goog-api-key") != "test-key" {
		t.Fatalf("unexpected paginated requests: %v", requests)
	}
	stored := r.stored(t, "google")
	for _, want := range []string{`"id":"gemini-chat"`, `"id":"gemini-embedding-2"`, `"embedding":true`} {
		if !strings.Contains(stored, want) {
			t.Fatalf("stored catalog missing %s: %s", want, stored)
		}
	}
}
