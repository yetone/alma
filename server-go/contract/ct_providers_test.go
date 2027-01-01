//go:build contract

package contract

import (
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/mockllm"
)

var providerShape = obj{
	"id": "string", "name": "string", "type": "string", "apiKey": "string|null", "baseURL": "string|null",
	"enabled": "bool", "models": "array", "apiFormat": "string|null", "isResponseAPI": "bool",
	"useMaxCompletionTokens": "bool", "customHeaders": "object|null", "icon": "string|null",
	"createdAt": "string", "updatedAt": "string",
}

func TestProvidersCRUD(t *testing.T) {
	c := newClient(t)
	llm := ctLLM(t)
	ws := wsDial(t, "/ws/providers")
	mark := ws.mark()

	// route: POST /api/providers
	p, _ := ctProvider(t, c, llm, "custom")
	assertShape(t, "created provider", p, providerShape)
	id := str(p["id"])
	if p["type"] != "custom" || p["apiKey"] != "ct-key" || p["enabled"] != true {
		t.Fatalf("created provider fields: %v", p)
	}
	// route: WS /ws/providers
	ev := ws.waitFor(mark, 5*time.Second, "provider_created", func(m map[string]any) bool {
		return m["type"] == "provider_created" && dig(m, "data", "id") == id
	})
	assertShape(t, "provider_created", ev, obj{"type": "string", "timestamp": "string", "data": providerShape})
	if _, has := ev["data"].(map[string]any)["availableModels"]; has {
		t.Fatalf("provider_created carries availableModels: %v", ev)
	}

	// route: GET /api/providers
	list := c.get("/api/providers").Want(200).Arr()
	var found map[string]any
	for _, x := range list {
		if m, _ := x.(map[string]any); str(m["id"]) == id {
			found = m
		}
	}
	if found == nil {
		t.Fatalf("GET /api/providers lacks %s", id)
	}
	assertShape(t, "listed provider", found, providerShape)

	// route: PUT /api/providers/:id
	mark = ws.mark()
	up := c.put("/api/providers/"+esc(id), map[string]any{"name": "CT renamed"}).Want(200).Obj()
	if up["name"] != "CT renamed" || up["type"] != "custom" {
		t.Fatalf("PUT provider: %v", up)
	}
	ws.waitFor(mark, 5*time.Second, "provider_updated", func(m map[string]any) bool {
		return m["type"] == "provider_updated" && dig(m, "data", "name") == "CT renamed"
	})
	c.put("/api/providers/ct-no-such-provider", map[string]any{"name": "x"}).Want(404)

	// route: DELETE /api/providers/:id
	mark = ws.mark()
	r := c.del("/api/providers/" + esc(id)).Want(204)
	if len(r.Body) != 0 {
		t.Fatalf("DELETE body: %q", r.Body)
	}
	ws.waitFor(mark, 5*time.Second, "provider_deleted", func(m map[string]any) bool {
		return m["type"] == "provider_deleted" && dig(m, "data", "id") == id
	})
	c.del("/api/providers/" + esc(id)).Want(404)
}

func TestProvidersCreateValidation(t *testing.T) {
	c := newClient(t)
	// route: POST /api/providers
	v := c.post("/api/providers", map[string]any{"name": "no type"}).Want(400).Obj()
	assertShape(t, "missing type", v, obj{"error": "string"})
	c.post("/api/providers", map[string]any{"type": "custom"}).Want(400)

	// Type aliases are normalized on create.
	id := uniq("ct-alias")
	p := c.post("/api/providers", map[string]any{"id": id, "name": "CT alias", "type": "gemini", "apiKey": "k"}).Want(201).Obj()
	t.Cleanup(func() { c.del("/api/providers/" + esc(id)) })
	if p["type"] != "google" {
		t.Fatalf("type gemini stored as %v, want google", p["type"])
	}

	// A second create with the same id is a 409 with a readable message, not
	// the SQLite primary-key error.
	dup := map[string]any{"id": id, "name": "CT alias", "type": "gemini", "apiKey": "k"}
	if e := c.post("/api/providers", dup).Want(409).Obj(); e["error"] != "Provider already exists" {
		t.Fatalf("duplicate create: %v", e)
	}
}

func TestProviderModels(t *testing.T) {
	c := newClient(t)
	llm := ctLLM(t)
	llm.SetModels("mock-custom", "mock-extra")
	p, model := ctProvider(t, c, llm, "custom")
	id := str(p["id"])

	// Before a fetch the provider has no catalog.
	// route: GET /api/providers/:id/models
	v := c.get("/api/providers/" + esc(id) + "/models").Want(200).Obj()
	assertShape(t, "models before fetch", v, obj{"data": "array", "models": "array"})

	// route: POST /api/providers/:id/models/fetch
	v = c.post("/api/providers/"+esc(id)+"/models/fetch", map[string]any{}).Want(200).Obj()
	assertShape(t, "fetched models", v, obj{
		"data":   arr{"string"},
		"models": arr{obj{"id": "string", "name": "string", "capabilities": "object"}},
	})
	if got := v["data"].([]any); len(got) != 2 || got[0] != "mock-custom" || got[1] != "mock-extra" {
		t.Fatalf("fetched ids %v, want [mock-custom mock-extra]", got)
	}
	if len(llm.RequestsOf(mockllm.KindModels)) == 0 {
		t.Fatalf("fetch did not call the provider's /models")
	}
	v = c.get("/api/providers/" + esc(id) + "/models").Want(200).Obj()
	if len(v["models"].([]any)) != 2 {
		t.Fatalf("models after fetch: %v", v)
	}

	// route: GET /api/models
	all := c.get("/api/models").Want(200).Obj()
	assertShape(t, "GET /api/models", all, obj{"data": arr{obj{"id": "string", "name": "string", "providerId": "string", "capabilities": "object"}}})
	if !hasModel(all, id, "mock-custom") || hasModel(all, id, "mock-extra") {
		t.Fatalf("/api/models should list only enabled %s models: %v", id, all)
	}

	// route: PUT /api/providers/:id/models
	up := c.put("/api/providers/"+esc(id)+"/models", map[string]any{"models": []string{"mock-custom", "mock-extra"}}).Want(200).Obj()
	_ = up
	all = c.get("/api/models").Want(200).Obj()
	if !hasModel(all, id, "mock-extra") {
		t.Fatalf("mock-extra not enabled after PUT models: %v", all)
	}
	c.put("/api/providers/"+esc(id)+"/models", map[string]any{}).Want(400)
	_ = model
}

func TestProviderTestConnection(t *testing.T) {
	c := newClient(t)
	llm := ctLLM(t)
	p, _ := ctProvider(t, c, llm, "custom")
	// route: POST /api/providers/:id/test
	v := c.post("/api/providers/"+esc(str(p["id"]))+"/test", map[string]any{}).Want(200).Obj()
	assertShape(t, "test ok", v, obj{"success": true, "latencyMs": "number", "modelId": "mock-custom"})
	if len(llm.RequestsOf(mockllm.KindChat)) == 0 {
		t.Fatalf("test did not call chat/completions")
	}

	llm.SetDefault(mockllm.Reply{Status: 401, ErrorMessage: "bad key"})
	r := c.post("/api/providers/"+esc(str(p["id"]))+"/test", map[string]any{})
	v = r.Obj()
	if v["success"] == true {
		t.Fatalf("test with a 401 upstream reported success: %v", v)
	}
	c.post("/api/providers/ct-no-such-provider/test", map[string]any{}).Want(404)
}

func hasModel(all map[string]any, providerID, model string) bool {
	for _, x := range all["data"].([]any) {
		m, _ := x.(map[string]any)
		if m["providerId"] == providerID && m["id"] == model {
			return true
		}
	}
	return false
}
