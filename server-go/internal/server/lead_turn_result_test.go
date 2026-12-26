package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/nodebridge"
)

func TestLeadTurnNotDispatched(t *testing.T) {
	s := newG159Server(t)
	h := &leadHost{s: s}
	check := func(ctx context.Context) {
		t.Helper()
		if got, err := h.LeadTurn(ctx, "lead1", "report"); got != "failed" || err != nil {
			t.Fatalf("got %q, %v; expected an explicit non-start", got, err)
		}
	}
	check(context.Background())
	s.Bridge = nodebridge.New(func() string { return "" }, "test")
	check(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.Bridge = nodebridge.New(func() string { t.Fatal("dispatched after cancellation"); return "" }, "test")
	check(ctx)
}

// A malformed answer can arrive after a turn started. It must not be
// reclassified as a confirmed rejection, which would replay the report.
func TestLeadTurnBridgeAcknowledgement(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"started", `{"result":"started"}`, "started"},
		{"busy", `{"result":"busy"}`, "busy"},
		{"failed", `{"result":"failed"}`, "failed"},
		{"missing", `{}`, ""},
		{"null", `{"result":null}`, ""},
		{"unknown", `{"result":"queued"}`, ""},
		{"error", `{"error":"reply lost"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/__alma_go/lead-host" {
					t.Errorf("unexpected bridge request %s %s", r.Method, r.URL.Path)
				}
				io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			s := newG159Server(t)
			s.Bridge = nodebridge.New(func() string { return strings.TrimPrefix(srv.URL, "http://") }, "test")
			got, err := (&leadHost{s: s}).LeadTurn(context.Background(), "lead1", "report")
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("got %q, %v; want %q (empty means uncertain)", got, err, tc.want)
			}
		})
	}
}
