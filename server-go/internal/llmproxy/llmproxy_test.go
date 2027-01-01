package llmproxy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/providers"
	"github.com/yetone/alma/server-go/internal/router"
)

// ---- fakes -----------------------------------------------------------------

type fakeBridge struct {
	mu      sync.Mutex
	answer  string
	err     error
	apiType []string
	prepIn  []string
}

func (b *fakeBridge) ProxyPrepare(_ context.Context, route, pid, auth string, hasAuth bool, body any) (*jsonx.Object, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.prepIn = append(b.prepIn, route+"|"+pid+"|"+auth+"|"+jsonx.MarshalString(body))
	if b.err != nil {
		return nil, b.err
	}
	v, err := jsonx.Parse([]byte(b.answer))
	if err != nil {
		return nil, err
	}
	o, _ := jsonx.AsObject(v)
	return o, nil
}

func (b *fakeBridge) ProxyJSONError(_ context.Context, text string) (string, error) {
	return "Unexpected token in JSON: " + text, nil
}

func (b *fakeBridge) ProxyAPIType(_ context.Context, base, model, typ string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.apiType = append(b.apiType, base+"|"+model+"|"+typ)
	return nil
}

type reply struct {
	status int
	header http.Header
	body   io.ReadCloser
	err    error
}

type fakeFetch struct {
	mu        sync.Mutex
	preflight error
	bare      []reply
	net       []reply
	sent      []providers.StreamRequest
}

func (f *fakeFetch) Preflight(context.Context, bool, providers.StreamRequest) error {
	return f.preflight
}

func (f *fakeFetch) pop(q *[]reply, req providers.StreamRequest) (*providers.StreamResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, req)
	if len(*q) == 0 {
		return nil, errors.New("no reply queued")
	}
	r := (*q)[0]
	*q = (*q)[1:]
	if r.err != nil {
		return nil, r.err
	}
	h := r.header
	if h == nil {
		h = http.Header{}
	}
	return &providers.StreamResponse{Status: r.status, Header: h, Body: r.body}, nil
}

func (f *fakeFetch) Bare(_ context.Context, req providers.StreamRequest) (*providers.StreamResponse, error) {
	return f.pop(&f.bare, req)
}

func (f *fakeFetch) Net(_ context.Context, req providers.StreamRequest) (*providers.StreamResponse, error) {
	return f.pop(&f.net, req)
}

func body(s string) io.ReadCloser { return io.NopCloser(strings.NewReader(s)) }

func sseReply(events ...string) reply {
	var b strings.Builder
	for _, e := range events {
		b.WriteString("data: " + e + "\n\n")
	}
	b.WriteString("data: [DONE]\n\n")
	return reply{status: 200, header: http.Header{"Content-Type": {"text/event-stream"}}, body: body(b.String())}
}

func jsonReply(status int, s string) reply {
	return reply{status: status, header: http.Header{"Content-Type": {"application/json"}}, body: body(s)}
}

const upChat = `{"url":"http://up/v1/chat/completions","headers":[["x-stainless-retry-count","0"],["content-type","application/json"]],"body":"{}"}`
const upResp = `{"url":"http://up/v1/responses","headers":[["content-type","application/json"]],"body":"{}"}`

func anthropicAnswer(stream bool, cached string) string {
	s := "false"
	if stream {
		s = "true"
	}
	if cached == "responses" {
		return `{"kind":"go","route":"anthropic","stream":` + s + `,"model":"m1","baseUrl":"http://up/v1","cachedApiType":"responses","responses":` + upResp + `}`
	}
	return `{"kind":"go","route":"anthropic","stream":` + s + `,"model":"m1","baseUrl":"http://up/v1","cachedApiType":null,"chat":` + upChat + `,"responses":` + upResp + `}`
}

func responsesAnswer(stream bool) string {
	s := "false"
	if stream {
		s = "true"
	}
	return `{"kind":"go","route":"responses","stream":` + s + `,"responseObject":{"id":"resp_1","object":"response","status":"in_progress","output":[]},"chat":` + upChat + `}`
}

func newSvc(b *fakeBridge, f *fakeFetch) (*Service, *[]time.Duration) {
	var slept []time.Duration
	return &Service{Bridge: b, Fetch: f, Sleep: func(_ context.Context, d time.Duration) { slept = append(slept, d) },
		Rand: func() float64 { return 0 }}, &slept
}

// serve runs one request through the registry, as the server does.
func serve(t *testing.T, s *Service, path, reqBody string) (*httptest.ResponseRecorder, error) {
	t.Helper()
	reg := router.New("")
	s.Register(reg)
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(reqBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer k")
	rt := reg.Lookup(req)
	if rt == nil {
		t.Fatalf("no route for %s", path)
	}
	rec := httptest.NewRecorder()
	raw, over, _ := httpx.ReadBody(req, httpx.BodyLimit)
	return rec, rt.Handler(rec, req, raw, over)
}

// sseEvents returns the data lines of an event-stream answer.
func dataLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(l, "data: ") {
			out = append(out, l[6:])
		}
	}
	return out
}

func eventTypes(t *testing.T, s string) []string {
	t.Helper()
	var out []string
	for _, d := range dataLines(s) {
		v, err := jsonx.Parse([]byte(d))
		if err != nil {
			t.Fatalf("bad event %q: %v", d, err)
		}
		o, _ := jsonx.AsObject(v)
		out = append(out, toStr(o.Val("type")))
	}
	return out
}

// ---- routing ---------------------------------------------------------------

func TestPrepareDefersAndReplies(t *testing.T) {
	for _, tc := range []struct {
		name, answer string
		bridgeErr    error
		preflight    error
		defer_       bool
	}{
		{name: "node", answer: `{"kind":"node","reason":"google"}`, defer_: true},
		{name: "bridge error", bridgeErr: errors.New("down"), defer_: true},
		{name: "unknown kind", answer: `{"kind":"plugin"}`, defer_: true},
		{name: "bad upstream", answer: `{"kind":"go","route":"anthropic","stream":true,"model":"m","baseUrl":"b","cachedApiType":null,"chat":{"url":1},"responses":` + upResp + `}`, defer_: true},
		{name: "chat missing while not cached", answer: `{"kind":"go","route":"anthropic","stream":true,"model":"m","baseUrl":"b","cachedApiType":null,"responses":` + upResp + `}`, defer_: true},
		{name: "preflight refuses", answer: anthropicAnswer(true, ""), preflight: errors.New("unported"), defer_: true},
		{name: "reply", answer: `{"kind":"reply","status":400,"body":"{\"type\":\"error\"}"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &fakeBridge{answer: tc.answer, err: tc.bridgeErr}
			f := &fakeFetch{preflight: tc.preflight}
			s, _ := newSvc(b, f)
			rec, err := serve(t, s, "/anthropic-proxy/p%201/v1/messages", `{"model":"m"}`)
			if tc.defer_ {
				if !errors.Is(err, httpx.ErrDefer) || rec.Body.Len() != 0 || len(f.sent) != 0 {
					t.Fatalf("want a clean defer, got err=%v body=%q sent=%d", err, rec.Body.String(), len(f.sent))
				}
				return
			}
			if err != nil || rec.Code != 400 || rec.Body.String() != `{"type":"error"}` {
				t.Fatalf("reply: err=%v %d %q", err, rec.Code, rec.Body.String())
			}
			if got := b.prepIn[0]; got != `anthropic|p 1|Bearer k|{"model":"m"}` {
				t.Fatalf("prepare input %q", got)
			}
		})
	}
}

func TestNonJSONBodyDefers(t *testing.T) {
	b := &fakeBridge{answer: responsesAnswer(true)}
	s, _ := newSvc(b, &fakeFetch{})
	if _, err := serve(t, s, "/proxy/p/responses", `[1]`); !errors.Is(err, httpx.ErrDefer) || len(b.prepIn) != 0 {
		t.Fatalf("err=%v prepare=%v", err, b.prepIn)
	}
}

// ---- Responses route -------------------------------------------------------

func TestResponsesStream(t *testing.T) {
	f := &fakeFetch{bare: []reply{sseReply(
		`{"choices":[{"delta":{"reasoning_content":"hmm"}}]}`,
		`{"choices":[{"delta":{"content":"Hi"}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"id":"call_x","function":{"name":"f","arguments":"{}"}}]}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`,
	)}}
	s, _ := newSvc(&fakeBridge{answer: responsesAnswer(true)}, f)
	rec, err := serve(t, s, "/proxy/p/v1/responses", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content-type %q", ct)
	}
	got := strings.Join(eventTypes(t, rec.Body.String()), ",")
	want := "response.created,response.in_progress," +
		"response.output_item.added,response.content_part.added,response.reasoning_text.delta," +
		"response.reasoning_text.done,response.content_part.done,response.output_item.done," +
		"response.output_item.added,response.content_part.added,response.output_text.delta," +
		"response.output_item.added,response.function_call_arguments.delta," +
		"response.function_call_arguments.done,response.output_item.done,response.completed"
	if got != want {
		t.Fatalf("events\n got %s\nwant %s", got, want)
	}
	last := dataLines(rec.Body.String())
	if !strings.Contains(last[len(last)-1], `"usage":{"input_tokens":3,"input_tokens_details":{"cached_tokens":0},"output_tokens":4,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":7}`) {
		t.Fatalf("completed: %s", last[len(last)-1])
	}
	for i, d := range last {
		if !strings.HasSuffix(d, `"sequence_number":`+itoa(i)+`}`) {
			t.Fatalf("event %d does not end with its sequence number: %s", i, d)
		}
	}
}

// TestResponsesCustomToolStream: a chat function call to a freeform ("custom")
// tool goes back to the client as a custom_tool_call whose input is the raw
// string the model put in `input`, not the JSON wrapper.
func TestResponsesCustomToolStream(t *testing.T) {
	answer := `{"kind":"go","route":"responses","stream":true,` +
		`"responseObject":{"id":"resp_1","object":"response","status":"in_progress","output":[],` +
		`"tools":[{"type":"custom","name":"exec","description":"Run JS"},{"type":"function","name":"wait","description":"wait"}]},` +
		`"chat":` + upChat + `}`
	f := &fakeFetch{bare: []reply{sseReply(
		`{"choices":[{"delta":{"tool_calls":[{"id":"call_9","function":{"name":"exec","arguments":"{\"input\":\"line1\\n"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"line2\"}"}}]}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
	)}}
	s, _ := newSvc(&fakeBridge{answer: answer}, f)
	rec, err := serve(t, s, "/proxy/p/v1/responses", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(eventTypes(t, rec.Body.String()), ",")
	want := "response.created,response.in_progress," +
		"response.output_item.added,response.custom_tool_call_input.delta," +
		"response.custom_tool_call_input.done,response.output_item.done,response.completed"
	if got != want {
		t.Fatalf("events\n got %s\nwant %s", got, want)
	}
	events := dataLines(rec.Body.String())
	// The item's input is the decoded string, newline included.
	done := events[len(events)-2]
	if !strings.Contains(done, `"type":"custom_tool_call"`) || !strings.Contains(done, `"input":"line1\nline2"`) || !strings.Contains(done, `"status":"completed"`) {
		t.Fatalf("output_item.done: %s", done)
	}
	completed := events[len(events)-1]
	if !strings.Contains(completed, `"type":"custom_tool_call"`) || !strings.Contains(completed, `"input":"line1\nline2"`) {
		t.Fatalf("completed: %s", completed)
	}
}

func itoa(i int) string { return string(jsonx.Marshal(float64(i))) }

func TestResponsesNonStreamTruncated(t *testing.T) {
	f := &fakeFetch{bare: []reply{{status: 200, header: http.Header{"Content-Type": {"text/event-stream"}},
		body: body("data: {\"choices\":[{\"delta\":{\"content\":\"half\"}}]}\n\n")}}}
	s, _ := newSvc(&fakeBridge{answer: responsesAnswer(false)}, f)
	rec, err := serve(t, s, "/proxy/p/responses", `{}`)
	if err != nil || rec.Code != 200 {
		t.Fatalf("err=%v code=%d", err, rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"status":"failed"`) || !strings.Contains(rec.Body.String(), chatTruncatedMessage) {
		t.Fatalf("body %s", rec.Body.String())
	}
}

// ---- SDK retries -----------------------------------------------------------

func TestCreateRetriesWithCountHeader(t *testing.T) {
	f := &fakeFetch{bare: []reply{
		{status: 429, header: http.Header{"Retry-After-Ms": {"250"}}, body: body(`{"error":{"message":"slow down"}}`)},
		{status: 503, body: body(``)},
		sseReply(`{"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`),
	}}
	b := &fakeBridge{answer: anthropicAnswer(true, "")}
	s, slept := newSvc(b, f)
	rec, err := serve(t, s, "/anthropic-proxy/p/v1/messages", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.sent) != 3 {
		t.Fatalf("sent %d", len(f.sent))
	}
	for i, req := range f.sent {
		if req.Headers[0][1] != itoa(i) {
			t.Fatalf("attempt %d retry count %q", i, req.Headers[0][1])
		}
	}
	if len(*slept) != 2 || (*slept)[0] != 250*time.Millisecond || (*slept)[1] != time.Second {
		t.Fatalf("slept %v", *slept)
	}
	if got := strings.Join(eventTypes(t, rec.Body.String()), ","); got != "message_start,content_block_start,content_block_delta,content_block_stop,message_delta,message_stop" {
		t.Fatalf("events %s", got)
	}
	if len(b.apiType) != 1 || b.apiType[0] != "http://up/v1|m1|chat" {
		t.Fatalf("api type %v", b.apiType)
	}
}

func TestCreateErrorMessages(t *testing.T) {
	f := &fakeFetch{bare: []reply{jsonReply(400, `{"error":{"message":"bad things"}}`)}}
	s, _ := newSvc(&fakeBridge{answer: anthropicAnswer(false, "")}, f)
	rec, _ := serve(t, s, "/anthropic-proxy/p/v1/messages", `{}`)
	if rec.Code != 500 || rec.Body.String() != `{"type":"error","error":{"type":"api_error","message":"400 bad things"}}` {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestRetryDelay(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := &conv{svc: &Service{Now: func() time.Time { return now }, Rand: func() float64 { return 1 }}}
	for _, tc := range []struct {
		h    http.Header
		rem  int
		want time.Duration
	}{
		{http.Header{"Retry-After-Ms": {"1500"}}, 2, 1500 * time.Millisecond},
		{http.Header{"Retry-After": {"2"}}, 2, 2 * time.Second},
		{http.Header{"Retry-After": {now.Add(3 * time.Second).Format(http.TimeFormat)}}, 2, 3 * time.Second},
		{http.Header{"Retry-After": {"120"}}, 2, 375 * time.Millisecond}, // over a minute: the backoff
		{nil, 1, 750 * time.Millisecond},
	} {
		if got := c.retryDelay(tc.h, tc.rem, 2); got != tc.want {
			t.Errorf("%v rem %d: got %v want %v", tc.h, tc.rem, got, tc.want)
		}
	}
}

func TestAPIMessage(t *testing.T) {
	for _, tc := range []struct {
		status int
		err    any
		msg    any
		want   string
	}{
		{400, obj("message", "nope"), undefined, "400 nope"},
		{500, obj("code", "x"), undefined, `500 {"code":"x"}`},
		{502, undefined, undefined, "502 status code (no body)"},
		{0, undefined, "boom", "boom"},
		{0, undefined, undefined, "(no status code or body)"},
	} {
		if got := apiMessage(tc.status, tc.err, tc.msg); got != tc.want {
			t.Errorf("got %q want %q", got, tc.want)
		}
	}
}

// ---- Anthropic route -------------------------------------------------------

func TestAnthropicFallsBackToResponses(t *testing.T) {
	respStream := "data: {\"type\":\"response.output_item.added\",\"item\":{\"type\":\"function_call\",\"call_id\":\"c1\",\"name\":\"f\"}}\n" +
		"data: {\"type\":\"response.function_call_arguments.delta\",\"delta\":\"{}\"}\n" +
		"data: {\"type\":\"response.output_item.done\"}\n" +
		"data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":5,\"output_tokens\":6}}}\n"
	f := &fakeFetch{
		bare: []reply{jsonReply(400, `{"error":{"message":"This model is not a chat model"}}`)},
		net:  []reply{{status: 200, body: body(respStream)}},
	}
	b := &fakeBridge{answer: anthropicAnswer(true, "")}
	s, _ := newSvc(b, f)
	rec, err := serve(t, s, "/anthropic-proxy/p/v1/messages", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(eventTypes(t, rec.Body.String()), ",")
	want := "message_start,message_start,content_block_start,content_block_delta,content_block_stop,message_delta,message_stop"
	if got != want {
		t.Fatalf("events\n got %s\nwant %s", got, want)
	}
	if !strings.Contains(rec.Body.String(), "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"type\":\"message_delta\",\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"usage\":{\"input_tokens\":5,\"output_tokens\":6}}\n\n") {
		t.Fatalf("body %s", rec.Body.String())
	}
	if len(b.apiType) != 1 || !strings.HasSuffix(b.apiType[0], "|responses") {
		t.Fatalf("api type %v", b.apiType)
	}
}

func TestAnthropicCachedResponsesNonStream(t *testing.T) {
	f := &fakeFetch{net: []reply{jsonReply(200, `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"hi"}]},{"type":"function_call","call_id":"c","name":"f","arguments":"{\"a\":1}"}],"usage":{"input_tokens":2}}`)}}
	b := &fakeBridge{answer: anthropicAnswer(false, "responses")}
	s, _ := newSvc(b, f)
	rec, err := serve(t, s, "/anthropic-proxy/p/v1/messages", `{}`)
	if err != nil || rec.Code != 200 {
		t.Fatalf("err=%v %d", err, rec.Code)
	}
	out := rec.Body.String()
	want := `"content":[{"type":"text","text":"hi"},{"type":"tool_use","id":"c","name":"f","input":{"a":1}}],"model":"m1","stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":2,"output_tokens":0}}`
	if !strings.HasSuffix(out, want) || len(b.apiType) != 0 {
		t.Fatalf("body %s apiType %v", out, b.apiType)
	}
}

func TestAnthropicChatNonStreamToolInputParseError(t *testing.T) {
	f := &fakeFetch{bare: []reply{jsonReply(200, `{"choices":[{"message":{"tool_calls":[{"id":"t","function":{"name":"f","arguments":"{bad"}}]},"finish_reason":"tool_calls"}]}`)}}
	s, _ := newSvc(&fakeBridge{answer: anthropicAnswer(false, "")}, f)
	rec, _ := serve(t, s, "/anthropic-proxy/p/v1/messages", `{}`)
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), "Unexpected token in JSON: {bad") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestAnthropicMalformedChunkIsTypeError(t *testing.T) {
	f := &fakeFetch{bare: []reply{sseReply(`{"choices":[{"delta":{"tool_calls":{"length":1}}}]}`)}}
	s, _ := newSvc(&fakeBridge{answer: anthropicAnswer(true, "")}, f)
	rec, _ := serve(t, s, "/anthropic-proxy/p/v1/messages", `{}`)
	if !strings.Contains(rec.Body.String(), `"message":"delta.tool_calls is not iterable"`) {
		t.Fatalf("%s", rec.Body.String())
	}
}

func TestAnthropicResponsesHTTPError(t *testing.T) {
	f := &fakeFetch{net: []reply{{status: 404, body: body("nope")}}}
	s, _ := newSvc(&fakeBridge{answer: anthropicAnswer(true, "responses")}, f)
	rec, _ := serve(t, s, "/anthropic-proxy/p/v1/messages", `{}`)
	want := "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"api_error\",\"message\":\"Responses API error: 404 nope\"}}\n\n"
	if rec.Body.String() != want {
		t.Fatalf("%q", rec.Body.String())
	}
}

// blockingBody never yields data until closed.
type blockingBody struct{ done chan struct{} }

func (b *blockingBody) Read([]byte) (int, error) { <-b.done; return 0, io.ErrClosedPipe }
func (b *blockingBody) Close() error {
	select {
	case <-b.done:
	default:
		close(b.done)
	}
	return nil
}

func TestStreamStalls(t *testing.T) {
	old := chunkTimeout
	chunkTimeout = 50 * time.Millisecond
	defer func() { chunkTimeout = old }()
	bb := &blockingBody{done: make(chan struct{})}
	f := &fakeFetch{bare: []reply{{status: 200, header: http.Header{"Content-Type": {"text/event-stream"}}, body: bb}}}
	s, _ := newSvc(&fakeBridge{answer: anthropicAnswer(true, "")}, f)
	rec, _ := serve(t, s, "/anthropic-proxy/p/v1/messages", `{}`)
	if !strings.Contains(rec.Body.String(), "Stream stalled: no data received for 0s.") {
		t.Fatalf("%s", rec.Body.String())
	}
	select {
	case <-bb.done:
	default:
		t.Fatal("the stalled body was not closed")
	}
}

// ---- SSE decoding ----------------------------------------------------------

func TestSSEParserChunking(t *testing.T) {
	in := "event: a\r\ndata: 1\r\ndata: 2\r\n\r\n: comment\n\ndata: ü\n\ndata: tail"
	for size := 1; size <= len(in); size++ {
		p := newSSEParser()
		var evs []sseEvent
		for i := 0; i < len(in); i += size {
			evs = append(evs, p.push([]byte(in[i:min(i+size, len(in))]))...)
		}
		evs = append(evs, p.end()...)
		var got []string
		for _, e := range evs {
			got = append(got, e.event+"="+e.data)
		}
		if strings.Join(got, "|") != "a=1\n2|=ü" { // the SDK drops an event with no blank line after it
			t.Fatalf("chunk %d: %q", size, got)
		}
	}
}

func TestTextStreamSplitsRunes(t *testing.T) {
	in := []byte("\xef\xbb\xbfhé€😀")
	var ts textStream
	var out bytes.Buffer
	for _, b := range in {
		out.WriteString(ts.decode([]byte{b}, true))
	}
	out.WriteString(ts.decode(nil, false))
	if out.String() != "hé€😀" {
		t.Fatalf("%q", out.String())
	}
}

// An upstream that stalls before any output is asked again: the client has
// only response.created/in_progress, and a fresh request is what Regenerate
// would do (codex + magpie stuck "thinking").
func TestResponsesStallBeforeOutputRetries(t *testing.T) {
	old := chunkTimeout
	chunkTimeout = 50 * time.Millisecond
	defer func() { chunkTimeout = old }()
	bb := &blockingBody{done: make(chan struct{})}
	f := &fakeFetch{bare: []reply{
		{status: 200, header: http.Header{"Content-Type": {"text/event-stream"}}, body: bb},
		sseReply(`{"choices":[{"delta":{"content":"hi"}}]}`, `{"choices":[{"delta":{},"finish_reason":"stop"}]}`),
	}}
	s, _ := newSvc(&fakeBridge{answer: responsesAnswer(true)}, f)
	rec, _ := serve(t, s, "/proxy/p/v1/responses", `{}`)
	out := rec.Body.String()
	if strings.Contains(out, "response.failed") || !strings.Contains(out, "response.completed") || !strings.Contains(out, `"delta":"hi"`) {
		t.Fatalf("%s", out)
	}
}

// After output went out, a stall is the client's to handle.
func TestResponsesStallAfterOutputFails(t *testing.T) {
	old := chunkTimeout
	chunkTimeout = 50 * time.Millisecond
	defer func() { chunkTimeout = old }()
	pr, pw := io.Pipe()
	go func() { pw.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")) }()
	f := &fakeFetch{bare: []reply{{status: 200, header: http.Header{"Content-Type": {"text/event-stream"}}, body: pr}}}
	s, _ := newSvc(&fakeBridge{answer: responsesAnswer(true)}, f)
	rec, _ := serve(t, s, "/proxy/p/v1/responses", `{}`)
	if out := rec.Body.String(); !strings.Contains(out, "response.failed") || !strings.Contains(out, "Stream stalled") {
		t.Fatalf("%s", out)
	}
}
