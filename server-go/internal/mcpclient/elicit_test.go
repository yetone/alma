package mcpclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/userquestion"
)

func TestModern20260728ElicitationMRTR(t *testing.T) {
	var mu sync.Mutex
	var calls int
	var gotHeaders []string
	var gotRetryState string
	var gotRetryChoice string
	var gotCaps bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var msg struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		gotHeaders = append(gotHeaders, r.Header.Get("MCP-Protocol-Version")+"|"+r.Header.Get("Mcp-Method")+"|"+r.Header.Get("Mcp-Name"))
		mu.Unlock()

		if meta, ok := msg.Params["_meta"].(map[string]any); ok {
			if caps, ok := meta["io.modelcontextprotocol/clientCapabilities"].(map[string]any); ok {
				if el, ok := caps["elicitation"].(map[string]any); ok {
					if _, ok := el["form"].(map[string]any); ok {
						mu.Lock()
						gotCaps = true
						mu.Unlock()
					}
				}
			}
		}

		w.Header().Set("Content-Type", "application/json")
		var result any
		switch msg.Method {
		case "server/discover":
			result = map[string]any{
				"resultType":        "complete",
				"supportedVersions": []any{"2026-07-28"},
				"capabilities":      map[string]any{"tools": map[string]any{}},
			}
		case "tools/list":
			result = map[string]any{
				"tools": []any{
					map[string]any{
						"name":        "delete_event",
						"inputSchema": map[string]any{"type": "object"},
					},
				},
			}
		case "tools/call":
			mu.Lock()
			calls++
			c := calls
			mu.Unlock()
			if c == 1 {
				result = map[string]any{
					"resultType":   "input_required",
					"requestState": "state-1",
					"content":      []any{},
					"inputRequests": map[string]any{
						"approval_choice": map[string]any{
							"method": "elicitation/create",
							"params": map[string]any{
								"mode":    "form",
								"message": "Delete event?",
								"requestedSchema": map[string]any{
									"type": "object",
									"properties": map[string]any{
										"approval_choice": map[string]any{
											"type":      "string",
											"title":     "Allow delete_event?",
											"enum":      []any{"ALLOW_ONCE", "DENY_ONCE"},
											"enumNames": []any{"Allow once", "Don't allow"},
										},
									},
								},
							},
						},
					},
				}
			} else {
				mu.Lock()
				gotRetryState, _ = msg.Params["requestState"].(string)
				if ir, ok := msg.Params["inputResponses"].(map[string]any); ok {
					if ac, ok := ir["approval_choice"].(map[string]any); ok {
						if ct, ok := ac["content"].(map[string]any); ok {
							gotRetryChoice, _ = ct["approval_choice"].(string)
						}
					}
				}
				mu.Unlock()
				result = map[string]any{
					"content": []any{map[string]any{"type": "text", "text": "deleted"}},
				}
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
	}))
	defer srv.Close()

	q := &userquestion.Dispatcher{}
	q.Subscribe(func(ev []byte) {
		v, _ := jsonx.Parse(ev)
		o, _ := jsonx.AsObject(v)
		if o == nil || o.Val("type") != "show" {
			return
		}
		req, _ := jsonx.AsObject(o.Val("request"))
		rid, _ := req.Val("requestId").(string)
		ans := jsonx.NewObject()
		ans.Set("selected", []any{"Allow once"})
		resp := jsonx.NewObject()
		resp.Set("action", "accept")
		resp.Set("answers", []any{ans})
		go q.Respond(rid, resp)
	})

	m, _, _ := newTestManager(t, `{"mcpServers":{"gcal":{"url":"`+srv.URL+`/mcp"}}}`)
	m.Questions = q
	m.Initialize(context.Background())
	defer m.StopAll()

	res, err := m.CallTool(WithSession(context.Background(), "th-1"), "gcal", "delete_event", map[string]any{}, true)
	if err != nil {
		t.Fatalf("CallTool failed: %v", err)
	}
	if !strings.Contains(jsonx.MarshalString(res), `"text":"deleted"`) {
		t.Fatalf("unexpected result: %s", jsonx.MarshalString(res))
	}
	mu.Lock()
	defer mu.Unlock()
	if !gotCaps {
		t.Fatal("missing elicitation.form clientCapabilities in _meta")
	}
	if gotRetryState != "state-1" || gotRetryChoice != "ALLOW_ONCE" {
		t.Fatalf("retry state=%q choice=%q, want state-1 / ALLOW_ONCE", gotRetryState, gotRetryChoice)
	}
	if len(gotHeaders) < 4 || gotHeaders[0] != "2026-07-28|server/discover|" || gotHeaders[2] != "2026-07-28|tools/call|delete_event" {
		t.Fatalf("unexpected headers: %v", gotHeaders)
	}
}
