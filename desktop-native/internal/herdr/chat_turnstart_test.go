package herdr

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestChatStoreTurnStartedAtLifecycle(t *testing.T) {
	var mu sync.Mutex
	mode := "tail"
	const turn1 = "2026-11-12T01:00:00Z"
	const turn2 = "2026-11-12T01:45:00Z"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		cur := mode
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch cur {
		case "tail":
			fmt.Fprintf(w, `{"session_id":"s1","turn_started_at":%q,"page":{"start":5000,"end":6000,"items":[{"id":"a1","kind":"assistant","text":"working"}]}}`, turn1)
		case "since_no_field":
			fmt.Fprint(w, `{"session_id":"s1","page":{"start":6000,"end":6200,"items":[{"id":"a2","kind":"assistant","text":"more"}]}}`)
		case "since_updated":
			fmt.Fprintf(w, `{"session_id":"s1","turn_started_at":%q,"page":{"start":6200,"end":6400,"items":[{"id":"a3","kind":"assistant","text":"next"}]}}`, turn2)
		case "unavailable":
			fmt.Fprint(w, `{"error":{"code":"no_agent_session","message":"none"}}`)
		}
	}))
	defer srv.Close()

	s := NewChatStore(NewChatBackend("local", srv.URL), "p1")
	if !s.loadLatest(context.Background()) {
		t.Fatal("initial load failed")
	}
	want1, _ := time.Parse(time.RFC3339, turn1)
	if got := s.State().TurnStartedAt; !got.Equal(want1) {
		t.Fatalf("initial TurnStartedAt = %v, want %v", got, want1)
	}

	// Incremental since response without turn_started_at preserves the prior value.
	mu.Lock()
	mode = "since_no_field"
	mu.Unlock()
	if !s.loadLatest(context.Background()) {
		t.Fatal("since load failed")
	}
	if got := s.State().TurnStartedAt; !got.Equal(want1) {
		t.Fatalf("after delta without field TurnStartedAt = %v, want %v", got, want1)
	}

	// Incremental since response with a newer turn_started_at updates it.
	mu.Lock()
	mode = "since_updated"
	mu.Unlock()
	if !s.loadLatest(context.Background()) {
		t.Fatal("since updated load failed")
	}
	want2, _ := time.Parse(time.RFC3339, turn2)
	if got := s.State().TurnStartedAt; !got.Equal(want2) {
		t.Fatalf("after updated delta TurnStartedAt = %v, want %v", got, want2)
	}

	// Session disappearing clears TurnStartedAt once the miss grace expires.
	s.mu.Lock()
	s.missSince = time.Now().Add(-chatMissGrace - time.Second)
	s.mu.Unlock()
	mu.Lock()
	mode = "unavailable"
	mu.Unlock()
	s.loadLatest(context.Background())
	if got := s.State().TurnStartedAt; !got.IsZero() {
		t.Fatalf("after unavailable TurnStartedAt = %v, want zero", got)
	}
}
