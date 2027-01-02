package llmproxy

import (
	"context"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// testdata/g272_prepare.json is Node's prepareProxyRequest (vitest, the
// provider resolve faked) for the Responses route; each answer's
// created_at and id are fixed (1700000000, resp_X) and the openai version
// in its headers is the bundled one (SDKVersion).

var g272RespID = regexp.MustCompile(`^resp_[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func g272Svc(e *g271Env) *Service {
	return &Service{Prepare: e.preparer(), Now: func() time.Time { return time.Unix(1700000000, 900_000_000) }}
}

// g272Prep runs the Responses prepare with a "Bearer k-test" key and fixes
// the answer's random id.
func g272Prep(t *testing.T, s *Service, in any) *jsonx.Object {
	t.Helper()
	got := s.prepareResponses(context.Background(), "p1", "Bearer k-test", true, in)
	if ro, ok := jsonx.AsObject(got.Val("responseObject")); got != nil && ok {
		if id, _ := ro.Val("id").(string); !g272RespID.MatchString(id) {
			t.Errorf("id %q", id)
		}
		ro.Set("id", "resp_X")
	}
	return got
}

// TestG272PrepareMirrorsNode: Go's answer is byte for byte Node's.
func TestG272PrepareMirrorsNode(t *testing.T) {
	raw, err := os.ReadFile("testdata/g272_prepare.json")
	if err != nil {
		t.Fatal(err)
	}
	fx := g271Obj(t, string(raw))
	cases, _ := jsonx.AsObject(fx.Val("cases"))
	if cases.Len() != 8 {
		t.Fatalf("cases: %d", cases.Len())
	}
	for _, name := range cases.Keys() {
		c, _ := jsonx.AsObject(cases.Val(name))
		e := newG271Env(t, name[strings.IndexByte(name, ' ')+1:])
		e.rt = Runtime{NodeVersion: fx.Val("node").(string), GOOS: "darwin", GOARCH: "arm64"}
		in := jsonx.DeepClone(c.Val("body"))
		before := jsonx.MarshalString(in)
		got := g272Prep(t, g272Svc(e), in)
		if got == nil {
			t.Errorf("%s: deferred; logs %q", name, e.logs)
			continue
		}
		if want := jsonx.MarshalString(c.Val("answer")); jsonx.MarshalString(got) != want {
			t.Errorf("%s:\n got %s\nwant %s", name, jsonx.MarshalString(got), want)
		}
		if jsonx.MarshalString(in) != before {
			t.Errorf("%s: the request body changed", name)
		}
	}
}

// TestG272PrepareReplies: the route's own error replies.
func TestG272PrepareReplies(t *testing.T) {
	req := func() any { return g271Obj(t, `{"model":"m","input":"hi"}`) }
	e := newG271Env(t, "https://up.example.invalid/v1")
	s := g272Svc(e)
	check := func(name string, got *jsonx.Object, status float64, want string) {
		t.Helper()
		if got == nil || got.Val("kind") != "reply" || got.Val("status") != status || got.Val("body") != want {
			t.Errorf("%s: %v", name, got)
		}
	}
	ctx := context.Background()
	check("no id", s.prepareResponses(ctx, "", "Bearer k", true, req()), 400,
		`{"error":{"message":"Provider ID is required in the URL path.","type":"invalid_request_error","code":"missing_provider_id"}}`)
	const noKey = `{"error":{"message":"API key is required. Provide it via Authorization header.","type":"authentication_error","code":"missing_api_key"}}`
	check("no header", s.prepareResponses(ctx, "p1", "", false, req()), 401, noKey)
	check("basic", s.prepareResponses(ctx, "p1", "Basic k", true, req()), 401, noKey)
	check("empty bearer", s.prepareResponses(ctx, "p1", "Bearer ", true, req()), 401, noKey)
	check("lower bearer", s.prepareResponses(ctx, "p1", "bearer k", true, req()), 401, noKey)
	e.row = nil
	check("no row", s.prepareResponses(ctx, "gone", "Bearer k", true, req()), 404,
		`{"error":{"message":"Provider not found: gone","type":"invalid_request_error","code":"provider_not_found"}}`)
}

// TestG272PrepareDefers: what Go's prepare leaves to Node's.
func TestG272PrepareDefers(t *testing.T) {
	const ok = `{"model":"m","input":"hi"}`
	long := `"call_` + strings.Repeat("x", 58) + "\U0001F600" + `"`
	for _, c := range []struct {
		name string
		id   string
		auth string
		body string
		set  func(e *g271Env)
	}{
		{name: "plugin", id: "plugin:x", body: ok},
		{name: "copilot", body: ok, set: func(e *g271Env) { e.row.Set("type", "copilot") }},
		{name: "row error", body: ok, set: func(e *g271Env) { e.rowErr = os.ErrNotExist }},
		{name: "no acp", body: ok, set: func(e *g271Env) { e.noACP = true }},
		{name: "no runtime", body: ok, set: func(e *g271Env) { e.rtOK = false }},
		{name: "org env", body: ok, set: func(e *g271Env) { e.env = map[string]string{"OPENAI_ORG_ID": "o"} }},
		{name: "odd key", auth: "Bearer a b", body: ok},
		{name: "odd base", body: ok, set: func(e *g271Env) { e.row.Set("baseURL", "https://Up.example.invalid/v1") }},
		{name: "empty base", body: ok, set: func(e *g271Env) { e.row.Set("baseURL", "") }},
		{name: "not an object", body: `[1]`},
		{name: "no model", body: `{"input":"hi"}`},
		{name: "model number", body: `{"model":5,"input":"hi"}`},
		{name: "models column string", body: `{"input":"hi"}`, set: func(e *g271Env) { e.row.Set("models", "ab") }},
		{name: "no input", body: `{"model":"m"}`},
		{name: "input item string", body: `{"model":"m","input":["hi"]}`},
		{name: "effort minimal", body: `{"model":"m","input":"hi","reasoning":{"effort":"minimal"}}`},
		{name: "text non-object", body: `{"model":"m","input":"hi","text":"low"}`},
		{name: "text format null", body: `{"model":"m","input":"hi","text":{"format":null,"verbosity":"low"}}`},
		{name: "text verbosity invalid", body: `{"model":"m","input":"hi","text":{"verbosity":"verbose"}}`},
		{name: "tools null", body: `{"model":"m","input":"hi","tools":null}`},
		{name: "include null", body: `{"model":"m","input":"hi","include":null}`},
		{name: "store string", body: `{"model":"m","input":"hi","store":"no"}`},
		{name: "function tool no name", body: `{"model":"m","input":"hi","tools":[{"type":"function"}]}`},
		{name: "tool proto", body: `{"model":"m","input":"hi","tools":[{"type":"x","__proto__":{}}]}`},
		{name: "params proto", body: `{"model":"m","input":"hi","tools":[{"type":"function","name":"f","parameters":{"__proto__":{}}}]}`},
		{name: "nested proto property", body: `{"model":"m","input":"hi","tools":[{"type":"function","name":"f","parameters":{"type":"object","properties":{"__proto__":{}}}}]}`},
		{name: "tuple items", body: `{"model":"m","input":"hi","tools":[{"type":"function","name":"f","parameters":{"type":"array","items":[{}]}}]}`},
		{name: "array properties", body: `{"model":"m","input":"hi","tools":[{"type":"function","name":"f","parameters":{"type":"object","properties":[]}}]}`},
		{name: "user output_text", body: `{"model":"m","input":[{"role":"user","content":[{"type":"output_text","text":"x"}]}]}`},
		{name: "loose message", body: `{"model":"m","input":[{"type":"message","role":"tool","content":"x"}]}`},
		{name: "output array", body: `{"model":"m","input":[{"type":"function_call_output","call_id":"c","output":[{"type":"input_text","text":"x"}]}]}`},
		{name: "call without name", body: `{"model":"m","input":[{"type":"function_call","call_id":"c","arguments":"{}"}]}`},
		{name: "split surrogate", body: `{"model":"m","input":[{"type":"function_call","call_id":` + long + `,"name":"f","arguments":"{}"}]}`},
		{name: "metadata 17", body: `{"model":"m","input":"hi","metadata":{"a":"","b":"","c":"","d":"","e":"","f":"","g":"","h":"","i":"","j":"","k":"","l":"","m":"","n":"","o":"","p":"","q":""}}`},
		{name: "metadata number", body: `{"model":"m","input":"hi","metadata":{"a":1}}`},
		{name: "max tokens fraction", body: `{"model":"m","input":"hi","max_output_tokens":1.5}`},
		{name: "max tokens negative", body: `{"model":"m","input":"hi","max_output_tokens":-1}`},
		{name: "temperature 3", body: `{"model":"m","input":"hi","temperature":3}`},
		{name: "top_p 2", body: `{"model":"m","input":"hi","top_p":2}`},
		{name: "schema name", body: `{"model":"m","input":"hi","text":{"format":{"type":"json_schema","name":"a b","schema":{}}}}`},
		{name: "tool_choice object", body: `{"model":"m","input":"hi","tool_choice":{"type":"custom","name":"f"}}`},
		{name: "kill switch", body: ok, set: func(e *g271Env) { t.Setenv("ALMA_NODE_PROXY_PREPARE", "1") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newG271Env(t, "https://up.example.invalid/v1")
			if c.set != nil {
				c.set(e)
			}
			id, auth := c.id, c.auth
			if id == "" {
				id = "p1"
			}
			if auth == "" {
				auth = "Bearer k-test"
			}
			b, err := jsonx.Parse([]byte(c.body))
			if err != nil {
				t.Fatal(err)
			}
			if got := g272Svc(e).prepareResponses(context.Background(), id, auth, true, b); got != nil {
				t.Errorf("served: %s", jsonx.MarshalString(got))
			}
		})
	}
}

// TestG272PrepareModel: the model resolveProxyRoute picks on this route.
func TestG272PrepareModel(t *testing.T) {
	for _, c := range []struct {
		name, body, target, models, want, log string
	}{
		{"acp", `{"model":"gpt-x","input":"hi"}`, "gpt-acp", `[]`, "gpt-acp", "[Responses API] Using user-selected model from ACP session: gpt-x -> gpt-acp"},
		{"acp no model", `{"input":"hi"}`, "gpt-acp", `[]`, "gpt-acp", "[Responses API] Using user-selected model from ACP session: undefined -> gpt-acp"},
		{"request", `{"model":"gpt-x","input":"hi"}`, "", `["e1"]`, "gpt-x", "[Responses API] Using request model: gpt-x"},
		{"first enabled", `{"model":"","input":"hi"}`, "", `["e1","e2"]`, "e1", "[Responses API] No model specified, using first enabled model: e1"},
	} {
		e := newG271Env(t, "https://up.example.invalid/v1")
		e.linked.target = c.target
		e.row.Set("models", jsonx.DeepClone(g271Obj(t, `{"m":`+c.models+`}`).Val("m")))
		got := g272Prep(t, g272Svc(e), g271Obj(t, c.body))
		ro, _ := jsonx.AsObject(got.Val("responseObject"))
		if got == nil || ro.Val("model") != c.want || len(e.logs) == 0 || e.logs[0] != c.log {
			t.Errorf("%s: %v %q", c.name, got, e.logs)
		}
	}
	// No model anywhere: zod rejects the body, so Node answers.
	e := newG271Env(t, "https://up.example.invalid/v1")
	if got := g272Svc(e).prepareResponses(context.Background(), "p1", "Bearer k", true, g271Obj(t, `{"input":"hi"}`)); got != nil {
		t.Errorf("no model: %v", got)
	}
}

// TestG272BaseURLs: the Responses route's defaults differ from the
// Anthropic route's for the coding plans and Google.
func TestG272BaseURLs(t *testing.T) {
	for typ, want := range map[string]string{
		"zai-coding-plan":  "https://api.openai.com/v1/chat/completions",
		"kimi-coding-plan": "https://api.openai.com/v1/chat/completions",
		"google":           "https://api.openai.com/v1/chat/completions",
		"deepseek":         "https://api.deepseek.com/chat/completions",
		"openrouter":       "https://openrouter.ai/api/v1/chat/completions",
	} {
		e := newG271Env(t, "")
		e.row.Set("type", typ)
		got := g272Prep(t, g272Svc(e), g271Obj(t, `{"model":"m","input":"hi"}`))
		chat, _ := jsonx.AsObject(got.Val("chat"))
		if got == nil || chat.Val("url") != want || chat.Val("timeoutMs") != 90000.0 {
			t.Errorf("%s: %v", typ, got)
		}
	}
}

// TestG272RouteServesWithoutNode: a Codex request is prepared, sent and
// answered with Node never asked.
func TestG272RouteServesWithoutNode(t *testing.T) {
	b := &fakeBridge{}
	f := &fakeFetch{}
	f.bare = append(f.bare, sseReply(
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"hello"},"finish_reason":null}]}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`[DONE]`,
	))
	s, _ := newSvc(b, f)
	e := newG271Env(t, "https://up.example.invalid/v1")
	s.Prepare = e.preparer()
	w, err := serve(t, s, "/proxy/p1/v1/responses", `{"model":"m","input":"hi","stream":true}`)
	if err != nil || w.Code != 200 || !strings.Contains(w.Body.String(), "response.completed") || !strings.Contains(w.Body.String(), `"delta":"hello"`) {
		t.Fatalf("%v %d %s", err, w.Code, w.Body.String())
	}
	if len(b.prepIn) != 0 {
		t.Fatalf("Node asked: %v", b.prepIn)
	}
	if len(f.sent) != 1 || f.sent[0].URL != "https://up.example.invalid/v1/chat/completions" {
		t.Fatalf("upstream: %+v", f.sent)
	}
}

// TestG272TextVerbosity verifies Codex ACP's text.verbosity payloads without
// text.format are accepted directly in Go without deferring to Node (#1205).
func TestG272TextVerbosity(t *testing.T) {
	for _, tc := range []struct {
		name           string
		body           string
		wantText       string
		wantRespFormat string
	}{
		{
			name:     "verbosity only",
			body:     `{"model":"m","input":"hi","text":{"verbosity":"low","extra":1}}`,
			wantText: `{"format":{"type":"text"},"verbosity":"low"}`,
		},
		{
			name:     "verbosity null",
			body:     `{"model":"m","input":"hi","text":{"verbosity":null}}`,
			wantText: `{"format":{"type":"text"},"verbosity":null}`,
		},
		{
			name:     "empty text object",
			body:     `{"model":"m","input":"hi","text":{}}`,
			wantText: `{"format":{"type":"text"}}`,
		},
		{
			name:           "format and verbosity",
			body:           `{"model":"m","input":"hi","text":{"format":{"type":"json_object"},"verbosity":"high"}}`,
			wantText:       `{"format":{"type":"json_object"},"verbosity":"high"}`,
			wantRespFormat: `{"type":"json_object"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newG271Env(t, "https://up.example.invalid/v1")
			got := g272Prep(t, g272Svc(e), g271Obj(t, tc.body))
			if got == nil {
				t.Fatalf("deferred to Node; logs %q", e.logs)
			}
			ro, _ := jsonx.AsObject(got.Val("responseObject"))
			if gotText := jsonx.MarshalString(ro.Val("text")); gotText != tc.wantText {
				t.Fatalf("responseObject.text = %s, want %s", gotText, tc.wantText)
			}
			chat, _ := jsonx.AsObject(got.Val("chat"))
			chatBody := g271Obj(t, chat.Val("body").(string))
			rf, hasRF := chatBody.Get("response_format")
			if tc.wantRespFormat == "" {
				if hasRF {
					t.Fatalf("unexpected response_format in chat body: %s", jsonx.MarshalString(rf))
				}
			} else if !hasRF || jsonx.MarshalString(rf) != tc.wantRespFormat {
				t.Fatalf("response_format = %v, want %s", rf, tc.wantRespFormat)
			}
		})
	}

	// End-to-end route with Codex's text.verbosity runs in Go without asking Node.
	b := &fakeBridge{}
	f := &fakeFetch{}
	f.bare = append(f.bare, sseReply(
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":null}]}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`[DONE]`,
	))
	s, _ := newSvc(b, f)
	e := newG271Env(t, "https://up.example.invalid/v1")
	s.Prepare = e.preparer()
	w, err := serve(t, s, "/proxy/p1/v1/responses", `{"model":"m","input":"hi","stream":true,"text":{"verbosity":"low"}}`)
	if err != nil || w.Code != 200 || !strings.Contains(w.Body.String(), `"text":{"format":{"type":"text"},"verbosity":"low"}`) || !strings.Contains(w.Body.String(), "response.completed") {
		t.Fatalf("%v %d %s", err, w.Code, w.Body.String())
	}
	if len(b.prepIn) != 0 {
		t.Fatalf("Node asked: %v", b.prepIn)
	}
}
