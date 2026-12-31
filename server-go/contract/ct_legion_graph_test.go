//go:build contract

package contract

import (
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/mockllm"
)

// A real commander and four distinct Lead children, with deterministic
// model replies. The commander never calls spawn. Only the graph can
// advance the operation, and only the accepted versions reach the join.
func TestLegionGraphDelivery(t *testing.T) {
	if ctServer() != "go" {
		t.Skip("graph dispatch belongs to Go")
	}
	// route: POST /api/legion/graph/set
	// route: POST /api/legion/graph/validate
	// route: GET /api/legion/graph
	// route: GET /api/legion/graph/status
	// route: GET /api/legion/graph/ready
	// route: POST /api/legion/graph/submit
	// route: POST /api/legion/graph/approve
	// route: POST /api/legion/graph/rework
	c := newClient(t)
	llm := ctLLM(t)
	llm.SetDefault(mockllm.Reply{Text: "Ready to report."})
	model := b6Provider(t, c, "moonshot", llm.URL+"/v1", "mock-graph", nil)
	ws := ctWorkspace(t, c, t.TempDir())
	const api = "/api/legion/"
	sq := c.post(api+"squad/create", map[string]any{"projectId": ws["id"], "name": uniq("graph")}).Want(201).Obj()
	sid := str(sq["id"])
	var nodes, edges []map[string]any
	for _, id := range []string{"lead", "web", "api", "test", "audit"} {
		role := "eng"
		switch id {
		case "lead":
			role = "cmd"
		case "audit":
			role = "rev"
		}
		unit := c.post(api+"unit/recruit", map[string]any{
			"squad": sid, "callsign": uniq(id), "agent": "alma", "model": model, "role": role,
		}).Want(201).Obj()
		t.Cleanup(func() { c.post(api+"unit/dismiss", map[string]any{"unit": unit["id"]}) })
		if id != "lead" {
			nodes = append(nodes, map[string]any{
				"id": id, "unitId": unit["id"], "title": id,
				"task": "implement " + id, "deliverable": "evidence for " + id,
			})
		}
	}
	t.Cleanup(func() { c.post(api+"squad/delete", map[string]any{"squad": sid}) })
	c.post(api+"squad/update", map[string]any{"squad": sid, "orders": map[string]any{"confirmBrief": true}}).Want(200)
	for _, from := range []string{"web", "api"} {
		edges = append(edges, map[string]any{"from": from, "to": "test"})
	}
	edges = append(edges, map[string]any{"from": "test", "to": "audit"})
	const graph = api + "graph/"
	config := map[string]any{"squad": sid, "graph": map[string]any{"nodes": nodes, "edges": edges}}
	c.post(graph+"validate", config).Want(200)
	c.post(graph+"set", config).Want(200)
	if got := c.get(api + "graph?squad=" + esc(sid)).Want(200).Obj(); got["formation"] != "graph" || dig(got, "graph", "nodes", 0, "id") != "web" {
		t.Fatalf("saved formation: %v", got)
	}
	deploy := map[string]any{"squad": sid, "task": "Rework the login flow"}
	out := c.post(api+"deploy", deploy).Want(201).Obj()
	op := str(dig(out, "op", "id"))
	t.Cleanup(func() { c.post(api+"debrief", map[string]any{"op": op, "end": "test over"}) })
	if !strings.HasPrefix(str(dig(out, "op", "lead")), "alma:") {
		t.Fatalf("no independent commander: %v", out)
	}
	c.post(api+"deploy", deploy).Want(409)
	get := func() map[string]any {
		return c.get(graph + "status?op=" + esc(op)).Want(200).Obj()
	}
	node := func(snapshot map[string]any, id string) map[string]any {
		t.Helper()
		list, _ := dig(snapshot, "graph", "nodes").([]any)
		for _, n := range list {
			if dig(n, "id") == id {
				return n.(map[string]any)
			}
		}
		t.Fatalf("missing node %q: %v", id, snapshot)
		return nil
	}
	wait := func(id string, attempt int) string {
		t.Helper()
		var ref string
		eventually(t, 20*time.Second, id+" dispatched", func() bool {
			n := node(get(), id)
			ref = str(n["ref"])
			return n["state"] == "running" && n["attempt"] == float64(attempt) && strings.HasPrefix(ref, "alma:")
		})
		return ref
	}
	blocked := func(id string) {
		t.Helper()
		if n := node(get(), id); n["state"] != "blocked" || str(n["ref"]) != "" {
			t.Fatalf("premature start of %s: %v", id, n)
		}
	}
	deliver := func(id string, attempt int, evidence string) {
		t.Helper()
		input := map[string]any{"op": op, "node": id, "attempt": attempt, "result": map[string]any{"evidence": evidence}}
		c.post(graph+"submit", input).Want(200)
		if n := node(get(), id); n["state"] != "review" || dig(n, "result", "evidence") != evidence {
			t.Fatalf("submitted delivery: %v", n)
		}
	}
	approve := func(id string, attempt int) {
		t.Helper()
		c.post(graph+"approve", map[string]any{"op": op, "node": id, "attempt": attempt}).Want(200)
	}
	c.get(graph + "ready?op=" + esc(op)).Want(200)
	if n := node(get(), "web"); str(n["ref"]) != "" {
		t.Fatalf("started before confirmation: %v", n)
	}
	c.post(api+"confirm", map[string]any{"op": op}).Want(200)
	web, backend := wait("web", 1), wait("api", 1)
	if web == backend {
		t.Fatal("parallel jobs share a conversation")
	}
	blocked("test")
	c.post(api+"debrief", map[string]any{"op": op, "signoff": true}).Want(409)
	deliver("web", 1, "login-web-v1")
	approve("web", 1)
	deliver("api", 1, "login-api-v1")
	blocked("test")
	approve("api", 1)
	wait("test", 1)
	deliver("test", 1, "expired token mishandled")
	blocked("audit")
	c.post(graph+"rework", map[string]any{"op": op, "node": "web", "why": "handle expiry", "attempt": 1}).Want(200)
	wait("web", 2)
	blocked("test")
	if n := node(get(), "api"); n["state"] != "approved" || n["ref"] != backend {
		t.Fatalf("rework restarted an unrelated branch: %v", n)
	}
	c.post(graph+"submit", map[string]any{"op": op, "node": "web", "attempt": 1, "result": "stale"}).Want(409)
	deliver("web", 2, "login-web-v2")
	approve("web", 2)
	wait("test", 2)
	if _, ok := llm.WaitFor(20*time.Second, func(r *mockllm.Request) bool {
		text := r.LastUserText()
		return r.Stream && strings.Contains(text, "implement test") && strings.Contains(text, "login-web-v2") && strings.Contains(text, "login-api-v1") && !strings.Contains(text, "login-web-v1")
	}); !ok {
		t.Fatal("the test member did not receive the current accepted inputs")
	}
	deliver("test", 2, "smoke suite green")
	approve("test", 2)
	wait("audit", 1)
	deliver("audit", 1, "verified")
	approve("audit", 1)
	result := c.post(api+"debrief", map[string]any{"op": op, "signoff": true}).Want(200).Obj()
	if dig(result, "op", "state") != "won" || !strings.Contains(str(dig(result, "op", "summary")), "verified") {
		t.Fatalf("debrief: %v", result)
	}
}
