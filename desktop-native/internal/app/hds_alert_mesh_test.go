package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

func TestHdsAlertFocusedMatchesCrossRouteMeshKey(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/herdr/info", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"online":true}`))
	})
	mux.HandleFunc("/ws/herdr", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		snap := map[string]any{
			"workspaces": []any{
				map[string]any{"workspace_id": "hc:ws-r", "label": "lolr-orion", "machine": "2.100"},
				map[string]any{"workspace_id": "hc:ws-l", "label": "lolr-orion"},
			},
			"tabs": []any{
				map[string]any{"tab_id": "hc:tr", "workspace_id": "hc:ws-r", "number": 1},
				map[string]any{"tab_id": "hc:tl", "workspace_id": "hc:ws-l", "number": 1},
			},
			"panes": []any{
				map[string]any{"pane_id": "hc:2.100/t1", "terminal_id": "2.100/t1", "machine_id": "core-2-100", "workspace_id": "hc:ws-r", "tab_id": "hc:tr", "agent": "claude", "agent_status": "done"},
				map[string]any{"pane_id": "hc:t1", "terminal_id": "t1", "machine_id": "core-mac", "workspace_id": "hc:ws-l", "tab_id": "hc:tl", "agent": "claude", "agent_status": "done"},
			},
		}
		raw, _ := json.Marshal(map[string]any{"type": "snapshot", "snapshot": snap})
		_ = c.Write(r.Context(), websocket.MessageText, raw)
		<-r.Context().Done()
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	reg := herdr.NewRegistry(srv.URL, nil, nil)
	defer reg.Close()
	st := reg.Store(herdr.LocalHostID)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if s := st.State(); s.Live && len(s.Snapshot.Panes) == 2 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !st.State().Live {
		t.Fatal("local store never received live snapshot")
	}

	a := &App{}
	a.hds.reg = reg

	pairedAlert := herdr.Alert{
		Key:     "a7642e7536053c8a:hc:t1:done",
		MeshKey: "core-2-100|t1",
		Title:   "hello",
		Body:    "Finished",
		Path:    herdr.PaneRoute("a7642e7536053c8a", "hc:t1"),
		HostID:  "a7642e7536053c8a",
		PaneID:  "hc:t1",
	}
	localMirrorRoute := herdr.PaneRoute(herdr.LocalHostID, "hc:2.100/t1")
	if got := a.hdsAlertFocused(localMirrorRoute, pairedAlert); got != pairedAlert.Path {
		t.Fatalf("cross-route matching mesh key: got %q, want %q", got, pairedAlert.Path)
	}
	if a.hds.gate.Allow(pairedAlert, a.hdsAlertFocused(localMirrorRoute, pairedAlert)) {
		t.Fatal("AlertGate allowed paired alert while local SSH mirror of same terminal was focused")
	}
	// Reconnect fallback for the same terminal right after focused suppression must stay blocked.
	fallbackAlert := herdr.Alert{
		Key:     "local:hc:2.100/t1:done",
		MeshKey: "core-2-100|t1",
		Title:   "hello",
		Body:    "Finished",
		Path:    localMirrorRoute,
		HostID:  herdr.LocalHostID,
		PaneID:  "hc:2.100/t1",
	}
	if a.hds.gate.Allow(fallbackAlert, pairedAlert.Path) {
		t.Fatal("AlertGate leaked SSH fallback alert after focused paired alert")
	}

	// Focused on a distinct terminal (different core, same t1) must NOT suppress pairedAlert.
	localOwnRoute := herdr.PaneRoute(herdr.LocalHostID, "hc:t1")
	if got := a.hdsAlertFocused(localOwnRoute, pairedAlert); got != localOwnRoute {
		t.Fatalf("distinct core falsely matched focused route: got %q, want %q", got, localOwnRoute)
	}

	// Missing store or nil registry must return focused unchanged without panicking.
	unknownRoute := herdr.PaneRoute("unknown-host", "hc:t1")
	if got := a.hdsAlertFocused(unknownRoute, pairedAlert); got != unknownRoute {
		t.Fatalf("unknown host route modified: got %q, want %q", got, unknownRoute)
	}
	if got := (&App{}).hdsAlertFocused(localMirrorRoute, pairedAlert); got != localMirrorRoute {
		t.Fatalf("nil registry modified focused route: got %q, want %q", got, localMirrorRoute)
	}
}
