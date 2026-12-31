//go:build contract

package contract

import (
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/mockllm"
)

// TestCtBrowserToolsNative: in the native app's server (ALMA_NATIVE_BUNDLE=1)
// BrowserOpen, BrowserClick, BrowserType and BrowserEval go to the in-app browser host on
// /ws/iab-host — through Node's nativeIabBrowser.ts (node mode) or the Go
// turn's native_browser.go (go mode). The host gets the same requests (the
// thread's workspace, bound tab or not) and the model the same results, the
// host's errors included. Go's own requests are numbered r<n>; Node's,
// bridged through Go, n<n>: the ids show Go ran them.
//
//	ALMA_NATIVE_BUNDLE=1 CT_RUN=TestCtBrowserToolsNative sh scripts/contract.sh go
func TestCtBrowserToolsNative(t *testing.T) {
	if os.Getenv("ALMA_NATIVE_BUNDLE") != "1" {
		t.Skip("needs ALMA_NATIVE_BUNDLE=1 on the servers")
	}
	c := newClient(t)
	iabNoHost(t, c)
	llm := ctLLM(t)
	_, model := ctProvider(t, c, llm, "custom")
	wsID, _ := iabWorkspaceThread(t, c)
	tid := str(ctThread(t, c, map[string]any{"model": model, "workspaceId": wsID})["id"])
	ws := wsDial(t, "/ws/threads")

	// The page scripts BrowserRead and BrowserReadDom send (Node's, and Go's pinned copy).
	var scripts struct{ MainContent, ReadDom string }
	if b, err := os.ReadFile("../internal/turns/browser_scripts.json"); err != nil || json.Unmarshal(b, &scripts) != nil {
		t.Fatalf("browser_scripts.json: %v", err)
	}
	readDomCode := strings.TrimSpace(scripts.ReadDom)
	readCode := "({ url: location.href, title: document.title, html: " + strings.TrimSpace(scripts.MainContent) + " })"

	h := iabHost(t, c, nil, 0)
	h.setReply(func(op string, body map[string]any) (any, any, bool) {
		switch op {
		case "navigate":
			if body["url"] == "https://ct.example/broken" {
				return 502, map[string]any{"error": "The page did not load."}, true
			}
			return 200, map[string]any{"url": "https://ct.example/landed", "title": "CT Page"}, true
		case "click":
			if body["selector"] == "#missing" {
				return 200, map[string]any{"success": false}, true
			}
			return 200, map[string]any{"success": true}, true
		case "type":
			if body["pressEnter"] == true {
				return 500, map[string]any{}, true
			}
			return 200, map[string]any{"success": false, "error": "Not an input"}, true
		case "back":
			return 200, map[string]any{"success": true}, true
		case "forward":
			return 200, map[string]any{"success": false}, true
		case "reload":
			return 200, map[string]any{}, true
		case "info":
			return 200, map[string]any{"url": "https://ct.example/now", "title": "Now"}, true
		case "eval":
			switch body["code"] {
			case readDomCode:
				return 200, map[string]any{"success": true, "value": []any{map[string]any{"tag": "a", "selector": "#go"}}}, true
			case readCode:
				return 200, map[string]any{"success": true, "value": map[string]any{"url": "https://ct.example/now", "title": "Now",
					"html": `<h2>Hello</h2><p>x  <a href="https://ct.example/a">link</a></p>`}}, true
			}
			if body["code"] == "boom" {
				return 200, map[string]any{"success": false, "error": "ReferenceError: boom is not defined"}, true
			}
			return 200, map[string]any{"success": true, "value": map[string]any{"t": "CT Page", "n": []any{1, 2.5}}}, true
		}
		return 404, map[string]any{"error": "unexpected op " + op}, true
	})

	// Turn 1: no tab is bound to the workspace yet, so only navigate names
	// it. Turn 2: the host lists the thread's tab, and click and type name
	// the workspace too.
	turn1 := []mockllm.ToolCall{
		{ID: "call_bt_open", Name: "BrowserOpen", Args: `{"url":"https://ct.example/start"}`},
		{ID: "call_bt_open_err", Name: "BrowserOpen", Args: `{"url":"https://ct.example/broken"}`},
		{ID: "call_bt_click_unbound", Name: "BrowserClick", Args: `{"selector":"#go"}`},
	}
	turn2 := []mockllm.ToolCall{
		{ID: "call_bt_click", Name: "BrowserClick", Args: `{"selector":"#go"}`},
		{ID: "call_bt_click_no", Name: "BrowserClick", Args: `{"selector":"#missing"}`},
		{ID: "call_bt_type", Name: "BrowserType", Args: `{"selector":"#q","text":"héllo"}`},
		{ID: "call_bt_type_err", Name: "BrowserType", Args: `{"selector":"#q","text":"x","pressEnter":true}`},
		{ID: "call_bt_eval", Name: "BrowserEval", Args: `{"code":" document.title; "}`},
		{ID: "call_bt_eval_err", Name: "BrowserEval", Args: `{"code":"boom"}`},
	}
	turn3 := []mockllm.ToolCall{
		{ID: "call_bt_back", Name: "BrowserBack", Args: `{}`},
		{ID: "call_bt_forward", Name: "BrowserForward", Args: `{}`},
		{ID: "call_bt_reload", Name: "BrowserReload", Args: `{}`},
		{ID: "call_bt_close", Name: "BrowserClose", Args: `{}`},
		{ID: "call_bt_readdom", Name: "BrowserReadDom", Args: `{}`},
		{ID: "call_bt_read", Name: "BrowserRead", Args: `{}`},
	}
	var evs []map[string]any
	runTurn := func(tag string, calls []mockllm.ToolCall) {
		var load []mockllm.ToolCall
		for _, n := range []string{"BrowserOpen", "BrowserClick", "BrowserType", "BrowserEval"} {
			load = append(load, mockllm.ToolCall{ID: "call_" + tag + "_load_" + n, Name: n, Args: `{}`})
		}
		if tag == "ct-browser-three" {
			// First calls of these tools in the thread: they only load ("not
			// loaded yet; it is loaded now").
			load = nil
			for _, c := range calls {
				load = append(load, mockllm.ToolCall{ID: "call_" + tag + "_load_" + c.Name, Name: c.Name, Args: `{}`})
			}
		}
		loaded := load[len(load)-1].ID
		last := calls[len(calls)-1].ID
		// The prompt names the turn: the second turn's history holds the first's results.
		mine := func(r *mockllm.Request) bool { return r.Stream && strings.Contains(r.LastUserText(), tag) }
		llm.On(func(r *mockllm.Request) bool { return mine(r) && r.HasToolResult(last) }, mockllm.Reply{Text: tag + " done"})
		llm.Once(func(r *mockllm.Request) bool {
			return mine(r) && r.HasToolResult(loaded) && !r.HasToolResult(last)
		}, mockllm.Reply{ToolCalls: calls})
		llm.Once(func(r *mockllm.Request) bool {
			return mine(r) && !r.HasToolResult(loaded)
		}, mockllm.Reply{ToolCalls: load})
		evs = append(evs, turnEvents(t, ws, generate(t, ws, tid, model, tag+" go"), tid)...)
	}
	runTurn("ct-browser-one", turn1)
	h.p.send(map[string]any{"type": "targets", "targets": []any{map[string]any{"workspaceId": wsID, "id": "t1"}}})
	eventually(t, 5*time.Second, "bound tab", func() bool {
		ts, _ := c.get("/api/iab/host").Want(200).Obj()["targets"].([]any)
		return len(ts) == 1
	})
	runTurn("ct-browser-two", turn2)
	runTurn("ct-browser-three", turn3)
	calls := append(append(append([]mockllm.ToolCall{}, turn1...), turn2...), turn3...)

	results := map[string]string{}
	for _, r := range llm.RequestsOf(mockllm.KindChat) {
		if !r.Stream {
			continue
		}
		var body any
		if err := json.Unmarshal(r.Body, &body); err != nil {
			t.Fatal(err)
		}
		var walk func(v any)
		walk = func(v any) {
			switch x := v.(type) {
			case map[string]any:
				if id, ok := x["tool_call_id"].(string); ok {
					if s, ok := x["content"].(string); ok {
						results[id] = s
					} else {
						b, _ := json.Marshal(x["content"])
						results[id] = string(b)
					}
				}
				for _, e := range x {
					walk(e)
				}
			case []any:
				for _, e := range x {
					walk(e)
				}
			}
		}
		walk(body)
	}
	const hint = " To read a page without the browser, use WebFetch; to search, use WebSearch."
	want := map[string]string{
		"call_bt_open":          `{"url":"https://ct.example/landed","title":"CT Page"}`,
		"call_bt_open_err":      "The page did not load." + hint,
		"call_bt_click_unbound": `{"success":true}`,
		"call_bt_click":         `{"success":true}`,
		"call_bt_click_no":      `{"success":false,"error":"Could not click #missing"}`,
		"call_bt_type":          `{"success":false,"error":"Not an input"}`,
		"call_bt_type_err":      `{"success":false,"error":"In-app browser type failed (HTTP 500).` + hint + `"}`,
		"call_bt_eval":          `{"result":"{\n  \"n\": [\n    1,\n    2.5\n  ],\n  \"t\": \"CT Page\"\n}"}`,
		"call_bt_eval_err":      `{"result":"","error":"ReferenceError: boom is not defined"}`,
		"call_bt_back":          `{"success":true,"url":"https://ct.example/now","title":"Now"}`,
		"call_bt_forward":       `{"success":false,"url":"https://ct.example/now","title":"Now"}`,
		"call_bt_reload":        `{"url":"https://ct.example/now","title":"Now"}`,
		"call_bt_close":         `{"closed":true}`,
		"call_bt_readdom":       `{"url":"https://ct.example/now","title":"Now","elements":"[\n  {\n    \"selector\": \"#go\",\n    \"tag\": \"a\"\n  }\n]"}`,
		"call_bt_read":          `{"url":"https://ct.example/now","title":"Now","markdown":"## Hello\n\nx [link](https://ct.example/a)","truncated":false}`,
	}
	for _, call := range calls {
		got, ok := results[call.ID]
		if !ok {
			t.Errorf("%s: no tool result; types %v", call.ID, evTypes(evs))
			continue
		}
		t.Logf("%s => %s", call.ID, got)
		if w := want[call.ID]; !ctWildMatch(w, got) {
			t.Errorf("%s:\n got %s\nwant %s", call.ID, got, w)
		}
	}

	// The thrown error is the persisted part's errorText; a click's failure is its output.
	parts := map[string]string{}
	for _, m := range c.get("/api/threads/" + esc(tid) + "/messages").Want(200).Arr() {
		ps, _ := dig(m, "message", "parts").([]any)
		for _, p := range ps {
			if id := str(dig(p, "toolCallId")); strings.HasPrefix(id, "call_bt_") && !strings.Contains(id, "_load_") {
				b, _ := json.Marshal(map[string]any{"state": dig(p, "state"), "errorText": dig(p, "errorText"), "output": dig(p, "output")})
				parts[id] = string(b)
			}
		}
	}
	for id, w := range map[string]string{
		"call_bt_open":     `{"errorText":null,"output":{"title":"CT Page","url":"https://ct.example/landed"},"state":"output-available"}`,
		"call_bt_open_err": `{"errorText":"The page did not load.` + hint + `","output":null,"state":"output-error"}`,
		"call_bt_click_no": `{"errorText":null,"output":{"error":"Could not click #missing","success":false},"state":"output-available"}`,
	} {
		if parts[id] != w {
			t.Errorf("part %s:\n got %s\nwant %s", id, parts[id], w)
		}
	}

	// What the host was asked (a step's calls run at once: in any order).
	var got []string
	for _, m := range h.p.received(func(m map[string]any) bool { return m["type"] == "request" }) {
		id := str(m["id"])
		if !strings.HasPrefix(id, "r") {
			t.Errorf("request %s %v: not the Go server's own (r<n>)", id, m["op"])
		}
		body, _ := m["body"].(map[string]any)
		switch body["code"] {
		case readDomCode:
			body["code"] = "READ_DOM_SCRIPT"
		case readCode:
			body["code"] = "READ_SCRIPT"
		}
		b, _ := json.Marshal(body)
		got = append(got, str(m["op"])+" "+strings.ReplaceAll(strings.ReplaceAll(string(b), tid, "<thread>"), wsID, "<ws>"))
	}
	wantReqs := []string{
		`navigate {"thread":"<thread>","url":"https://ct.example/start","workspace":"<ws>"}`,
		`navigate {"thread":"<thread>","url":"https://ct.example/broken","workspace":"<ws>"}`,
		`click {"selector":"#go","thread":"<thread>"}`,
		`click {"selector":"#go","thread":"<thread>","workspace":"<ws>"}`,
		`click {"selector":"#missing","thread":"<thread>","workspace":"<ws>"}`,
		`type {"pressEnter":false,"selector":"#q","text":"héllo","thread":"<thread>","workspace":"<ws>"}`,
		`type {"pressEnter":true,"selector":"#q","text":"x","thread":"<thread>","workspace":"<ws>"}`,
		`eval {"code":"document.title","thread":"<thread>","workspace":"<ws>"}`,
		`eval {"code":"boom","thread":"<thread>","workspace":"<ws>"}`,
		`back {"thread":"<thread>","workspace":"<ws>"}`,
		`forward {"thread":"<thread>","workspace":"<ws>"}`,
		`reload {"thread":"<thread>","workspace":"<ws>"}`,
		`eval {"code":"READ_DOM_SCRIPT","thread":"<thread>","workspace":"<ws>"}`,
		`eval {"code":"READ_SCRIPT","thread":"<thread>","workspace":"<ws>"}`,
		`info {"thread":"<thread>","workspace":"<ws>"}`,
		`info {"thread":"<thread>","workspace":"<ws>"}`,
		`info {"thread":"<thread>","workspace":"<ws>"}`,
		`info {"thread":"<thread>","workspace":"<ws>"}`,
	}
	sort.Strings(got)
	sort.Strings(wantReqs)
	if strings.Join(got, "\n") != strings.Join(wantReqs, "\n") {
		t.Errorf("host requests:\n got %s\nwant %s", strings.Join(got, "\n"), strings.Join(wantReqs, "\n"))
	}
}

// BrowserScreenshot in the native app: on a vision model the image reaches
// the model; on a model that cannot see images, the vision gate's reason
// does, and the host is never asked. The same in both modes (Go's own host
// requests are r<n>).
func TestCtBrowserScreenshotNative(t *testing.T) {
	if os.Getenv("ALMA_NATIVE_BUNDLE") != "1" {
		t.Skip("needs ALMA_NATIVE_BUNDLE=1 on the servers")
	}
	c := newClient(t)
	iabNoHost(t, c)
	llm := ctLLM(t)
	vision := b5Provider(t, c, llm, "custom", map[string]any{"apiFormat": "openai-chat"},
		map[string]any{"capabilityOverrides": map[string]any{"functionCalling": true, "vision": true}})
	plain := b5Provider(t, c, llm, "custom", map[string]any{"apiFormat": "openai-chat"},
		map[string]any{"capabilityOverrides": map[string]any{"functionCalling": true, "vision": false}})
	ws := wsDial(t, "/ws/threads")
	const png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

	h := iabHost(t, c, nil, 0)
	h.setReply(func(op string, body map[string]any) (any, any, bool) {
		if op == "screenshot" {
			return 200, map[string]any{"image_base64": png, "width": 1280, "height": 720, "url": "https://ct.example/shot", "title": "Shot"}, true
		}
		return 404, map[string]any{"error": "unexpected " + op}, true
	})

	results := map[string]string{}
	threads := map[string]string{}
	for _, tc := range []struct{ tag, model string }{{"ct-shot-vision", vision}, {"ct-shot-plain", plain}} {
		tag := tc.tag
		tid := str(ctThread(t, c, map[string]any{"model": tc.model})["id"])
		threads[tag] = tid
		load := []mockllm.ToolCall{{ID: "call_" + tag + "_load", Name: "BrowserScreenshot", Args: `{}`}}
		call := []mockllm.ToolCall{{ID: "call_" + tag, Name: "BrowserScreenshot", Args: `{}`}}
		mine := func(r *mockllm.Request) bool { return r.Stream && strings.Contains(r.LastUserText(), tag) }
		llm.On(func(r *mockllm.Request) bool { return mine(r) && r.HasToolResult(call[0].ID) }, mockllm.Reply{Text: tag + " done"})
		llm.Once(func(r *mockllm.Request) bool {
			return mine(r) && r.HasToolResult(load[0].ID) && !r.HasToolResult(call[0].ID)
		},
			mockllm.Reply{ToolCalls: call})
		llm.Once(func(r *mockllm.Request) bool { return mine(r) && !r.HasToolResult(load[0].ID) }, mockllm.Reply{ToolCalls: load})
		turnEvents(t, ws, generate(t, ws, tid, tc.model, tag+" go"), tid)
	}
	for _, r := range llm.RequestsOf(mockllm.KindChat) {
		if !r.Stream {
			continue
		}
		var body struct {
			Messages []map[string]any `json:"messages"`
		}
		if err := json.Unmarshal(r.Body, &body); err != nil {
			t.Fatal(err)
		}
		// The tool message and any user message after it (an image a tool
		// returned goes to openai-chat as a user message).
		for i, m := range body.Messages {
			id, _ := m["tool_call_id"].(string)
			if !strings.HasPrefix(id, "call_ct-shot-") || strings.HasSuffix(id, "_load") {
				continue
			}
			b, _ := json.Marshal(body.Messages[i:])
			results[id] = string(b)
		}
	}
	const reason = "Image inspection is unavailable because the active model does not support image input. Use DOM/text reading tools instead and tell the user that visual verification was not performed. Do not retry screenshots."
	for id, w := range map[string]string{
		"call_ct-shot-vision": `[{"cache_control":{"type":"ephemeral"},"content":"[{\"type\":\"text\",\"text\":\"Browser screenshot (1280x720) - Shot (https://ct.example/shot)\"}]","role":"tool","tool_call_id":"call_ct-shot-vision"},` +
			`{"content":[{"text":"Images returned by the preceding tool call:","type":"text"},{"text":"Image 1 of 1, from BrowserScreenshot:","type":"text"},{"image_url":{"url":"data:image/png;base64,` + png + `"},"type":"image_url"}],"role":"user"}]`,
		"call_ct-shot-plain": `[{"cache_control":{"type":"ephemeral"},"content":"` + reason + `","role":"tool","tool_call_id":"call_ct-shot-plain"}]`,
	} {
		t.Logf("%s => %s", id, results[id])
		if results[id] != w {
			t.Errorf("%s:\n got %s\nwant %s", id, results[id], w)
		}
	}

	// The persisted outputs: the screenshot result, and the gate's reason.
	for tag, w := range map[string]string{
		// The stored part keeps the image in the inline-image cache.
		"ct-shot-vision": `{"height":720,"image_cache_file":"inline-c414cd0e204de974.jpg","success":true,"title":"Shot","url":"https://ct.example/shot","width":1280}`,
		"ct-shot-plain":  `"` + reason + `"`,
	} {
		got := ""
		for _, m := range c.get("/api/threads/" + esc(threads[tag]) + "/messages").Want(200).Arr() {
			ps, _ := dig(m, "message", "parts").([]any)
			for _, p := range ps {
				if str(dig(p, "toolCallId")) == "call_"+tag {
					b, _ := json.Marshal(dig(p, "output"))
					got = string(b)
				}
			}
		}
		if got != w {
			t.Errorf("part %s:\n got %s\nwant %s", tag, got, w)
		}
	}

	var reqs []string
	for _, m := range h.p.received(func(m map[string]any) bool { return m["type"] == "request" }) {
		id := str(m["id"])
		if !strings.HasPrefix(id, "r") {
			t.Errorf("request %s %v: not the Go server's own (r<n>)", id, m["op"])
		}
		b, _ := json.Marshal(m["body"])
		reqs = append(reqs, str(m["op"])+" "+strings.ReplaceAll(string(b), threads["ct-shot-vision"], "<thread>"))
	}
	// The vision thread's call (its first only loads the tool); the other
	// thread's never reaches the host.
	if w := "screenshot {\"thread\":\"<thread>\"}"; strings.Join(reqs, "\n") != w {
		t.Errorf("host requests: got %q want %q", reqs, w)
	}
}
