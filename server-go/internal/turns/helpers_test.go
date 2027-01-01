package turns

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

func TestStripNotification(t *testing.T) {
	text, n := stripNotification("hello <alma_notification> done! </alma_notification>world<alma_no")
	if text != "hello world" || n != "done!" {
		t.Fatalf("got %q %q", text, n)
	}
	text, n = stripNotification("a <alma_notification>still streaming")
	if text != "a " || n != "" {
		t.Fatalf("got %q %q", text, n)
	}
}

func TestStripNotificationJSONStrings(t *testing.T) {
	cases := []string{
		`{"text":"<alma_notification>keep-me</alma_notification>","ok":true}`,
		`{"text":"<alma_notification>","ok":true}`,
		`{"text":"<alma_notification></alma_notification>","ok":true}`,
		`{"text":"prefix <alma_notification>keep-me</alma_notification> suffix","ok":true}`,
		`{"text":"escaped \"quote\" <alma_notification>keep-me</alma_notification>","ok":true}`,
		`["<alma_notification>keep-me</alma_notification>"]`,
		`"<alma_notification>keep-me</alma_notification>"`,
		"{\n  \"text\" : \"<alma_notification>keep-me</alma_notification>\"\n}",
	}
	for _, text := range cases {
		if !json.Valid([]byte(text)) {
			t.Fatalf("invalid JSON fixture: %q", text)
		}
		if got, n := stripNotification(text); got != text || n != "" {
			t.Fatalf("JSON string changed: %q -> %q %q", text, got, n)
		}
	}

	jsonText := cases[0]
	if got, n := stripNotification(jsonText + "\n<alma_notification>done</alma_notification>"); got != jsonText+"\n" || n != "done" {
		t.Fatalf("real block after JSON: %q %q", got, n)
	}
	if got, n := stripNotification(`The board is 5". <alma_notification>done</alma_notification>`); got != `The board is 5". ` || n != "done" {
		t.Fatalf("prose quote swallowed notification: %q %q", got, n)
	}
}

func TestStripNotificationJSONStreaming(t *testing.T) {
	for _, full := range []string{
		`{"text":"<alma_notification>keep-me</alma_notification>","ok":true}`,
		`{"text":"<alma_notification>","ok":true}`,
		`{"text":"<alma_notification></alma_notification>","ok":true}`,
		`{"text":"escaped \"quote\" <alma_notification>keep-me</alma_notification>","ok":true}`,
	} {
		prev := ""
		runes := []rune(full)
		for n := 1; n <= len(runes); n++ {
			out, _ := stripNotification(string(runes[:n]))
			if !strings.HasPrefix(out, prev) {
				t.Fatalf("shrank at %d: %q after %q", n, out, prev)
			}
			prev = out
		}
		if prev != full {
			t.Fatalf("streamed JSON changed: %q -> %q", full, prev)
		}
	}
}

func TestStripNotificationFromPartsJSON(t *testing.T) {
	for _, result := range []string{
		`{"text":"<alma_notification>keep-me</alma_notification>","ok":true}`,
		`{"text":"<alma_notification>","ok":true}`,
		`{"text":"<alma_notification></alma_notification>","ok":true}`,
	} {
		input := jsjson.Obj("result", result)
		output := jsjson.Obj("result", result)
		parts := []ai.UIMessagePart{
			{Type: "text", Text: result},
			{Type: "tool-AttemptCompletion", Input: input, Output: output},
		}
		if n := stripNotificationFromParts(parts); n != "" {
			t.Fatalf("unexpected notification %q", n)
		}
		if parts[0].Text != result || input.GetString("result") != result || output.GetString("result") != result {
			t.Fatalf("JSON part changed: %+v input=%q output=%q", parts[0], input.GetString("result"), output.GetString("result"))
		}
	}

	jsonText := `{"text":"<alma_notification>keep-me</alma_notification>","ok":true}`
	parts := []ai.UIMessagePart{{Type: "text", Text: jsonText + "\n<alma_notification>done</alma_notification>"}}
	if n := stripNotificationFromParts(parts); n != "done" {
		t.Fatalf("notification = %q", n)
	}
	if parts[0].Text != jsonText+"\n" {
		t.Fatalf("text = %q", parts[0].Text)
	}

	input := jsjson.Obj("result", jsonText+"\n<alma_notification>done</alma_notification>")
	output := jsjson.Obj("result", jsonText+"\n<alma_notification>done</alma_notification>")
	parts = []ai.UIMessagePart{{Type: "tool-AttemptCompletion", Input: input, Output: output}}
	if n := stripNotificationFromParts(parts); n != "done" {
		t.Fatalf("AttemptCompletion notification = %q", n)
	}
	if input.GetString("result") != jsonText || output.GetString("result") != jsonText {
		t.Fatalf("AttemptCompletion results changed: input=%q output=%q", input.GetString("result"), output.GetString("result"))
	}
}

// A reply that names the tag keeps everything after the name (Discord: Ian),
// and the visible text still never shrinks while it streams.
func TestStripNotificationNamedTag(t *testing.T) {
	tail := strings.Repeat("后面这段说明一定要留着。", 100)
	for _, text := range []string{
		"结尾会加一个 `<alma_notification>` 块，" + tail,
		"例如 `<alma_notification>完成</alma_notification>` 这样写。",
		"先说 <alma_notification> 这个标签，" + tail,
	} {
		if got, n := stripNotification(text); got != text || n != "" {
			t.Fatalf("%.40q -> %.40q %q", text, got, n)
		}
	}
	text := "提到 `<alma_notification>`，" + tail + "\n\n<alma_notification>改好了</alma_notification>"
	if got, n := stripNotification(text); got != "提到 `<alma_notification>`，"+tail+"\n\n" || n != "改好了" {
		t.Fatalf("real block after a named one: %.40q %q", got, n)
	}
	for _, full := range []string{text, "先说 <alma_notification> 这个标签，" + tail, "正文。\n<alma_notification>改好了</alma_notification>"} {
		prev := ""
		runes := []rune(full)
		for n := 1; n <= len(runes); n++ {
			out, _ := stripNotification(string(runes[:n]))
			if !strings.HasPrefix(out, prev) {
				t.Fatalf("shrank at %d: %.40q after %.40q", n, out, prev)
			}
			prev = out
		}
	}
}

func TestMergeInjectedParts(t *testing.T) {
	id := "c1"
	parts := []ai.UIMessagePart{{Type: "text", Text: "a"}, {Type: "tool-X", ToolCallID: "c1"}, {Type: "text", Text: "b"}}
	inj := []injectedPart{{Part: ai.UIMessagePart{Type: "file", URL: "u2"}}, {AfterToolCallID: &id, Part: ai.UIMessagePart{Type: "file", URL: "u1"}}}
	out := mergeInjectedParts(parts, inj)
	var got []string
	for _, p := range out {
		got = append(got, p.Type+p.URL)
	}
	if strings.Join(got, ",") != "text,tool-X,fileu1,text,fileu2" {
		t.Fatalf("got %v", got)
	}
}

func TestToolSelectionPayload(t *testing.T) {
	if !isToolSelectionPayloadText("```json\n{\"tools\": [\"Bash\"], \"reasoning\": \"x\"}\n```") {
		t.Fatal("fenced payload not detected")
	}
	if isToolSelectionPayloadText(`{"tools": ["Bash"], "answer": 1}`) || isToolSelectionPayloadText("hello") {
		t.Fatal("false positive")
	}
}

func TestFindCutOffToolInput(t *testing.T) {
	parts := []ai.UIMessagePart{{Type: "tool-Write", State: ai.ToolStateInputStreaming}, {Type: "step-start"}}
	if got := findCutOffToolInput(parts); got != "Write" {
		t.Fatalf("got %q", got)
	}
	parts = append(parts, ai.UIMessagePart{Type: "text", Text: "x"})
	if got := findCutOffToolInput(parts); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestDropHollowAssistant(t *testing.T) {
	msgs := []ai.ModelMessage{{Role: "user", Content: "hi"}, {Role: "assistant", Parts: []ai.ModelPart{{Type: "reasoning", Text: "t"}}}, {Role: "assistant", Content: "ok"}}
	if got := dropHollowAssistantModelMessages(msgs); len(got) != 2 || got[1].Content != "ok" {
		t.Fatalf("got %+v", got)
	}
}

func decodeDeltas(t *testing.T, raw []json.RawMessage) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, r := range raw {
		var m map[string]any
		if err := json.Unmarshal(r, &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

func TestTrackerDeltas(t *testing.T) {
	tr := &tracker{}
	tr.init([]ai.UIMessagePart{{Type: "text", Text: "He", State: "streaming"}})
	if tr.seq != 1 {
		t.Fatalf("seq after init = %d, want 1 (Node's discarded part_add)", tr.seq)
	}
	ds := decodeDeltas(t, tr.deltas("m", "t", []ai.UIMessagePart{
		{Type: "text", Text: "Hello", State: "done"},
		{Type: "tool-Bash", ToolCallID: "c1", State: ai.ToolStateInputStreaming, Input: jsjson.Obj("command", "ls")},
	}))
	if len(ds) != 3 {
		t.Fatalf("deltas = %v", ds)
	}
	if ds[0]["type"] != "part_add" || ds[0]["seq"].(float64) != 2 {
		t.Fatalf("first = %v", ds[0])
	}
	if ds[1]["type"] != "text_append" || ds[1]["text"] != "llo" || ds[2]["type"] != "text_done" {
		t.Fatalf("deltas = %v", ds)
	}
	ds = decodeDeltas(t, tr.deltas("m", "t", []ai.UIMessagePart{
		{Type: "text", Text: "Hello", State: "done"},
		{Type: "tool-Bash", ToolCallID: "c1", State: ai.ToolStateOutputAvailable, Input: jsjson.Obj("command", "ls -la", "timeout", 5.0), Output: "ok"},
	}))
	var types []string
	for _, d := range ds {
		types = append(types, d["type"].(string))
	}
	if strings.Join(types, ",") != "tool_input_append,part_update,tool_output_set" {
		t.Fatalf("types = %v (%v)", types, ds)
	}
	if ds[0]["text"] != " -la" || ds[2]["output"] != "ok" || ds[2]["state"] != "output-available" {
		t.Fatalf("deltas = %v", ds)
	}
}

func TestFixSSELine(t *testing.T) {
	var activity int
	on := func() { activity++ }
	cases := map[string]string{
		"data: 42\n":      ": dropped non-object data\n",
		"data: [DONE]\n":  "data: [DONE]\n",
		": keepalive\r\n": ": keepalive\r\n",
		"\n":              "\n",
		`data: {"object":"chat.completion.chunk","usage":{"total_tokens":1}}` + "\n": `data: {"object":"chat.completion.chunk","usage":{"total_tokens":1},"choices":[]}` + "\n",
		`data: {"object":"chat.completion.chunk","choices":[]}` + "\n":               `data: {"object":"chat.completion.chunk","choices":[]}` + "\n",
	}
	for in, want := range cases {
		if got := string(fixSSELine([]byte(in), on)); got != want {
			t.Errorf("fix(%q) = %q, want %q", in, got, want)
		}
	}
	if activity != 4 {
		t.Fatalf("activity = %d, want 4 (every non-empty line but the keepalive)", activity)
	}
}

// network.ts isKeepaliveSSELine's cases.
func TestIsKeepaliveSSELine(t *testing.T) {
	cases := map[string]bool{
		": keepalive":                 true,
		"event: ping":                 true,
		`data: {"type":"ping"}`:       true,
		"event: response.in_progress": true,
		`data: {"type":"response.in_progress","response":{"id":"r","status":"in_progress","output":[{"type":"message"}]}}`: true,
		`data: {"type":"response.output_text.delta","delta":"hi"}`:                                                         false,
		"event: response.reasoning_summary_text.delta":                                                                     false,
		`data: {"choices":[{"delta":{"content":"\"type\":\"ping\""}}]}`:                                                    false,
		"data: [DONE]": false,
	}
	for in, want := range cases {
		if got := isKeepaliveSSELine([]byte(in)); got != want {
			t.Errorf("isKeepaliveSSELine(%q) = %v, want %v", in, got, want)
		}
	}
	// A stream of only keepalives (an upstream hung behind Magpie) wakes no watchdog.
	body := "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{}}\n\n" +
		strings.Repeat(": keepalive\n\n", 3) +
		strings.Repeat("event: response.in_progress\ndata: {\"type\":\"response.in_progress\",\"response\":{}}\n\n", 3)
	base := func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	calls := 0
	resp, err := withSSE(base, func() { calls++ }, nil)(&http.Request{})
	if err != nil {
		t.Fatal(err)
	}
	io.ReadAll(resp.Body)
	if calls != 0 {
		t.Fatalf("activity = %d, want 0", calls)
	}
}

func TestSSEFixReader(t *testing.T) {
	body := "data: 1\n\ndata: {\"a\":1}\n\ntrailing"
	base := func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream; charset=utf-8"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	resp, err := withSSE(base, nil, nil)(&http.Request{})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	if string(got) != ": dropped non-object data\n\ndata: {\"a\":1}\n\ntrailing" {
		t.Fatalf("got %q", got)
	}
}

type debugSink struct {
	active bool
	lines  []string
}

func (d *debugSink) SSEDebugActive() bool    { return d.active }
func (d *debugSink) SSEDebug(lines []string) { d.lines = append(d.lines, lines...) }

// The SSE debug stream sees each raw, non-empty line before the fix-ups,
// and nothing while no one listens.
func TestSSEFixDebugLines(t *testing.T) {
	body := "data: null\r\n\ndata: {\"object\":\"chat.completion.chunk\"}\n\ndata: [DONE]\n\ntrailing"
	for _, active := range []bool{true, false} {
		base := func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
		}
		sink := &debugSink{active: active}
		resp, err := withSSE(base, nil, sink)(&http.Request{})
		if err != nil {
			t.Fatal(err)
		}
		io.ReadAll(resp.Body)
		want := []string{"data: null\r", `data: {"object":"chat.completion.chunk"}`, "data: [DONE]"}
		if !active {
			want = nil
		}
		if fmt.Sprint(sink.lines) != fmt.Sprint(want) {
			t.Fatalf("active=%v: lines = %q", active, sink.lines)
		}
	}
}

func TestShouldAutoContinue(t *testing.T) {
	call := ai.StreamPart{Type: "tool-call"}
	cases := []struct {
		finish string
		parts  []ai.StreamPart
		cut    string
		want   bool
	}{
		{"stop", nil, "", false},
		{"tool-calls", nil, "", true},
		{"length", nil, "", true},
		{"other", []ai.StreamPart{call}, "", true},
		{"other", nil, "", false},
		{"stop", []ai.StreamPart{call}, "", true}, // unfinished tools
		{"stop", nil, "Write", true},
	}
	for _, c := range cases {
		if got := shouldAutoContinue(&ai.StepResult{FinishReason: c.finish, Content: c.parts}, c.cut); got != c.want {
			t.Errorf("%s %d %q: got %v", c.finish, len(c.parts), c.cut, got)
		}
	}
}

func TestAnnouncedNextStep(t *testing.T) {
	text := func(s string) []ai.StreamPart { return []ai.StreamPart{{Type: "text", Text: s}} }
	type tc struct {
		finish string
		parts  []ai.StreamPart
		want   bool
	}
	cases := []tc{
		{"stop", text("同时我先排查 19 的 .bashrc 有没有拖慢启动的东西："), true},
		{"stop", text("**Next, checking the logs:**\n"), true},
		{"stop", text("Done. Everything works."), false},
		{"stop", append(text("Running it:"), ai.StreamPart{Type: "tool-call"}), false},
		{"length", text("Running it:"), false},
		{"stop", nil, false},
	}
	// Discord: fan — 它会说好的，然后就没有下文了. The same cases as
	// electron/announced-next-step.test.ts.
	for _, s := range []string{"好的，我来看一下。", "好的，我这就去改", "收到，马上处理", "明白了。让我先看看日志", "好，我先跑一下测试。", "正在处理…", "OK, let me check the logs.", "Sure, I'll fix it now.", "Got it. I will now run the tests", "好嘞，我这就去核对 V89 切断点的精准帧，查 a.mp3 的时长信息，同时读取画布节点和 V81 分镜原文。", "好嘞，我这就先检查 V89 切断处的精确画面，同时对照画布节点规则一次性办妥！"} {
		cases = append(cases, tc{"stop", text(s), true})
	}
	for _, s := range []string{"已修好，测试都通过了。", "如果需要，我来改一下文档。", "If you want, I'll update the docs.", "我先到这，有问题再找我。", "后面我继续盯着。", "要我现在去改吗？", "Let me know if anything else breaks.", "I'll be here if you need anything.", "我改好了。", "好的", "改好了，我先到这，有问题再找我。", "我来总结的话，就是都通过了，要我继续吗？"} {
		cases = append(cases, tc{"stop", text(s), false})
	}
	for _, c := range cases {
		if got := announcedNextStep(&ai.StepResult{FinishReason: c.finish, Content: c.parts}); got != c.want {
			t.Errorf("%s %+v: got %v", c.finish, c.parts, got)
		}
	}
}

func TestToTurnError(t *testing.T) {
	e := toTurnError("boom")
	if e.Message != "boom" || e.Name != "Error" {
		t.Fatalf("got %+v", e)
	}
	e = toTurnError(&ai.RetryError{Message: "retries", LastError: io.EOF})
	if e.Name != "AI_RetryError" || e.LastError == nil || e.LastError.Message != "EOF" {
		t.Fatalf("got %+v", e)
	}
	// generation-error.ts limitResetAt reads the headers off the API error.
	e = toTurnError(&ai.RetryError{Message: "retries", LastError: &provider.APICallError{Message: "rate", StatusCode: 429, ResponseHeaders: map[string]string{"retry-after": "30"}}})
	if e.LastError == nil || e.LastError.ResponseHeaders["retry-after"] != "30" || e.LastError.StatusCode != 429 {
		t.Fatalf("headers lost: %+v", e.LastError)
	}
	if raw, _ := json.Marshal(e.LastError); !strings.Contains(string(raw), `"responseHeaders":{"retry-after":"30"}`) {
		t.Fatalf("wire = %s", raw)
	}
}

// A body cut off mid-stream is undici's `TypeError: terminated`, its cause the
// socket's; a fetch's own rejection and a stop are not.
func TestToTurnErrorTransportCut(t *testing.T) {
	cut := func(err any) string {
		e := toTurnError(err)
		s := e.Name + ": " + e.Message
		if e.Cause != nil {
			s += " <- " + e.Cause.Name + " [" + e.Cause.Code + "]: " + e.Cause.Message
		}
		return s
	}
	for _, tc := range []struct {
		err  any
		want string
	}{
		{io.ErrUnexpectedEOF, "TypeError: terminated <- SocketError [UND_ERR_SOCKET]: other side closed"},
		{fmt.Errorf("read body: %w", io.ErrUnexpectedEOF), "TypeError: terminated <- SocketError [UND_ERR_SOCKET]: other side closed"},
		{&net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)}, "TypeError: terminated <- Error [ECONNRESET]: read ECONNRESET"},
		{provider.NewAPICallError(provider.APICallError{Message: "Cannot connect to API: unexpected EOF", Cause: io.ErrUnexpectedEOF}, provider.Bool(true)), "AI_APICallError: Cannot connect to API: unexpected EOF <- Error []: unexpected EOF"},
		{fmt.Errorf("stopped: %w", context.Canceled), "AbortError: stopped: context canceled"},
		{io.EOF, "Error: EOF"},
	} {
		if got := cut(tc.err); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.err, got, tc.want)
		}
	}
	if cutError(io.ErrUnexpectedEOF) == nil {
		t.Fatal("cut not recognized")
	}
	t.Setenv("ALMA_NODE_TURN_CUT_ERROR", "1")
	if got := cut(io.ErrUnexpectedEOF); got != "Error: unexpected EOF" {
		t.Fatalf("kill switch: got %q", got)
	}
}

func TestTurnHeadersNameTheSession(t *testing.T) {
	h := turnHeaders(&nodebridge.TurnPrepareResponse{ThreadID: "th-1", RequestHeaders: map[string]string{"service_tier": "priority"}})
	if h["x-session-id"] != "th-1" || h["service_tier"] != "priority" || len(h) != 2 {
		t.Fatalf("headers %v", h)
	}
	if h := turnHeaders(&nodebridge.TurnPrepareResponse{}); len(h) != 0 {
		t.Fatalf("no thread: %v", h)
	}
}

// An API call error's request body rides its TurnError as Node's APICallError
// carries it (formatGenerationError's requestBody line), in the body's own key
// order, on a RetryError's lastError too; ALMA_NODE_TURN_ERROR_DETAIL=1 drops it.
func TestToTurnErrorRequestBody(t *testing.T) {
	body := jsjson.Obj("model", "m", "messages", []any{jsjson.Obj("role", "user", "content", "<hi>")}, "stream", true)
	api := &provider.APICallError{Message: "Bad Request", StatusCode: 400, URL: "http://x/v1/chat/completions", RequestBodyValues: body}
	want := `{"model":"m","messages":[{"role":"user","content":"<hi>"}],"stream":true}`
	if got := string(toTurnError(api).RequestBodyValues); got != want {
		t.Fatalf("APICallError body %s, want %s", got, want)
	}
	retry := &ai.RetryError{Message: "Failed after 3 attempts.", LastError: api}
	te := toTurnError(retry)
	if te.LastError == nil || string(te.LastError.RequestBodyValues) != want || te.RequestBodyValues != nil {
		t.Fatalf("RetryError: %+v", te)
	}
	wire, _ := json.Marshal(te)
	var back map[string]any
	if err := json.Unmarshal(wire, &back); err != nil {
		t.Fatal(err)
	}
	if rb := back["lastError"].(map[string]any)["requestBodyValues"].(map[string]any); rb["model"] != "m" {
		t.Fatalf("wire lastError: %s", wire)
	}
	if got := toTurnError(&provider.APICallError{Message: "x"}).RequestBodyValues; got != nil {
		t.Fatalf("no body: %s", got)
	}
	t.Setenv("ALMA_NODE_TURN_ERROR_DETAIL", "1")
	if got := toTurnError(api).RequestBodyValues; got != nil {
		t.Fatalf("kill switch: %s", got)
	}
}

// A captured stream error that is not an Error (an error chunk's object)
// carries its plain value, so Node formats it as it does its own capture.
func TestCapturedTurnErrorKeepsPlainValue(t *testing.T) {
	te := capturedTurnError(map[string]any{"message": "bad tail"})
	if string(te.Value) != `{"message":"bad tail"}` {
		t.Fatalf("value = %s", te.Value)
	}
	if te := capturedTurnError(fmt.Errorf("boom")); te.Value != nil || te.Message != "boom" {
		t.Fatalf("error: %+v", te)
	}
	t.Setenv("ALMA_NODE_TURN_CAPTURED_VALUE", "1")
	if te := capturedTurnError(map[string]any{"message": "bad tail"}); te.Value != nil {
		t.Fatalf("kill switch: value = %s", te.Value)
	}
}
