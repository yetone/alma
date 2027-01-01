package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yetone/alma/server-go/internal/nodechild"
)

// G46: /ws/plugins while Node is idle, handed over once Node is ready.
func TestG46PluginsSocketIdle(t *testing.T) {
	s := &Server{Child: nodechild.New(nodechild.Config{Lazy: true})}
	ready := make(chan struct{})
	old := pluginsWSHandover
	pluginsWSHandover = func(_ *Server, ctx context.Context) error {
		select {
		case <-ready:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	defer func() { pluginsWSHandover = old }()
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.pluginsSocketIdle(w, r) {
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	defer hs.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	url := "ws" + hs.URL[len("http"):]
	nodes := func(path string) {
		t.Helper()
		_, resp, err := websocket.Dial(ctx, url+path, nil)
		if err == nil || resp == nil || resp.StatusCode != http.StatusTeapot {
			t.Fatalf("%s: not Node's: %v %v", path, err, resp)
		}
	}
	nodes("/ws/pluginsx")

	tab, _, err := websocket.Dial(ctx, url+"/ws/plugins?statusBarOnly=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tab.CloseNow()
	if _, b, err := tab.Read(ctx); err != nil || string(b) != `{"type":"plugin_statusbar_update","data":{"items":[]}}` {
		t.Fatalf("browser status bar %q %v", b, err)
	}

	c, _, err := websocket.Dial(ctx, url+"/ws/plugins?x=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range pluginsIdleHello {
		_, b, err := c.Read(ctx)
		if err != nil || string(b) != want {
			t.Fatalf("frame %q %v, want %q", b, err, want)
		}
	}
	// A respond settles nothing; the socket stays open.
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"plugin_ui_respond","data":{"requestId":"r","value":1}}`)); err != nil {
		t.Fatal(err)
	}
	close(ready)
	if _, _, err := tab.Read(ctx); websocket.CloseStatus(err) != websocket.StatusServiceRestart {
		t.Fatalf("browser got another frame before handover: %v", err)
	}
	if _, _, err := c.Read(ctx); websocket.CloseStatus(err) != websocket.StatusServiceRestart {
		t.Fatalf("handover: %v", err)
	}

	t.Setenv("ALMA_NODE_GEN_LAZY_PLUGINSWS", "1")
	nodes("/ws/plugins")
	t.Setenv("ALMA_NODE_GEN_LAZY_PLUGINSWS", "")
	s.Child.Demand("test")
	nodes("/ws/plugins")
}
