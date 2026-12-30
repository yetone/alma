package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/nodechild"
	"github.com/yetone/alma/server-go/internal/personal"
	"github.com/yetone/alma/server-go/internal/proxy"
)

// TestG252dRelayStatusFeed: an awake Node gets the relay's status through
// relayStatusFeed, which the parker takes for a state feed; the other ops
// stay relayRT's, which are use.
func TestG252dRelayStatusFeed(t *testing.T) {
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer node.Close()
	var reasons []string
	s := &Server{Child: nodechild.New(nodechild.Config{})} // not lazy: Node is up
	s.Bridge = nodebridge.New(func() string {
		reasons = append(reasons, "bridge "+proxy.BridgeCall())
		return strings.TrimPrefix(node.URL, "http://")
	}, "s")
	for _, op := range []string{"status", "pushed"} {
		body := jsonx.NewObject()
		body.Set("op", op)
		if _, err := s.relayRT(context.Background(), body); err != nil {
			t.Fatal(op, err)
		}
	}
	if len(reasons) != 2 || !parkStateFeed(reasons[0]) || parkStateFeed(reasons[1]) {
		t.Fatalf("reasons %q", reasons)
	}
}

// TestG252ePersonalFeed: the personal agent's broadcast and snapshot reach an
// awake Node as feeds; its other ops are use.
func TestG252ePersonalFeed(t *testing.T) {
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":null}`))
	}))
	defer node.Close()
	reasons := make(chan string, 8)
	b := nodebridge.New(func() string {
		reasons <- "bridge " + proxy.BridgeCall()
		return strings.TrimPrefix(node.URL, "http://")
	}, "s")
	h := &personal.NodeHost{Call: b.Personal}
	next := func() string {
		t.Helper()
		select {
		case r := <-reasons:
			return r
		case <-time.After(5 * time.Second):
			t.Fatal("no bridge call")
			return ""
		}
	}
	h.Broadcast("personal_run_update", jsonx.NewObject())
	if r := next(); !parkStateFeed(r) {
		t.Fatalf("broadcast: %q", r)
	}
	h.StateChanged(jsonx.NewObject())
	if r := next(); !parkStateFeed(r) {
		t.Fatalf("stateChanged: %q", r)
	}
	h.PushPhone(context.Background(), "t", "x", "y", "m1")
	if r := next(); parkStateFeed(r) {
		t.Fatalf("pushPhone: %q", r)
	}
}
