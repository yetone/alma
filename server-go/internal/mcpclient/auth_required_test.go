package mcpclient

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// failingOAuth has no token, and its Auth fails with err.
type failingOAuth struct{ err error }

func (failingOAuth) Prepare(context.Context, string, string) {}
func (failingOAuth) AccessToken(context.Context, string, string) (string, error) {
	return "", nil
}
func (o failingOAuth) Auth(context.Context, string, string, *jsonx.Object, string, string) (string, error) {
	return "", o.err
}

// Only the user can sign in, so a server that waits for that is not tried
// over SSE: the 405 it answers there hid what to do (GitHub:
// yetone/alma#1646). Any other failure still falls back.
func TestAuthRequiredDoesNotFallBackToSSE(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		want     string
		fallback bool
	}{
		{"auth required", ErrAuthRequired, "OAuth authorization required - user must click Authorize", false},
		{"other auth failure", errors.New("no metadata"), "Streamable HTTP error: no metadata; SSE error: SSE error: Non-200 status code (405)", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gets atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					gets.Add(1)
					w.WriteHeader(http.StatusMethodNotAllowed)
					return
				}
				w.WriteHeader(http.StatusUnauthorized)
			}))
			defer srv.Close()
			m := &Manager{HTTP: srv.Client(), OAuth: failingOAuth{tc.err}}
			cfg := jsonx.NewObject()
			cfg.Set("url", srv.URL+"/mcp")
			_, _, err := m.connectRemote("s", cfg, 5)
			if err == nil || err.Error() != tc.want {
				t.Errorf("error %v, want %q", err, tc.want)
			}
			if got := gets.Load() > 0; got != tc.fallback {
				t.Errorf("tried SSE: %v, want %v", got, tc.fallback)
			}
		})
	}
}

// A legacy server answers the POST with 405 and is still reached over SSE.
func TestLegacyServerStillFallsBackToSSE(t *testing.T) {
	out := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "event: endpoint\ndata: /messages\n\n")
			w.(http.Flusher).Flush()
			for {
				select {
				case s := <-out:
					io.WriteString(w, "data: "+s+"\n\n")
					w.(http.Flusher).Flush()
				case <-r.Context().Done():
					return
				}
			}
		case r.URL.Path == "/messages":
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), `"initialize"`) {
				msg, _ := jsonx.Parse(b)
				o, _ := jsonx.AsObject(msg)
				out <- `{"jsonrpc":"2.0","id":` + jsonx.MarshalString(o.Val("id")) + `,"result":{"protocolVersion":"2024-11-05","capabilities":{},"serverInfo":{"name":"old","version":"1"}}}`
			}
			w.WriteHeader(http.StatusAccepted)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()
	m := &Manager{HTTP: srv.Client(), OAuth: failingOAuth{ErrAuthRequired}}
	cfg := jsonx.NewObject()
	cfg.Set("url", srv.URL+"/mcp")
	conn, _, err := m.connectRemote("s", cfg, 5)
	if err != nil {
		t.Fatal(err)
	}
	conn.close()
}
