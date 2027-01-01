package server

// G46: /ws/plugins while Node is idle. The native desktop probes GET
// /api/plugins/ui-host at launch and keeps /ws/plugins open; that socket
// is Node's (uiHost.ts), so the proxy started Node for it on every launch,
// plugins or none. While Node is idle there is no plugin host and nothing
// activated, so Go takes the socket and says what a fresh host says on
// connect (attachPluginUIHostSocket: hello, then the hello providers'
// frames, of which only the empty status bar has one). Once Node is ready
// Go closes the socket (1012 service restart); the client reconnects, as it
// does after any close, and reaches Node's host. What a client sends to the
// idle host (a respond, a cancel) settles nothing, as Node's
// respondPluginUI with no such request.
//
// Kill switch ALMA_NODE_GEN_LAZY_PLUGINSWS=1.

import (
	"context"
	"net/http"

	"github.com/coder/websocket"
	"github.com/yetone/alma/server-go/internal/terminal"
)

const pluginsWSPath = "/ws/plugins"
const pluginsIdleStatus = `{"type":"plugin_statusbar_update","data":{"items":[]}}`

// pluginsIdleHello is what a fresh Node host sends a client on connect.
var pluginsIdleHello = []string{
	`{"type":"plugin_ui_hello","data":{"version":2}}`,
	pluginsIdleStatus,
	`{"type":"plugin_panels_update","data":{"panels":[]}}`,
}

// pluginsWSHandover waits for the Node host the client is handed to.
var pluginsWSHandover = func(s *Server, ctx context.Context) error { return s.waitReady(ctx) }

// pluginsSocketIdle serves /ws/plugins while Node is idle; false: Node's.
func (s *Server) pluginsSocketIdle(w http.ResponseWriter, r *http.Request) bool {
	if terminal.Pathname(r.RequestURI) != pluginsWSPath || !s.idleFor("PLUGINSWS") {
		return false
	}
	if s.revoked(r.Context(), r.Header) {
		return false // Node's close 4403
	}
	if isPhoneRequest(r.Header) {
		s.Bridge.PhoneSeen()
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // like the ws package: any Origin
		CompressionMode:    websocket.CompressionDisabled,
	})
	if err != nil {
		return true
	}
	conn.SetReadLimit(100 << 20) // ws's default maxPayload
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	frames := pluginsIdleHello
	if r.URL.Query().Get("statusBarOnly") == "1" {
		frames = []string{pluginsIdleStatus}
	}
	for _, f := range frames {
		if conn.Write(ctx, websocket.MessageText, []byte(f)) != nil {
			_ = conn.CloseNow()
			return true
		}
	}
	// Node ready: hand the client over (it reconnects to Node's host).
	go func() {
		if pluginsWSHandover(s, ctx) == nil {
			_ = conn.Close(websocket.StatusServiceRestart, "")
		}
	}()
	for {
		if _, _, err := conn.Read(ctx); err != nil {
			_ = conn.CloseNow()
			return true
		}
	}
}
