package mcpclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

type stubOAuth struct {
	mu       sync.Mutex
	token    string
	result   string
	err      error
	nextTok  string
	calls    int
	lastRMU  string
	lastScop string
}

func (o *stubOAuth) Prepare(context.Context, string, string) {}

func (o *stubOAuth) AccessToken(context.Context, string, string) (string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.token, nil
}

func (o *stubOAuth) Auth(_ context.Context, _, _ string, _ *jsonx.Object, resourceMetadataURL, scope string) (string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.calls++
	o.lastRMU = resourceMetadataURL
	o.lastScop = scope
	if o.nextTok != "" {
		o.token = o.nextTok
	}
	return o.result, o.err
}

// TestStreamableStartOrAuthSSEStopsRepeated401 verifies that a persistent 401
// on the standalone GET SSE endpoint does not recurse infinitely when OAuth
// reports AUTHORIZED, and that WWW-Authenticate parameters are forwarded.
func TestStreamableStartOrAuthSSEStopsRepeated401(t *testing.T) {
	var gets atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gets.Add(1)
		w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="https://auth.example.com/.well-known/oauth-protected-resource", scope="mcp:read"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	oauth := &stubOAuth{token: "stale", result: "AUTHORIZED"}
	tr := newStreamable(remote{
		name:   "test-mcp",
		url:    srv.URL,
		oauth:  oauth,
		client: srv.Client(),
	})
	defer tr.close()

	err := tr.startOrAuthSSE("", 0, false)
	if err == nil {
		t.Fatal("expected error on persistent 401 after auth, got nil")
	}
	var se *streamableError
	if !errors.As(err, &se) || !strings.Contains(se.Error(), "401 after successful authentication") {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := gets.Load(); got != 2 {
		t.Fatalf("GET count = %d, want 2 (initial 401 + single retry)", got)
	}
	oauth.mu.Lock()
	calls, rmu, scope := oauth.calls, oauth.lastRMU, oauth.lastScop
	oauth.mu.Unlock()
	if calls != 1 {
		t.Fatalf("oauth.Auth calls = %d, want 1", calls)
	}
	if rmu != "https://auth.example.com/.well-known/oauth-protected-resource" || scope != "mcp:read" {
		t.Fatalf("oauth.Auth got (rmu=%q, scope=%q)", rmu, scope)
	}
	tr.mu.Lock()
	savedRMU, savedScope := tr.resourceMetadataURL, tr.scope
	tr.mu.Unlock()
	if savedRMU != rmu || savedScope != scope {
		t.Fatalf("transport saved (rmu=%q, scope=%q), want (%q, %q)", savedRMU, savedScope, rmu, scope)
	}
}

// TestStreamableStartOrAuthSSERetriesWithChallengeAndOpensStream verifies that
// after a 401 with WWW-Authenticate, startOrAuthSSE forwards the challenge,
// retries once with the refreshed token, and opens the SSE stream.
func TestStreamableStartOrAuthSSERetriesWithChallengeAndOpensStream(t *testing.T) {
	var gets atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := gets.Add(1)
		if n == 1 {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="https://auth.example.com/meta", scope="tools:read"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Header.Get("Authorization") != "Bearer fresh-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/tools/list_changed\"}\n\n"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	gotMsg := make(chan string, 1)
	oauth := &stubOAuth{token: "old-token", nextTok: "fresh-token", result: "AUTHORIZED"}
	tr := newStreamable(remote{
		name:   "test-mcp",
		url:    srv.URL,
		oauth:  oauth,
		client: srv.Client(),
		h: handlers{
			onMessage: func(m *jsonx.Object) {
				if method, _ := m.Val("method").(string); method != "" {
					select {
					case gotMsg <- method:
					default:
					}
				}
			},
		},
	})
	defer tr.close()

	if err := tr.startOrAuthSSE("", 0, false); err != nil {
		t.Fatalf("startOrAuthSSE failed: %v", err)
	}
	select {
	case method := <-gotMsg:
		if method != "notifications/tools/list_changed" {
			t.Fatalf("got method %q, want notifications/tools/list_changed", method)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SSE message after auth retry")
	}
	oauth.mu.Lock()
	calls, rmu, scope := oauth.calls, oauth.lastRMU, oauth.lastScop
	oauth.mu.Unlock()
	if calls != 1 || rmu != "https://auth.example.com/meta" || scope != "tools:read" {
		t.Fatalf("oauth.Auth = (calls=%d, rmu=%q, scope=%q)", calls, rmu, scope)
	}
}

// TestStreamableStartOrAuthSSERedirectReturnsUnauthorized verifies that a
// REDIRECT auth result stops without retrying the GET request.
func TestStreamableStartOrAuthSSERedirectReturnsUnauthorized(t *testing.T) {
	var gets atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gets.Add(1)
		w.Header().Set("WWW-Authenticate", `Bearer scope="mcp:connect"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	oauth := &stubOAuth{result: "REDIRECT"}
	tr := newStreamable(remote{
		name:   "test-mcp",
		url:    srv.URL,
		oauth:  oauth,
		client: srv.Client(),
	})
	defer tr.close()

	err := tr.startOrAuthSSE("", 0, false)
	if !errors.Is(err, errUnauthorized) {
		t.Fatalf("err = %v, want errUnauthorized", err)
	}
	if got := gets.Load(); got != 1 {
		t.Fatalf("GET count = %d, want 1", got)
	}
}
