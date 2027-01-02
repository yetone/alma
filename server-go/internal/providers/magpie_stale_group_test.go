package providers

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestMagpieRemovedGroupInChatList(t *testing.T) {
	r := newRig(t)
	r.up.handle = func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if req.URL.RawQuery != "" {
			w.Write([]byte(`{"data":[]}`))
			return
		}
		w.Write([]byte(`{"data":[{"id":"chat/live"}]}`))
	}
	r.insert(t, map[string]any{
		"id": "magpie", "type": "custom", "baseURL": r.url + "/gw",
		"models":          `["chat/live","group/retired"]`,
		"availableModels": `[{"id":"chat/live","name":"Live"},{"id":"group/retired","name":"Retired"}]`,
	})
	(&GatewayLimits{Service: r.svc}).Refresh(context.Background())
	if got := r.stored(t, "magpie"); strings.Contains(got, "group/retired") || !strings.Contains(got, "chat/live") {
		t.Fatalf("unexpected refreshed available_models: %s", got)
	}
	rec, err := r.do(t, http.MethodGet, "/api/models", "")
	if err != nil || rec.Code != 200 || !strings.Contains(rec.Body.String(), `"id":"chat/live"`) {
		t.Fatalf("GET /api/models: %v %d %s", err, rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"id":"group/retired"`) {
		t.Fatal("GET /api/models still advertises a Magpie group dropped by refresh")
	}
}
