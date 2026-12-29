package geminiweb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/ai/provider"
)

type fakeStep struct {
	reasoning   string
	text        string
	stopVisible bool
	toolBusy    bool
	approved    int
	errorBanner string
}

type fakeDriver struct {
	name      string
	available bool

	mu           sync.Mutex
	tabsAsked    []string
	closedTabs   []string
	evalScripts  []string
	sendCalls    int
	pollCalls    int
	stopCalled   bool
	mentionOK    bool
	convURLAfter string
	steps        []fakeStep
	onEval       func(script string) (string, error)
}

func (f *fakeDriver) Name() string { return f.name }
func (f *fakeDriver) Available(ctx context.Context) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.available
}
func (f *fakeDriver) EnsureTab(ctx context.Context, sessionKey, targetURL, tabHint string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.available {
		return "", ErrExtensionNotInstalled
	}
	f.tabsAsked = append(f.tabsAsked, targetURL)
	return "tab-" + f.name + "-1", nil
}
func (f *fakeDriver) CloseTab(ctx context.Context, sessionKey, tabID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closedTabs = append(f.closedTabs, tabID)
	return nil
}
func (f *fakeDriver) Eval(ctx context.Context, sessionKey, tabID, script string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.evalScripts = append(f.evalScripts, script)
	if f.onEval != nil {
		return f.onEval(script)
	}
	if strings.Contains(script, "const CFG = ") {
		f.sendCalls++
		cfg := struct {
			Prompt  string `json:"prompt"`
			Mention string `json:"mention"`
			Model   string `json:"model"`
			Mode    string `json:"mode"`
		}{}
		// extract CFG JSON from script
		idx := strings.Index(script, "const CFG = ")
		if idx >= 0 {
			end := strings.Index(script[idx:], ";\n")
			if end > 0 {
				_ = json.Unmarshal([]byte(script[idx+len("const CFG = "):idx+end]), &cfg)
			}
		}
		if cfg.Mention != "" && f.mentionOK == false {
			return `{"ok":false,"error":"mention_not_confirmed: @` + cfg.Mention + `"}`, nil
		}
		return `{"ok":true,"baselineCount":0,"conversationUrl":"` + f.convURLAfter + `","mentionConfirmed":true}`, nil
	}
	if strings.Contains(script, "const BASE = ") {
		idx := f.pollCalls
		f.pollCalls++
		if idx >= len(f.steps) {
			idx = len(f.steps) - 1
		}
		if idx < 0 {
			return `{"stopVisible":false,"sendReady":true,"text":"","reasoning":""}`, nil
		}
		st := f.steps[idx]
		m := map[string]any{
			"reasoning": st.reasoning, "text": st.text, "stopVisible": st.stopVisible,
			"sendReady": !st.stopVisible, "toolBusy": st.toolBusy, "approved": st.approved,
		}
		if f.convURLAfter != "" {
			m["conversationUrl"] = f.convURLAfter
		}
		if st.errorBanner != "" {
			m["errorBanner"] = st.errorBanner
		}
		b, _ := json.Marshal(m)
		return string(b), nil
	}
	if strings.Contains(script, "stopped") {
		f.stopCalled = true
		return `{"stopped":true}`, nil
	}
	return `{}`, nil
}

func collectStreamCall(t *testing.T, call func() (*provider.StreamResult, error)) ([]provider.StreamPart, string, string, error) {
	sr, err := call()
	return collectStream(t, sr, err)
}
func collectStream(t *testing.T, sr *provider.StreamResult, err error) ([]provider.StreamPart, string, string, error) {
	t.Helper()
	if err != nil {
		return nil, "", "", err
	}
	var parts []provider.StreamPart
	var text, reasoning string
	var streamErr error
	for p := range sr.Stream {
		parts = append(parts, p)
		switch p.Type {
		case provider.StreamTextDelta:
			text += p.Delta
		case provider.StreamReasoningDelta:
			reasoning += p.Delta
		case provider.StreamError:
			if e, ok := p.Error.(error); ok {
				streamErr = e
			}
		}
	}
	return parts, text, reasoning, streamErr
}

func TestAutoDriverPriorityAndFallback(t *testing.T) {
	cr := &fakeDriver{name: "chrome-relay", available: true}
	mg := &fakeDriver{name: "magpie-browser", available: true}
	auto := NewAutoDriver(cr, mg)
	ctx := context.Background()

	id, err := auto.EnsureTab(ctx, "gemini-web:t1", "https://gemini.google.com/app", "")
	if err != nil || id != "tab-chrome-relay-1" {
		t.Fatalf("expected chrome-relay primary, got id=%q err=%v", id, err)
	}

	cr.available = false
	id, err = auto.EnsureTab(ctx, "gemini-web:t1", "https://gemini.google.com/app", "")
	if err != nil || id != "tab-magpie-browser-1" {
		t.Fatalf("expected magpie fallback when chrome-relay offline, got id=%q err=%v", id, err)
	}

	// Explicit transport magpie-browser even when chrome-relay is back.
	cr.available = true
	id, err = transportDriver{auto: auto, transport: TransportMagpieBrowser}.EnsureTab(ctx, "gemini-web:t1", "https://gemini.google.com/app", "")
	if err != nil || id != "tab-magpie-browser-1" {
		t.Fatalf("explicit magpie transport failed: id=%q err=%v", id, err)
	}

	// Both offline -> EXTENSION_NOT_INSTALLED.
	cr.available = false
	mg.available = false
	_, err = auto.EnsureTab(ctx, "gemini-web:t1", "https://gemini.google.com/app", "")
	if !errors.Is(err, ErrExtensionNotInstalled) || !strings.HasPrefix(err.Error(), "EXTENSION_NOT_INSTALLED:") {
		t.Fatalf("expected EXTENSION_NOT_INSTALLED, got %v", err)
	}
}

func TestProviderNoBridgeReturnsExtensionNotInstalled(t *testing.T) {
	eng := &Engine{DataDir: t.TempDir(), Driver: &fakeDriver{name: "chrome-relay", available: false}}
	p := &Provider{ID: ProviderID, Model: "gemini-web-carbon", Service: eng, ThreadID: "t-none"}
	_, err := p.DoStream(context.Background(), provider.CallOptions{
		Prompt: provider.Prompt{{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "hi"}}}},
	})
	if err == nil || !strings.HasPrefix(err.Error(), "EXTENSION_NOT_INSTALLED:") {
		t.Fatalf("expected EXTENSION_NOT_INSTALLED prefix error, got %v", err)
	}
}

func TestProviderSessionReuseMentionAndAutoApprove(t *testing.T) {
	dir := t.TempDir()
	drv := &fakeDriver{
		name: "chrome-relay", available: true, mentionOK: true,
		convURLAfter: "https://gemini.google.com/app/abc123",
		steps: []fakeStep{
			{reasoning: "Thinking...", text: "Hello", stopVisible: true},
			{reasoning: "Thinking...", text: "Hello", stopVisible: false},
			{reasoning: "Thinking...", text: "Hello", stopVisible: false},
			{reasoning: "Thinking...", text: "Hello", stopVisible: false},
		},
	}
	eng := &Engine{DataDir: dir, Driver: drv, PollEvery: 2 * time.Millisecond}
	cfg, err := eng.storeHandle().updateConfig(map[string]json.RawMessage{
		"autoMention":    json.RawMessage(`"Alma"`),
		"autoApproveMcp": json.RawMessage(`true`),
	})
	if err != nil || cfg.AutoMention != "Alma" || !cfg.AutoApproveMcp {
		t.Fatalf("config save failed: %+v %v", cfg, err)
	}

	// Turn 1 on thread thread-A.
	p1 := &Provider{ID: ProviderID, Model: "gemini-web-task-carbon", Service: eng, ThreadID: "thread-A"}
	sr, err := p1.DoStream(context.Background(), provider.CallOptions{
		Reasoning: "high",
		Prompt: provider.Prompt{
			{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "First question"}}},
			{Role: provider.RoleAssistant, Content: []provider.Part{{Type: provider.PartText, Text: "Old reply"}}},
			{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "Latest question"}}},
		},
	})
	parts, text, reasoning, serr := collectStream(t, sr, err)
	if serr != nil {
		t.Fatalf("turn1 stream error: %v", serr)
	}
	if text != "Hello" || reasoning != "Thinking..." {
		t.Fatalf("turn1 got text=%q reasoning=%q", text, reasoning)
	}
	// Verify stream part framing: reasoning-start -> reasoning-delta -> reasoning-end, text-start -> text-delta -> text-end -> finish.
	wantTypes := []string{"stream-start", "reasoning-start", "reasoning-delta", "text-start", "text-delta", "reasoning-end", "text-end", "finish"}
	// text-open and reasoning-end order may vary; check relative framing invariants:
	_ = wantTypes
	checkFraming(t, parts)
	if len(parts) == 0 || parts[len(parts)-1].Type != "finish" {
		t.Fatalf("last part not finish: %+v", parts)
	}

	sess, ok := eng.storeHandle().session("thread-A")
	if !ok || sess.ConversationURL != "https://gemini.google.com/app/abc123" {
		t.Fatalf("session not persisted: %+v ok=%v", sess, ok)
	}
	if _, err := os.Stat(filepath.Join(dir, "gemini-web-sessions.json")); err != nil {
		t.Fatalf("sessions file missing: %v", err)
	}

	// Turn 2 on same thread must request the saved conversationUrl and only send the latest user text.
	drv.mu.Lock()
	drv.tabsAsked = nil
	drv.steps = []fakeStep{
		{stopVisible: true, text: "Second answer"},
		{stopVisible: false, text: "Second answer"},
		{stopVisible: false, text: "Second answer"},
		{stopVisible: false, text: "Second answer"},
	}
	drv.pollCalls = 0
	drv.mu.Unlock()

	p2 := &Provider{ID: ProviderID, Model: "gemini-web-task-carbon", Service: eng, ThreadID: "thread-A"}
	sr2, err := p2.DoStream(context.Background(), provider.CallOptions{
		Prompt: provider.Prompt{
			{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "Old user question"}}},
			{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "Follow-up question"}}},
		},
	})
	_, text2, _, serr := collectStream(t, sr2, err)
	if serr != nil || text2 != "Second answer" {
		t.Fatalf("turn2 text=%q err=%v", text2, serr)
	}
	drv.mu.Lock()
	asked := append([]string(nil), drv.tabsAsked...)
	sendScript := ""
	for _, s := range drv.evalScripts {
		if strings.Contains(s, "const CFG = ") {
			sendScript = s
		}
	}
	drv.mu.Unlock()
	if len(asked) == 0 || asked[len(asked)-1] != "https://gemini.google.com/app/abc123" {
		t.Fatalf("turn2 did not reuse conversation URL: %v", asked)
	}
	if strings.Contains(sendScript, "Old user question") || !strings.Contains(sendScript, "Follow-up question") {
		t.Fatalf("turn2 prompt did not use latest user message only: %s", tail(sendScript, 400))
	}
	if !strings.Contains(sendScript, `"mention":"Alma"`) {
		t.Fatalf("autoMention Alma not passed into send script")
	}

	// A different thread gets a fresh /app URL.
	p3 := &Provider{ID: ProviderID, Model: "gemini-web-neon", Service: eng, ThreadID: "thread-B"}
	drv.mu.Lock()
	drv.tabsAsked = nil
	drv.steps = []fakeStep{{text: "B"}, {text: "B"}, {text: "B"}, {text: "B"}}
	drv.pollCalls = 0
	drv.mu.Unlock()
	sr3, err := p3.DoStream(context.Background(), provider.CallOptions{
		Prompt: provider.Prompt{{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "Hi B"}}}},
	})
	_, _, _, _ = collectStream(t, sr3, err)
	drv.mu.Lock()
	bAsked := append([]string(nil), drv.tabsAsked...)
	drv.mu.Unlock()
	if len(bAsked) == 0 || bAsked[0] != "https://gemini.google.com/app" {
		t.Fatalf("new thread did not open fresh /app: %v", bAsked)
	}
}

func TestProviderMentionFailureAndAutoApproveFlag(t *testing.T) {
	drv := &fakeDriver{name: "chrome-relay", available: true, mentionOK: false}
	eng := &Engine{DataDir: t.TempDir(), Driver: drv, PollEvery: time.Millisecond}
	_, _ = eng.storeHandle().updateConfig(map[string]json.RawMessage{"autoMention": json.RawMessage(`"Alma MCP"`)})
	p := &Provider{ID: ProviderID, Model: "gemini-web-carbon", Service: eng, ThreadID: "t1"}
	_, err := p.DoStream(context.Background(), provider.CallOptions{
		Prompt: provider.Prompt{{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "hi"}}}},
	})
	if err == nil || !strings.Contains(err.Error(), "mention_not_confirmed") {
		t.Fatalf("expected mention_not_confirmed failure, got %v", err)
	}

	// autoApproveMcp=false is passed into poll script.
	drv2 := &fakeDriver{name: "chrome-relay", available: true, steps: []fakeStep{{text: "ok"}, {text: "ok"}, {text: "ok"}, {text: "ok"}}}
	eng2 := &Engine{DataDir: t.TempDir(), Driver: drv2, PollEvery: time.Millisecond}
	_, _ = eng2.storeHandle().updateConfig(map[string]json.RawMessage{"autoApproveMcp": json.RawMessage(`false`)})
	p2 := &Provider{ID: ProviderID, Model: "gemini-web-carbon", Service: eng2, ThreadID: "t2"}
	sr, err := p2.DoStream(context.Background(), provider.CallOptions{
		Prompt: provider.Prompt{{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "hi"}}}},
	})
	_, _, _, serr := collectStream(t, sr, err)
	if serr != nil {
		t.Fatalf("stream err: %v", serr)
	}
	drv2.mu.Lock()
	defer drv2.mu.Unlock()
	foundFalse := false
	for _, s := range drv2.evalScripts {
		if strings.Contains(s, "const BASE = ") {
			if !strings.Contains(s, "const APPROVE = false;") {
				t.Fatalf("expected APPROVE=false in poll script, tail=%s", tail(s, 200))
			}
			foundFalse = true
		}
	}
	if !foundFalse {
		t.Fatal("no poll script executed")
	}
}

func TestProviderContextCancellationClicksStop(t *testing.T) {
	drv := &fakeDriver{
		name: "chrome-relay", available: true,
		steps: []fakeStep{{text: "partial", stopVisible: true}},
	}
	eng := &Engine{DataDir: t.TempDir(), Driver: drv, PollEvery: 5 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(25 * time.Millisecond)
		cancel()
	}()
	p := &Provider{ID: ProviderID, Model: "gemini-web-carbon", Service: eng, ThreadID: "t-abort"}
	sr, err := p.DoStream(ctx, provider.CallOptions{
		Prompt: provider.Prompt{{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "long task"}}}},
	})
	parts, text, _, _ := collectStream(t, sr, err)
	if text == "" {
		t.Fatalf("expected partial text before cancel, parts=%v", parts)
	}
	drv.mu.Lock()
	defer drv.mu.Unlock()
	if !drv.stopCalled {
		t.Fatalf("expected Stop button click after ctx cancel")
	}
}

func TestRoutesStatusConfigAndTest(t *testing.T) {
	drv := &fakeDriver{name: "chrome-relay", available: true, mentionOK: true, steps: []fakeStep{
		{text: "OK"}, {text: "OK"}, {text: "OK"}, {text: "OK"},
	}}
	eng := &Engine{DataDir: t.TempDir(), Driver: drv, PollEvery: time.Millisecond}

	rr := httptest.NewRecorder()
	eng.routeStatus(rr, httptest.NewRequest(http.MethodGet, "/api/gemini-web/status", nil), nil, false)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"autoApproveMcp":true`) {
		t.Fatalf("status failed: %d %s", rr.Code, rr.Body.String())
	}

	// Switch transport to magpie-browser via POST /config.
	rr = httptest.NewRecorder()
	eng.routeConfig(rr, httptest.NewRequest(http.MethodPost, "/api/gemini-web/config", nil),
		[]byte(`{"transport":"magpie-browser","autoMention":"Alma"}`), false)
	var cfgResp map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &cfgResp); err != nil || cfgResp["ok"] != true {
		t.Fatalf("config post failed: %v %s", err, rr.Body.String())
	}
	// Explicit transport=magpie-browser with fake Driver override still uses Driver;
	// verify persisted config values and GET status reflect them.
	cfg := eng.storeHandle().config()
	if cfg.Transport != TransportMagpieBrowser || cfg.AutoMention != "Alma" {
		t.Fatalf("persisted cfg mismatch: %+v", cfg)
	}

	// Test endpoint calls DoStream against the Driver.
	drv.steps = []fakeStep{{text: "OK"}, {text: "OK"}, {text: "OK"}, {text: "OK"}}
	rr = httptest.NewRecorder()
	eng.routeTest(rr, httptest.NewRequest(http.MethodPost, "/api/gemini-web/test", nil),
		[]byte(`{"modelId":"gemini-web-neon","prompt":"ping"}`), false)
	var tResp map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &tResp); err != nil || tResp["success"] != true {
		t.Fatalf("test route failed: %v %s", err, rr.Body.String())
	}
}

func TestMagpieBrowserDriverJSONRPC(t *testing.T) {
	var lastBody []byte
	var lastHeader http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastHeader = r.Header.Clone()
		lastBody, _ = io.ReadAll(r.Body)
		if strings.Contains(string(lastBody), `"action":"tab_new"`) {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"Opened t777 [Magpie]\"}],\"isError\":false}}\n\n")
			return
		}
		io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"{\"ok\":true,\"ping\":1}"}],"isError":false}}`)
	}))
	defer srv.Close()
	d := &MagpieBrowserDriver{URL: srv.URL, HTTPClient: srv.Client()}
	id, err := d.EnsureTab(withSessionKey(context.Background(), "abc-1"), "gemini-web:abc-1", "https://gemini.google.com/app", "")
	if err != nil || id != "t777" {
		t.Fatalf("tab_new id=%q err=%v", id, err)
	}
	if got := lastHeader.Get("X-Magpie-Browser-Session"); got != "alma-gemini-abc-1" {
		t.Fatalf("session header = %q", got)
	}
	if !strings.Contains(string(lastBody), `"front":false`) {
		t.Fatalf("tab_new must open background front:false: %s", lastBody)
	}
	out, err := d.Eval(context.Background(), "gemini-web:abc-1", id, "1+1")
	if err != nil || !strings.Contains(out, `"ping"`) {
		t.Fatalf("eval out=%q err=%v", out, err)
	}
}

type fakeChromeHub struct{ connected bool }

func (f *fakeChromeHub) Connected() bool { return f.connected }
func (f *fakeChromeHub) RunTool(ctx context.Context, name string, input []byte) ([]byte, error) {
	switch name {
	case "ChromeRelayListTabs":
		return []byte(`{"tabs":[]}`), nil
	case "ChromeRelayNavigate":
		return []byte(`{"tabId":42,"url":"https://gemini.google.com/app"}`), nil
	case "ChromeRelayEval":
		return []byte(`{"result":"{\"ok\":true}"}`), nil
	}
	return nil, fmt.Errorf("unexpected %s", name)
}

func TestChromeRelayDriverHub(t *testing.T) {
	d := &ChromeRelayDriver{Hub: &fakeChromeHub{connected: true}}
	if !d.Available(context.Background()) {
		t.Fatal("expected available")
	}
	id, err := d.EnsureTab(context.Background(), "gemini-web:t", "https://gemini.google.com/app", "")
	if err != nil || id != "42" {
		t.Fatalf("EnsureTab id=%q err=%v", id, err)
	}
	res, err := d.Eval(context.Background(), "gemini-web:t", id, "({ok:true})")
	if err != nil || !strings.Contains(res, `"ok"`) {
		t.Fatalf("Eval res=%q err=%v", res, err)
	}
}

func checkFraming(t *testing.T, parts []provider.StreamPart) {
	t.Helper()
	reasonOpen, textOpen := false, false
	for _, p := range parts {
		switch p.Type {
		case provider.StreamReasoningStart:
			if reasonOpen {
				t.Fatalf("nested reasoning-start")
			}
			reasonOpen = true
		case provider.StreamReasoningEnd:
			if !reasonOpen {
				t.Fatalf("reasoning-end without start")
			}
			reasonOpen = false
		case provider.StreamTextStart:
			if textOpen {
				t.Fatalf("nested text-start")
			}
			textOpen = true
		case provider.StreamTextEnd:
			if !textOpen {
				t.Fatalf("text-end without start")
			}
			textOpen = false
		}
	}
	if reasonOpen || textOpen {
		t.Fatalf("unclosed blocks at finish: reasonOpen=%v textOpen=%v", reasonOpen, textOpen)
	}
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

var _ = bytes.NewReader

func TestParseMagpieBrowsersAndRouting(t *testing.T) {
	txt := "2 browsers with Magpie Browser are connected (* is the one calls go to; the use_browser action with browser picks another, by id or name):\n" +
		"  b1 Chrome 159, extension 0.1.11, connected 22:59\n" +
		"* b2 Comet 158, extension 0.1.11, connected 22:59"
	list := ParseMagpieBrowsers(txt)
	if len(list) != 2 {
		t.Fatalf("expected 2 browsers, got %+v", list)
	}
	if list[0].ID != "b1" || list[0].Label != "Chrome 159" || list[0].Default {
		t.Fatalf("bad first entry: %+v", list[0])
	}
	if list[1].ID != "b2" || list[1].Label != "Comet 158" || !list[1].Default {
		t.Fatalf("bad default entry: %+v", list[1])
	}

	if got := appHomeURL("1"); got != "https://gemini.google.com/u/1/app" {
		t.Fatalf("appHomeURL(1) = %q", got)
	}
	if got := normalizeAccountIndex("/u/2"); got != "2" || appHomeURL("/u/2") != "https://gemini.google.com/u/2/app" {
		t.Fatalf("normalizeAccountIndex(/u/2) failed: %q", got)
	}
	if got := normalizeAccountIndex(" abc "); got != "" {
		t.Fatalf("expected invalid account index to normalize to empty, got %q", got)
	}

	// Driver with BrowserID must call use_browser for that session and pin BrowserID in header.
	var mu sync.Mutex
	seenActions := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		seenActions = append(seenActions, r.Header.Get("X-Magpie-Browser-Session")+" :: "+string(b))
		mu.Unlock()
		if strings.Contains(string(b), `"action":"browsers"`) {
			io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"2 browsers with Magpie Browser are connected:\n  b1 Chrome 159\n* b2 Comet 158"}],"isError":false}}`)
			return
		}
		io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"Opened t99"}],"isError":false}}`)
	}))
	defer srv.Close()

	d := &MagpieBrowserDriver{URL: srv.URL, HTTPClient: srv.Client(), BrowserID: "b2"}
	if !d.Available(context.Background()) {
		t.Fatal("expected BrowserID b2 to be available")
	}
	dMissing := &MagpieBrowserDriver{URL: srv.URL, HTTPClient: srv.Client(), BrowserID: "b9"}
	if dMissing.Available(context.Background()) {
		t.Fatal("expected BrowserID b9 (not connected) to be unavailable")
	}
	ctx := withSessionKey(context.Background(), "thread-x")
	if _, err := d.EnsureTab(ctx, "gemini-web:thread-x", "https://gemini.google.com/u/1/app", ""); err != nil {
		t.Fatalf("EnsureTab err: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	joined := strings.Join(seenActions, "\n")
	if !strings.Contains(joined, `"action":"use_browser"`) || !strings.Contains(joined, `"browser":"b2"`) {
		t.Fatalf("expected use_browser call for b2, got:\n%s", joined)
	}
	if !strings.Contains(joined, "alma-gemini-b2-thread-x") {
		t.Fatalf("expected browser-scoped session header, got:\n%s", joined)
	}

	// Switching MagpieBrowserID or AccountIndex must not reuse the old conversation URL.
	drv := &fakeDriver{name: "chrome-relay", available: true, mentionOK: true,
		convURLAfter: "https://gemini.google.com/u/1/app/conv9",
		steps:        []fakeStep{{text: "ok"}, {text: "ok"}, {text: "ok"}, {text: "ok"}}}
	eng := &Engine{DataDir: t.TempDir(), Driver: drv, PollEvery: time.Millisecond}
	_, _ = eng.storeHandle().updateConfig(map[string]json.RawMessage{
		"accountIndex":    json.RawMessage(`"/u/1"`),
		"magpieBrowserId": json.RawMessage(`"b2"`),
	})
	p := &Provider{ID: ProviderID, Model: "gemini-web-carbon", Service: eng, ThreadID: "t-acct"}
	sr, err := p.DoStream(context.Background(), provider.CallOptions{
		Prompt: provider.Prompt{{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "hi"}}}},
	})
	if _, _, _, serr := collectStream(t, sr, err); serr != nil {
		t.Fatalf("stream err: %v", serr)
	}
	drv.mu.Lock()
	firstAsked := append([]string(nil), drv.tabsAsked...)
	drv.tabsAsked = nil
	drv.steps = []fakeStep{{text: "ok2"}, {text: "ok2"}, {text: "ok2"}, {text: "ok2"}}
	drv.mu.Unlock()
	if len(firstAsked) == 0 || firstAsked[0] != "https://gemini.google.com/u/1/app" {
		t.Fatalf("expected /u/1/app initial URL, got %v", firstAsked)
	}
	// Switch profile -> must open fresh home URL, not saved conversation URL.
	_, _ = eng.storeHandle().updateConfig(map[string]json.RawMessage{"magpieBrowserId": json.RawMessage(`"b1"`)})
	p2 := &Provider{ID: ProviderID, Model: "gemini-web-carbon", Service: eng, ThreadID: "t-acct"}
	sr2, err := p2.DoStream(context.Background(), provider.CallOptions{
		Prompt: provider.Prompt{{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "again"}}}},
	})
	_, _, _, _ = collectStream(t, sr2, err)
	drv.mu.Lock()
	secondAsked := append([]string(nil), drv.tabsAsked...)
	drv.mu.Unlock()
	if len(secondAsked) == 0 || secondAsked[0] != "https://gemini.google.com/u/1/app" {
		t.Fatalf("profile switch must reopen appHomeURL, got %v", secondAsked)
	}
}

func TestStreamTailMutationAndEvalContextRetry(t *testing.T) {
	// (a) Poll sequence mutating the last 5 chars must not re-emit from index 0.
	drv := &fakeDriver{
		name: "magpie-browser", available: true, mentionOK: true,
		steps: []fakeStep{
			{text: "1. item *", stopVisible: true},
			{text: "1. item bold and more", stopVisible: false},
			{text: "1. item bold and more", stopVisible: false},
			{text: "1. item bold and more", stopVisible: false},
			{text: "1. item bold and more", stopVisible: false},
		},
	}
	eng := &Engine{DataDir: t.TempDir(), Driver: drv, PollEvery: time.Millisecond}
	p := &Provider{ID: ProviderID, Model: "gemini-web-carbon", Service: eng, ThreadID: "t-tail"}
	sr, err := p.DoStream(context.Background(), provider.CallOptions{
		Prompt: provider.Prompt{{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "hi"}}}},
	})
	_, text, _, serr := collectStream(t, sr, err)
	if serr != nil {
		t.Fatalf("stream err: %v", serr)
	}
	if strings.Count(text, "1. item") != 1 || !strings.Contains(text, "bold and more") {
		t.Fatalf("expected no duplicated prefix on tail mutation, got %q", text)
	}

	// (b) MagpieBrowserDriver.Eval retries once on "Cannot find default execution context".
	var attempts int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		n := int(atomic.AddInt32(&attempts, 1))
		var req struct {
			ID int `json:"id"`
		}
		_ = json.Unmarshal(b, &req)
		if n == 1 {
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"isError":true,"content":[{"type":"text","text":"Cannot find default execution context"}]}}`, req.ID)
			return
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"isError":false,"content":[{"type":"text","text":"{\"ok\":true}"}]}}`, req.ID)
	}))
	defer srv.Close()

	d := &MagpieBrowserDriver{URL: srv.URL, HTTPClient: srv.Client()}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got, err := d.Eval(ctx, "sess-ctx", "t123", "1+1")
	if err != nil || got != `{"ok":true}` {
		t.Fatalf("expected Eval retry to succeed, got %q err=%v", got, err)
	}
	if atomic.LoadInt32(&attempts) != 2 {
		t.Fatalf("expected 2 attempts, got %d", atomic.LoadInt32(&attempts))
	}
}

func TestTextTailAfterOverlapMarkdownDedup(t *testing.T) {
	if got := textTailAfterOverlap("1. *item", "1. **item** ready"); got != " ready" {
		t.Fatalf("got %q, want %q", got, " ready")
	}
	if got := textTailAfterOverlap("hello", "hello world"); got != " world" {
		t.Fatalf("fast path got %q, want %q", got, " world")
	}
	if got := textTailAfterOverlap("abc", "xyz123"); got != "" {
		t.Fatalf("divergence got %q, want %q", got, "")
	}
}

func TestNormalizeConfigStripsLeadingAtOnAutoMention(t *testing.T) {
	cfg := Config{AutoMention: "  @@Alma  "}
	normalizeConfig(&cfg)
	if cfg.AutoMention != "Alma" {
		t.Fatalf("AutoMention = %q, want Alma", cfg.AutoMention)
	}
	st := newStore(t.TempDir())
	got, err := st.updateConfig(map[string]json.RawMessage{"autoMention": json.RawMessage(`"@Alma"`)})
	if err != nil || got.AutoMention != "Alma" {
		t.Fatalf("updateConfig AutoMention = %q err=%v, want Alma", got.AutoMention, err)
	}
}

func TestComposeTurnPromptFirstTurnVsContinuation(t *testing.T) {
	p := provider.Prompt{
		{Role: provider.RoleSystem, System: "You are a concise Go reviewer."},
		{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "Question one"}}},
		{Role: provider.RoleAssistant, Content: []provider.Part{{Type: provider.PartText, Text: "Answer one"}}},
		{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "Latest question"}}},
	}
	fresh := composeTurnPrompt(p, false)
	for _, want := range []string{"You are a concise Go reviewer.", "Question one", "Answer one", "Latest question"} {
		if !strings.Contains(fresh, want) {
			t.Fatalf("first-turn prompt missing %q:\n%s", want, fresh)
		}
	}
	cont := composeTurnPrompt(p, true)
	if cont != "Latest question" {
		t.Fatalf("continuation prompt = %q, want only latest user message", cont)
	}
	// Simple single user message on first turn without system stays clean.
	simple := composeTurnPrompt(provider.Prompt{
		{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "Solo hello"}}},
	}, false)
	if simple != "Solo hello" {
		t.Fatalf("simple first-turn prompt = %q", simple)
	}
}

func TestProviderAuthRequiredErrorPropagation(t *testing.T) {
	// Static check that the browser script carries the explicit auth_required message.
	script := buildSendScript("hi", "chat", "", "", "Alma")
	if !strings.Contains(script, "auth_required: Browser profile is not signed in to gemini.google.com") {
		t.Fatal("send script missing auth_required error string")
	}
	if !strings.Contains(script, "ensureMention") || !strings.Contains(script, "replace(/^@+/, '')") {
		t.Fatal("send script missing JS leading-@ guard")
	}

	authJSON := `{"ok":false,"error":"auth_required: Browser profile is not signed in to gemini.google.com. Sign in or select another Browser Profile in Settings -> Providers -> Gemini Web."}`
	drv := &fakeDriver{
		name:      "chrome-relay",
		available: true,
		onEval: func(script string) (string, error) {
			if strings.Contains(script, "const CFG = ") {
				return authJSON, nil
			}
			return `{}`, nil
		},
	}
	eng := &Engine{DataDir: t.TempDir(), Driver: drv}
	p := &Provider{ID: ProviderID, Model: "gemini-web-carbon", Service: eng, ThreadID: "auth-t1"}
	_, err := p.DoStream(context.Background(), provider.CallOptions{
		Prompt: provider.Prompt{{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "hello"}}}},
	})
	if err == nil || !strings.Contains(err.Error(), "auth_required: Browser profile is not signed in") {
		t.Fatalf("expected auth_required error from DoStream, got %v", err)
	}
}

func TestEphemeralTurnClosesTabAndLeavesNoSessionFile(t *testing.T) {
	dir := t.TempDir()
	drv := &fakeDriver{
		name: "chrome-relay", available: true, mentionOK: true,
		convURLAfter: "https://gemini.google.com/app/abc123",
		steps: []fakeStep{
			{text: "OK", stopVisible: true},
			{text: "OK", stopVisible: false},
			{text: "OK", stopVisible: false},
			{text: "OK", stopVisible: false},
		},
	}
	eng := &Engine{DataDir: dir, Driver: drv, PollEvery: 2 * time.Millisecond}
	p := &Provider{ID: ProviderID, Model: "gemini-web-helium", Service: eng, ThreadID: "ephemeral-test-1"}
	_, text, _, streamErr := collectStreamCall(t, func() (*provider.StreamResult, error) {
		return p.DoStream(context.Background(), provider.CallOptions{
			Prompt: provider.Prompt{{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "Reply with OK."}}}},
		})
	})
	if streamErr != nil || text != "OK" {
		t.Fatalf("ephemeral stream text=%q err=%v", text, streamErr)
	}
	if len(drv.closedTabs) == 0 || drv.closedTabs[len(drv.closedTabs)-1] != "tab-chrome-relay-1" {
		t.Fatalf("ephemeral tab was not closed: %v", drv.closedTabs)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "gemini-web-sessions.json")); err == nil && strings.Contains(string(b), "ephemeral-") {
		t.Fatalf("ephemeral turn polluted gemini-web-sessions.json: %s", b)
	}
}

func TestTestConnectionDefaultsToHelium(t *testing.T) {
	dir := t.TempDir()
	drv := &fakeDriver{
		name: "chrome-relay", available: true, mentionOK: true,
		steps: []fakeStep{
			{text: "OK", stopVisible: true},
			{text: "OK", stopVisible: false},
			{text: "OK", stopVisible: false},
			{text: "OK", stopVisible: false},
		},
	}
	eng := &Engine{DataDir: dir, Driver: drv, PollEvery: 2 * time.Millisecond}
	modelID, errText := eng.TestConnection(context.Background(), "", "")
	if errText != "" {
		t.Fatalf("TestConnection failed: %s", errText)
	}
	if modelID != "gemini-web-helium" {
		t.Fatalf("TestConnection default model = %q, want gemini-web-helium", modelID)
	}
	if len(drv.closedTabs) == 0 {
		t.Fatal("TestConnection left an orphan tab")
	}
}

func TestRateLimitedBannerFastFail(t *testing.T) {
	dir := t.TempDir()
	drv := &fakeDriver{
		name: "chrome-relay", available: true, mentionOK: true,
		steps: []fakeStep{{errorBanner: "You have reached your usage limit"}},
	}
	eng := &Engine{DataDir: dir, Driver: drv, PollEvery: 2 * time.Millisecond, Timeout: 10 * time.Second}
	p := &Provider{ID: ProviderID, Model: "gemini-web-helium", Service: eng, ThreadID: "rate-limit-t1"}
	_, _, _, streamErr := collectStreamCall(t, func() (*provider.StreamResult, error) {
		return p.DoStream(context.Background(), provider.CallOptions{
			Prompt: provider.Prompt{{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "hi"}}}},
		})
	})
	if streamErr == nil || !strings.Contains(streamErr.Error(), "rate_limited:") {
		t.Fatalf("expected rate_limited stream error, got %v", streamErr)
	}
	if drv.pollCalls > 2 {
		t.Fatalf("rate_limited did not fast-fail: %d polls", drv.pollCalls)
	}
	script := buildPollScript(0, false)
	for _, want := range []string{"errorBanner", "ERROR_BANNER_RE", "mat-mdc-snack-bar-container", "role=\"alert\""} {
		if !strings.Contains(script, want) {
			t.Fatalf("poll script missing %q", want)
		}
	}
}

func TestConversationUrlExtractionVariants(t *testing.T) {
	script := buildPollScript(0, false)
	start := strings.Index(script, "const CONVERSATION_PATH_RE = /")
	if start < 0 {
		t.Fatal("poll script missing CONVERSATION_PATH_RE")
	}
	end := strings.Index(script[start:], ";")
	if end < 0 {
		t.Fatal("CONVERSATION_PATH_RE not terminated")
	}
	decl := script[start : start+end]
	js := decl + `
const good = ["/app/c123", "/app/tasks/task1", "/gem/my-gem/abc123", "/u/1/gem/my-gem/abc123", "/notebook/nb1", "/u/2/notebook/nb1/"];
const bad = ["/app", "/gem/my-gem", "/notebook", "/u/1/app", "/app/tasks"];
for (const p of good) if (!CONVERSATION_PATH_RE.test(p)) throw new Error("rejected good: " + p);
for (const p of bad) if (CONVERSATION_PATH_RE.test(p)) throw new Error("accepted bad: " + p);
console.log("ok");
`
	cmd := exec.Command("node", "-e", js)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("CONVERSATION_PATH_RE check failed: %v: %s", err, out)
	}
	if !strings.Contains(script, "extractConversationUrl(location.href)") {
		t.Fatal("poll script does not call extractConversationUrl")
	}
}

func TestSameConversationURL(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"https://gemini.google.com/app/abc/", "https://gemini.google.com/app/abc", true},
		{"https://gemini.google.com/app/abc?hl=zh-CN", "https://gemini.google.com/app/abc", true},
		{"https://gemini.google.com/app/abc#hash", "https://gemini.google.com/app/abc", true},
		{"https://gemini.google.com/u/0/app/abc", "https://gemini.google.com/app/abc", true},
		{"https://gemini.google.com/app/abc", "https://gemini.google.com/u/1/app/abc", true},
		{"https://gemini.google.com/u/1/app/abc", "https://gemini.google.com/u/2/app/abc", false},
		{"https://gemini.google.com/gem/coder/xyz", "https://gemini.google.com/gem/coder/xyz/", true},
		{"https://gemini.google.com/gem/coder/xyz", "https://gemini.google.com/gem/coder/xyz2", false},
		{"https://gemini.google.com/notebook/nb123", "https://gemini.google.com/notebook/nb123", true},
		{"https://gemini.google.com/app/tasks/t1", "https://gemini.google.com/app/tasks/t1", true},
		{"https://gemini.google.com/app", "https://gemini.google.com/app", false},
		{"https://gemini.google.com/app", "https://gemini.google.com/app/abc", false},
		{"https://gemini.google.com/u/1/app", "https://gemini.google.com/app/abc", false},
		{"https://gemini.google.com/app/tasks", "https://gemini.google.com/app/tasks", false},
		{"https://example.com/app/abc", "https://gemini.google.com/app/abc", false},
		{"", "https://gemini.google.com/app/abc", false},
	}
	for _, c := range cases {
		if got := sameConversationURL(c.a, c.b); got != c.want {
			t.Errorf("sameConversationURL(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestClickElDispatchesPointerAndSingleClick(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	script := domHelpersJS + `
const calls = [];
globalThis.PointerEvent = function(type, init) { this.type = type; this.init = init; };
globalThis.MouseEvent = function(type, init) { this.type = type; this.init = init; };
const el = {
  dispatchEvent(ev) { calls.push(ev.type); return true; },
  click() { this.dispatchEvent({ type: 'click' }); }
};
clickEl(el);
console.log(JSON.stringify(calls));
`
	out, err := exec.Command(nodeBin, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("node execution failed: %v\n%s", err, out)
	}
	got := strings.TrimSpace(string(out))
	want := `["pointerdown","mousedown","pointerup","mouseup","click"]`
	if got != want {
		t.Fatalf("clickEl sequence = %s, want %s", got, want)
	}
}

func TestStaleDeletedConversationAutoRecoversWithHistory(t *testing.T) {
	dir := t.TempDir()
	closed := []string{}
	prompts := []string{}
	tabsAsked := []string{}
	sendCount := 0
	polls := 0
	drv := &fakeDriver{name: "chrome-relay", available: true, onEval: func(script string) (string, error) {
		if strings.Contains(script, "const CFG = ") {
			sendCount++
			idx := strings.Index(script, "const CFG = ")
			end := strings.Index(script[idx:], ";\n")
			var cfg struct {
				Prompt string `json:"prompt"`
			}
			_ = json.Unmarshal([]byte(script[idx+len("const CFG = "):idx+end]), &cfg)
			prompts = append(prompts, cfg.Prompt)
			if sendCount == 1 {
				return `{"ok":false,"error":"input_not_found"}`, nil
			}
			return `{"ok":true,"baselineCount":0,"conversationUrl":"https://gemini.google.com/app/fresh456"}`, nil
		}
		if strings.Contains(script, "const BASE = ") {
			polls++
			txt := "recovered reply"
			return fmt.Sprintf(`{"text":%q,"reasoning":"","stopVisible":false,"sendReady":true,"toolBusy":false}`, txt), nil
		}
		return `{"stopped":false}`, nil
	}}
	origEnsure := drv.EnsureTab
	_ = origEnsure
	eng := &Engine{DataDir: dir, Driver: drv, PollEvery: time.Millisecond}
	_ = eng.storeHandle().saveSession("thread-recover", Session{ConversationURL: "https://gemini.google.com/app/deleted123", TabID: "tab-dead"})
	// Wrap EnsureTab & CloseTab via a custom driver embedding fakeDriver.
	wrapped := &recoverDriver{fakeDriver: drv, tabsAsked: &tabsAsked, closed: &closed}
	eng.Driver = wrapped

	p := &Provider{ID: ProviderID, Model: "gemini-web-carbon", Service: eng, ThreadID: "thread-recover"}
	res, err := p.DoGenerate(context.Background(), provider.CallOptions{
		Prompt: provider.Prompt{
			{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "earlier question"}}},
			{Role: provider.RoleAssistant, Content: []provider.Part{{Type: provider.PartText, Text: "earlier answer"}}},
			{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "follow up now"}}},
		},
	})
	if err != nil {
		t.Fatalf("DoGenerate failed: %v", err)
	}
	gotText := ""
	for _, c := range res.Content {
		if c.Type == provider.ContentText {
			gotText += c.Text
		}
	}
	if gotText != "recovered reply" {
		t.Fatalf("unexpected text %q", gotText)
	}
	if len(closed) == 0 || closed[0] != "tab-dead" {
		t.Fatalf("dead tab must be closed, closed=%v", closed)
	}
	if len(tabsAsked) < 2 || tabsAsked[0] != "https://gemini.google.com/app/deleted123" || tabsAsked[1] != "https://gemini.google.com/app" {
		t.Fatalf("expected first deleted URL then appHomeURL, got %v", tabsAsked)
	}
	if len(prompts) != 2 || strings.Contains(prompts[0], "earlier question") || !strings.Contains(prompts[1], "earlier question") || !strings.Contains(prompts[1], "earlier answer") || !strings.Contains(prompts[1], "follow up now") {
		t.Fatalf("recovery prompt must carry history: prompts=%q", prompts)
	}
	sess, ok := eng.storeHandle().session("thread-recover")
	if !ok || sess.ConversationURL != "https://gemini.google.com/app/fresh456" {
		t.Fatalf("session not updated to fresh URL: %+v", sess)
	}
}

type recoverDriver struct {
	*fakeDriver
	tabsAsked *[]string
	closed    *[]string
}

func (r *recoverDriver) EnsureTab(ctx context.Context, sessionKey, targetURL, tabHint string) (string, error) {
	*r.tabsAsked = append(*r.tabsAsked, targetURL)
	if targetURL == "https://gemini.google.com/app/deleted123" {
		return "tab-dead", nil
	}
	return "tab-fresh", nil
}

func (r *recoverDriver) CloseTab(ctx context.Context, sessionKey, tabID string) error {
	*r.closed = append(*r.closed, tabID)
	return nil
}

func TestExplicitBlankAutoMentionOverridesGatewayLinkage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/mcp-gateway/status" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"enabled":true,"connectorName":"Alma"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	mcpConnectorCache.mu.Lock()
	mcpConnectorCache.at = time.Time{}
	mcpConnectorCache.name = ""
	mcpConnectorCache.mu.Unlock()

	eng := &Engine{DataDir: t.TempDir(), BaseURL: srv.URL, Driver: &fakeDriver{name: "chrome-relay", available: true}}
	rr := httptest.NewRecorder()
	eng.routeStatus(rr, httptest.NewRequest(http.MethodGet, "/api/gemini-web/status", nil), nil, false)
	if !strings.Contains(rr.Body.String(), `"autoMention":"Alma"`) {
		t.Fatalf("expected default linkage autoMention Alma, got %s", rr.Body.String())
	}

	rr = httptest.NewRecorder()
	eng.routeConfig(rr, httptest.NewRequest(http.MethodPost, "/api/gemini-web/config", nil), []byte(`{"autoMention":""}`), false)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"autoMentionSet":true`) || !strings.Contains(rr.Body.String(), `"autoMention":""`) {
		t.Fatalf("expected explicit blank override, got %d %s", rr.Code, rr.Body.String())
	}
	cfg := eng.config()
	if cfg.AutoMention != "" || !cfg.AutoMentionSet {
		t.Fatalf("Engine.config() must keep blank autoMention after explicit clear, got %+v", cfg)
	}
	raw, _ := os.ReadFile(filepath.Join(eng.DataDir, "gemini-web-config.json"))
	if !strings.Contains(string(raw), `"autoMentionSet": true`) {
		t.Fatalf("autoMentionSet not persisted to disk: %s", string(raw))
	}
}

func TestRouteResetSession(t *testing.T) {
	eng := &Engine{DataDir: t.TempDir(), Driver: &fakeDriver{name: "chrome-relay", available: true}}
	_ = eng.storeHandle().saveSession("t1", Session{ConversationURL: "https://gemini.google.com/app/one"})
	_ = eng.storeHandle().saveSession("t2", Session{ConversationURL: "https://gemini.google.com/app/two"})
	if eng.storeHandle().sessionCount() != 2 {
		t.Fatal("expected 2 seeded sessions")
	}
	rr := httptest.NewRecorder()
	eng.routeResetSession(rr, httptest.NewRequest(http.MethodPost, "/api/gemini-web/reset-session", nil), []byte(`{"threadId":"t1"}`), false)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"cleared":1`) || !strings.Contains(rr.Body.String(), `"sessionCount":1`) {
		t.Fatalf("single reset failed: %d %s", rr.Code, rr.Body.String())
	}
	if _, ok := eng.storeHandle().session("t1"); ok {
		t.Fatal("t1 must be deleted from memory")
	}
	rr = httptest.NewRecorder()
	eng.routeResetSession(rr, httptest.NewRequest(http.MethodPost, "/api/gemini-web/reset-session", nil), []byte(`{"all":true}`), false)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"sessionCount":0`) {
		t.Fatalf("all reset failed: %d %s", rr.Code, rr.Body.String())
	}
	if eng.storeHandle().sessionCount() != 0 {
		t.Fatal("all sessions must be cleared")
	}
}

func TestRound4PromptSanitizationAndGenerateRoute(t *testing.T) {
	dirty := "<relevant_memories>user likes tea</relevant_memories>\n[Context: <reminder>Authoritative Local DateTime: 2026-12-29T12:00:00</reminder>]\n<referenced_objects>file1</referenced_objects>\nHello Gemini"
	if got := stripTurnContextNoise(dirty); got != "<referenced_objects>file1</referenced_objects>\nHello Gemini" {
		t.Fatalf("stripTurnContextNoise got %q", got)
	}
	builtin := strings.Repeat("You are Alma — not an assistant. ", 400) + " SELFIE BOUNDARY CORE BEHAVIOR:"
	if sanitizeSystemPromptForWeb(builtin) != "" {
		t.Fatal("built-in harness prompt must be stripped")
	}
	if sanitizeSystemPromptForWeb("LANGUAGE RULE (CRITICAL): x CORE BEHAVIOR: y") != "" {
		t.Fatal("LANGUAGE RULE + CORE BEHAVIOR marker must be stripped")
	}
	if sanitizeSystemPromptForWeb("Always answer in haiku.") != "Always answer in haiku." {
		t.Fatal("custom system prompt must be preserved")
	}
	// Full first turn: system harness + dirty user message -> clean composer text.
	got := composeTurnPrompt(provider.Prompt{
		{Role: provider.RoleSystem, System: builtin},
		{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: dirty}}},
	}, false)
	if strings.Contains(got, "You are Alma") || strings.Contains(got, "Authoritative Local DateTime") || strings.Contains(got, "relevant_memories") {
		t.Fatalf("harness/context leaked into composer prompt: %s", got)
	}
	if !strings.Contains(got, "Hello Gemini") || !strings.Contains(got, "<referenced_objects>") {
		t.Fatalf("user text or referenced_objects lost: %s", got)
	}
	// Custom system prompt + prior history is kept on first turn.
	custom := composeTurnPrompt(provider.Prompt{
		{Role: provider.RoleSystem, System: "Always answer in haiku."},
		{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "hi"}}},
		{Role: provider.RoleAssistant, Content: []provider.Part{{Type: provider.PartText, Text: "hello"}}},
		{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "next"}}},
	}, false)
	if !strings.Contains(custom, "Always answer in haiku.") || !strings.Contains(custom, "Prior conversation:") {
		t.Fatalf("custom system or history missing: %s", custom)
	}

	// /api/gemini-web/generate with string prompt and array prompt: ephemeral tab closed, zero session saved.
	for _, body := range []string{
		`{"modelId":"unknown-model","prompt":"Say OK"}`,
		`{"modelId":"gemini-web-helium","prompt":[{"role":"system","content":"be brief"},{"role":"user","content":[{"type":"text","text":"Say OK"}]}]}`,
	} {
		fd := &fakeDriver{name: "chrome-relay", available: true, steps: []fakeStep{{text: "OK"}}}
		fd.pollCalls = -1 // force final state on first poll
		eng := &Engine{DataDir: t.TempDir(), Driver: fd, PollEvery: 5 * time.Millisecond}
		_, _ = eng.storeHandle().updateConfig(map[string]json.RawMessage{"autoMention": json.RawMessage(`""`), "autoMentionSet": json.RawMessage(`true`)})
		rr := httptest.NewRecorder()
		if err := eng.routeGenerate(rr, httptest.NewRequest(http.MethodPost, "/api/gemini-web/generate", strings.NewReader(body)), []byte(body), false); err != nil {
			t.Fatal(err)
		}
		if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"ok":true`) || !strings.Contains(rr.Body.String(), `"text":"OK"`) {
			t.Fatalf("routeGenerate failed: %d %s", rr.Code, rr.Body.String())
		}
		if !strings.Contains(rr.Body.String(), `"model":"gemini-web-helium"`) {
			t.Fatalf("expected model fallback to helium: %s", rr.Body.String())
		}
		if len(fd.closedTabs) != 1 || eng.storeHandle().sessionCount() != 0 {
			t.Fatalf("ephemeral tab not closed or session saved: closed=%v sessions=%d", fd.closedTabs, eng.storeHandle().sessionCount())
		}
	}
}

type r4FakeChromeHub struct {
	toolOut string
}

func (h *r4FakeChromeHub) Connected() bool { return true }
func (h *r4FakeChromeHub) RunTool(ctx context.Context, name string, input []byte) ([]byte, error) {
	if name == "ChromeRelayListTabs" {
		return []byte(`{"tabs":[{"id":4242,"url":"https://gemini.google.com/app/abc"}]}`), nil
	}
	return []byte(h.toolOut), nil
}

func TestChromeRelayOnTabNotifiesTabID(t *testing.T) {
	var seen []string
	d := &ChromeRelayDriver{Hub: &r4FakeChromeHub{}, OnTab: func(id string) { seen = append(seen, id) }}
	tid, err := d.EnsureTab(context.Background(), "s1", "https://gemini.google.com/app/abc", "")
	if err != nil || tid != "4242" || len(seen) != 1 || seen[0] != "4242" {
		t.Fatalf("EnsureTab existing: tid=%s err=%v seen=%v", tid, err, seen)
	}
	seen = nil
	d2 := &ChromeRelayDriver{Hub: &r4FakeChromeHub{toolOut: `{"tabId":777}`}, OnTab: func(id string) { seen = append(seen, id) }}
	tid2, err := d2.EnsureTab(context.Background(), "s1", "https://gemini.google.com/app/new", "")
	if err != nil || tid2 != "777" || len(seen) != 1 || seen[0] != "777" {
		t.Fatalf("EnsureTab navigate: tid=%s err=%v seen=%v", tid2, err, seen)
	}
}
