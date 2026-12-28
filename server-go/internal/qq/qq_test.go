package qq

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func TestTokenManagerCoalescingAndInvalidate(t *testing.T) {
	var calls, uaSeen atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/app/getAppAccessToken" {
			http.NotFound(w, r)
			return
		}
		uaSeen.Store(int32(len(r.Header.Get("User-Agent"))))
		n := calls.Add(1)
		time.Sleep(20 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "tok-" + string(rune('0'+n)),
			"expires_in":   "7200",
		})
	}))
	defer srv.Close()

	tm := NewTokenManager("app1", "sec1", srv.Client(), srv.URL, nil)
	tm.UserAgent = "alma-qq/test (Go/test)"
	var wg sync.WaitGroup
	tokens := make([]string, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			tok, err := tm.Token(context.Background())
			if err != nil {
				t.Errorf("Token() error = %v", err)
				return
			}
			tokens[idx] = tok
		}(i)
	}
	wg.Wait()

	if calls.Load() != 1 {
		t.Fatalf("expected 1 coalesced token fetch, got %d", calls.Load())
	}
	if uaSeen.Load() == 0 {
		t.Fatal("expected User-Agent header on token request")
	}
	for i, tok := range tokens {
		if tok != "tok-1" {
			t.Fatalf("tokens[%d] = %q, want tok-1", i, tok)
		}
	}

	tm.Invalidate()
	tok2, err := tm.Token(context.Background())
	if err != nil || tok2 != "tok-2" {
		t.Fatalf("after Invalidate: got (%q, %v), want (tok-2, nil)", tok2, err)
	}
}

func TestClientSendAndSmallUploadCache(t *testing.T) {
	var tokenCalls, msgCalls, fileCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app/getAppAccessToken":
			n := tokenCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "t" + string(rune('0'+n)), "expires_in": 7200})
		case "/v2/users/u1/messages":
			n := msgCalls.Add(1)
			if n == 1 {
				// First call returns 401 to verify automatic token invalidation + retry.
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"code":11244,"message":"token expired"}`))
				return
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["msg_id"] != "m1" || body["event_id"] != nil {
				t.Errorf("expected msg_id=m1 and no event_id, got %+v", body)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "out-1", "timestamp": "2026-12-26T00:00:00Z"})
		case "/v2/users/u1/files":
			fileCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"file_uuid": "uuid-1", "file_info": "fi-1", "ttl": 3600})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tm := NewTokenManager("a", "s", srv.Client(), srv.URL, nil)
	cli := NewClient(tm, srv.Client(), srv.URL, NewMemoryUploadCache(16), nil, nil)

	resp, err := cli.SendMessage(context.Background(), SendOptions{
		Target:  ReplyTarget{Scope: ScopeC2C, TargetID: "u1", MsgID: "m1", EventID: "ev1"},
		Content: "hello",
	})
	if err != nil || resp.ID != "out-1" {
		t.Fatalf("SendMessage got (%+v, %v)", resp, err)
	}
	if tokenCalls.Load() != 2 || msgCalls.Load() != 2 {
		t.Fatalf("expected 401 retry: tokenCalls=%d msgCalls=%d", tokenCalls.Load(), msgCalls.Load())
	}

	tmp := filepath.Join(t.TempDir(), "pic.png")
	if err := os.WriteFile(tmp, []byte("png-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := ReplyTarget{Scope: ScopeC2C, TargetID: "u1"}
	u1, err := cli.UploadMedia(context.Background(), target, MediaImage, tmp)
	if err != nil || u1.FileInfo != "fi-1" {
		t.Fatalf("first upload got (%+v, %v)", u1, err)
	}
	u2, err := cli.UploadMedia(context.Background(), target, MediaImage, tmp)
	if err != nil || u2.FileInfo != "fi-1" {
		t.Fatalf("cached upload got (%+v, %v)", u2, err)
	}
	if fileCalls.Load() != 1 {
		t.Fatalf("expected UploadCache hit (1 HTTP call), got %d", fileCalls.Load())
	}
}

func TestClientChunkedUpload(t *testing.T) {
	var putParts, finParts atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/app/getAppAccessToken":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok", "expires_in": 7200})
		case r.URL.Path == "/v2/users/u1/upload_prepare":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"upload_id":   "up-1",
				"block_size":  3 * 1024 * 1024,
				"concurrency": 2,
				"parts": []map[string]any{
					{"index": 1, "presigned_url": srv.URL + "/cos/part1"},
					{"index": 2, "presigned_url": srv.URL + "/cos/part2"},
				},
			})
		case strings.HasPrefix(r.URL.Path, "/cos/part"):
			_, _ = io.Copy(io.Discard, r.Body)
			putParts.Add(1)
			w.Header().Set("ETag", `"etag-ok"`)
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/v2/users/u1/upload_part_finish":
			finParts.Add(1)
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/v2/users/u1/files":
			_ = json.NewEncoder(w).Encode(map[string]any{"file_uuid": "big-1", "file_info": "fi-big", "ttl": 3600})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Create a 6 MB file (>= 5 MB LargeFileThreshold).
	bigPath := filepath.Join(t.TempDir(), "big.bin")
	if err := os.WriteFile(bigPath, make([]byte, 6*1024*1024), 0o644); err != nil {
		t.Fatal(err)
	}

	tm := NewTokenManager("a", "s", srv.Client(), srv.URL, nil)
	cli := NewClient(tm, srv.Client(), srv.URL, NewMemoryUploadCache(8), nil, nil)
	res, err := cli.UploadMedia(context.Background(), ReplyTarget{Scope: ScopeC2C, TargetID: "u1"}, MediaFile, bigPath)
	if err != nil || res.FileInfo != "fi-big" {
		t.Fatalf("chunked upload got (%+v, %v)", res, err)
	}
	if putParts.Load() != 2 || finParts.Load() != 2 {
		t.Fatalf("expected 2 COS PUTs and 2 part_finish calls, got %d / %d", putParts.Load(), finParts.Load())
	}
}

type mockStreamAPI struct {
	Client
	mu     sync.Mutex
	frames []StreamFrameRequest
}

func (m *mockStreamAPI) SendStreamFrame(_ context.Context, _ string, frame StreamFrameRequest) (*MessageResponse, error) {
	m.mu.Lock()
	m.frames = append(m.frames, frame)
	m.mu.Unlock()
	return &MessageResponse{ID: "stream-msg-1"}, nil
}

func TestStreamSessionThrottleAndComplete(t *testing.T) {
	api := &mockStreamAPI{}
	ss := NewStreamSession(api, "u1", "m1", 300*time.Millisecond, nil)
	ss.Update("Hello")
	ss.Update("Hello, ")
	ss.Update("Hello, world!")
	time.Sleep(40 * time.Millisecond)

	if err := ss.Complete(context.Background()); err != nil {
		t.Fatalf("Complete() error = %v", err)
	}

	api.mu.Lock()
	defer api.mu.Unlock()
	if len(api.frames) < 2 {
		t.Fatalf("expected at least 2 frames (initial + DONE), got %d", len(api.frames))
	}
	last := api.frames[len(api.frames)-1]
	if last.InputState != streamInputStateDone || last.ContentRaw != "Hello, world!" {
		t.Fatalf("unexpected DONE frame: %+v", last)
	}
	seq := api.frames[0].MsgSeq
	for i, f := range api.frames {
		if f.InputMode != "replace" || f.ContentType != "markdown" {
			t.Fatalf("frame %d mode=%q content_type=%q", i, f.InputMode, f.ContentType)
		}
		if f.MsgSeq != seq {
			t.Fatalf("frame %d msg_seq=%d, want constant %d", i, f.MsgSeq, seq)
		}
		if f.Index != i {
			t.Fatalf("frame %d index=%d, want %d", i, f.Index, i)
		}
	}
}

func TestGatewayHandshakeMessageAndFatalClose(t *testing.T) {
	var srv *httptest.Server
	var wsCalls atomic.Int32
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app/getAppAccessToken":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok", "expires_in": 7200})
		case "/gateway":
			wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
			_ = json.NewEncoder(w).Encode(map[string]any{"url": wsURL})
		case "/ws":
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer c.CloseNow()
			if wsCalls.Add(1) == 1 {
				_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"op":10,"d":{"heartbeat_interval":60000}}`))
				_, _, _ = c.Read(r.Context()) // IDENTIFY
				_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"op":0,"s":1,"t":"READY","d":{"session_id":"sess-1"}}`))
				_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"op":0,"s":2,"t":"C2C_MESSAGE_CREATE","d":{"id":"msg-1","content":"hi alma","author":{"user_openid":"u-123"}}}`))
				time.Sleep(50 * time.Millisecond)
				_ = c.Close(CloseInsufficientIntents, "sandbox only")
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tm := NewTokenManager("a", "s", srv.Client(), srv.URL, nil)
	cli := NewClient(tm, srv.Client(), srv.URL, nil, nil, nil)
	gw := &GatewayTransport{
		API:     cli,
		Tokens:  tm,
		HTTP:    srv.Client(),
		Session: &FileSessionStore{Path: filepath.Join(t.TempDir(), "session.json")},
		Backoff: []time.Duration{10 * time.Millisecond},
	}

	gotMsg := make(chan *InboundMessage, 1)
	err := gw.Run(context.Background(), EventHandler{
		OnMessage: func(m *InboundMessage) { gotMsg <- m },
	})

	var fatal *GatewayFatalError
	if !errors.As(err, &fatal) || fatal.CloseCode != CloseInsufficientIntents {
		t.Fatalf("expected GatewayFatalError 4914, got %v", err)
	}
	select {
	case m := <-gotMsg:
		if m.Scope != ScopeC2C || m.SenderID != "u-123" || m.Content != "hi alma" {
			t.Fatalf("unexpected inbound message: %+v", m)
		}
	default:
		t.Fatal("expected C2C_MESSAGE_CREATE to be dispatched")
	}
}

func TestReplyAccumulatorAndChunks(t *testing.T) {
	var acc replyAccumulator
	// First frame carries opening text.
	row, _ := jsonx.Parse([]byte(`{"id":"a1","message":{"role":"assistant","parts":[{"type":"text","text":"Short "}]}}`))
	rowObj, _ := jsonx.AsObject(row)
	acc.addFrame(rowObj)
	// Subagent row must be ignored.
	subRow, _ := jsonx.Parse([]byte(`{"id":"a2","parentToolCallId":"tc1","message":{"role":"assistant","parts":[{"type":"text","text":"hidden"}]}}`))
	subObj, _ := jsonx.AsObject(subRow)
	acc.addFrame(subObj)
	// Subsequent delta appends remaining text.
	d, _ := jsonx.Parse([]byte(`{"type":"text_append","partType":"text","text":"answer"}`))
	dObj, _ := jsonx.AsObject(d)
	acc.addDelta("a1", dObj)
	// Re-announced full frame must not duplicate.
	row2, _ := jsonx.Parse([]byte(`{"id":"a1","message":{"role":"assistant","parts":[{"type":"text","text":"Short answer"}]}}`))
	row2Obj, _ := jsonx.AsObject(row2)
	acc.addFrame(row2Obj)

	if acc.text != "Short answer" {
		t.Fatalf("accumulated = %q, want %q", acc.text, "Short answer")
	}

	dt := NewDeliveredTracker(2)
	if !dt.Mark("t1", "m1") || dt.Mark("t1", "m1") {
		t.Fatal("DeliveredTracker failed deduplication")
	}

	chunks := splitChunks(strings.Repeat("a", 1200)+"\n"+strings.Repeat("b", 1200), 1500)
	if len(chunks) != 2 {
		t.Fatalf("expected 2 chunks, got %d", len(chunks))
	}
}

func TestServiceRoutesAndSettings(t *testing.T) {
	raw, _ := jsonx.Parse([]byte(`{"qq":{"enabled":true,"appId":" 1001 ","appSecret":" sec ","streamThrottleMs":100}}`))
	stObj, _ := jsonx.AsObject(raw)
	set := ReadSettings(stObj)
	if !set.Enabled || set.AppID != "1001" || !set.StreamingEnabled || set.StreamThrottleMS != 300 {
		t.Fatalf("unexpected ReadSettings: %+v", set)
	}

	svc := New(Config{DataDir: t.TempDir()})
	reg := router.New("")
	svc.Register(reg)

	o := routetest.Obj(t, reg, http.MethodGet, "/api/qq/status", "", http.StatusOK)
	if o.Val("running") != false {
		t.Fatalf("GET /api/qq/status => %v", o)
	}
	errObj := routetest.Obj(t, reg, http.MethodPost, "/api/qq/chats/c2c:u1/send", `{"text":"hi"}`, http.StatusBadRequest)
	if str(errObj.Val("error")) != "QQ bot not active" {
		t.Fatalf("expected inactive error, got %v", errObj)
	}
}
