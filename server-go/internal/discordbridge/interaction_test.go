package discordbridge

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/discord"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestPrefixList(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{`["ext:"," partner_ ","ext:","partner_"]`, []string{"ext:", "partner_"}},
		{`"[\"ext:\",\" partner_ \",\"\",\"  \",42,null]"`, []string{"ext:", "partner_"}},
		{`["","   ","\t\n",4,false,null,{}]`, []string{}},
		{`"not json"`, nil},
		{`"{}"`, nil},
		{`123`, nil},
		{`true`, nil},
		{`{}`, nil},
		{`null`, nil},
	}
	for _, tc := range cases {
		v, _ := jsonx.Parse([]byte(tc.in))
		got := prefixList(v)
		if len(got) == 0 && len(tc.want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("prefixList(%s) = %#v, want %#v", tc.in, got, tc.want)
		}
	}
}

func TestShouldIgnoreInteractionCustomID(t *testing.T) {
	if !shouldIgnoreInteractionCustomID("ext:approve", []string{"ext:"}) {
		t.Error("matching prefix should be ignored")
	}
	if shouldIgnoreInteractionCustomID("EXT:approve", []string{"ext:"}) {
		t.Error("prefix matching must be case-sensitive")
	}
	if shouldIgnoreInteractionCustomID("other:ext:approve", []string{"ext:"}) {
		t.Error("substring match must not be ignored")
	}
	if shouldIgnoreInteractionCustomID("", []string{"ext:"}) {
		t.Error("empty custom_id must not match")
	}
	if shouldIgnoreInteractionCustomID("ext:approve", nil) {
		t.Error("empty prefix list must not match")
	}
	if shouldIgnoreInteractionCustomID("ext:approve", []string{""}) {
		t.Error("empty string prefix must not match everything")
	}
}

func interactionEvent(id, token, customID string, componentType int, values ...string) map[string]any {
	data := map[string]any{
		"custom_id":      customID,
		"component_type": componentType,
	}
	if values != nil {
		vs := make([]any, len(values))
		for i, v := range values {
			vs[i] = v
		}
		data["values"] = vs
	}
	return map[string]any{
		"id":         id,
		"type":       3,
		"token":      token,
		"channel_id": "700",
		"guild_id":   "800",
		"member": map[string]any{
			"user": map[string]any{"id": "901", "username": "owner"},
		},
		"data": data,
	}
}

type recordedCallback struct {
	path string
	body string
}

type callbackRecorder struct {
	base http.RoundTripper
	ch   chan recordedCallback
}

func (r *callbackRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	var bodyCopy string
	isCallback := req.Method == http.MethodPost &&
		strings.Contains(req.URL.Path, "/interactions/") &&
		strings.HasSuffix(req.URL.Path, "/callback")
	if isCallback && req.Body != nil {
		b, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		bodyCopy = string(b)
		req.Body = io.NopCloser(bytes.NewReader(b))
	}
	resp, err := r.base.RoundTrip(req)
	if err == nil && isCallback {
		r.ch <- recordedCallback{
			path: strings.TrimPrefix(req.URL.Path, "/api/v10"),
			body: bodyCopy,
		}
	}
	return resp, err
}

func takeComponentActions(node *fakeRT) []string {
	node.mu.Lock()
	defer node.mu.Unlock()
	var actions []string
	for i, call := range node.calls {
		if call != "component" {
			continue
		}
		var actionID string
		if i < len(node.args) && node.args[i] != nil {
			actionID = str(node.args[i].Val("actionId"))
		}
		actions = append(actions, actionID)
	}
	node.calls = nil
	node.args = nil
	return actions
}

func TestOwnedBotInteractionIgnorePrefixes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := newOwnFake(t)
	u, _ := url.Parse(f.srv.URL)
	rec := &callbackRecorder{
		base: ownRewrite{u},
		ch:   make(chan recordedCallback, 32),
	}
	rt := discord.New(discord.Config{HTTP: &http.Client{Transport: rec}, Logf: t.Logf})
	t.Cleanup(rt.Close)
	node := &fakeRT{}

	var settingsMu sync.Mutex
	discordSettings := `{"enabled":true,"botToken":"t-own"}`
	s := New(Config{
		BotInGo: true, Discord: rt, RT: node.rt, Logf: t.Logf,
		StatePath: func() string { return filepath.Join(t.TempDir(), "discord-state.json") },
		Settings: func(context.Context) (*jsonx.Object, error) {
			settingsMu.Lock()
			defer settingsMu.Unlock()
			v, _ := jsonx.Parse([]byte(`{"discord":` + discordSettings + `}`))
			o, _ := jsonx.AsObject(v)
			return o, nil
		},
	})
	t.Cleanup(s.Close)

	ready := func() *websocketConnWrap {
		t.Helper()
		c := f.accept()
		f.write(c, map[string]any{"op": 10, "d": map[string]any{"heartbeat_interval": 41250}})
		f.recvOp(2)
		f.dispatch(c, "READY", map[string]any{
			"v": 10, "session_id": "s", "resume_gateway_url": "wss://gateway.invalid",
			"user":   map[string]any{"id": "900", "username": "ct_bot", "bot": true},
			"guilds": []any{map[string]any{"id": "800", "unavailable": true}},
		})
		f.dispatch(c, "GUILD_CREATE", map[string]any{
			"id": "800", "name": "G", "unavailable": false,
			"members": []any{}, "threads": []any{}, "roles": []any{},
			"channels": []any{map[string]any{"id": "700", "type": 0, "name": "general", "guild_id": "800", "permission_overwrites": []any{}}},
		})
		f.recvOp(3)
		f.took()
		takeComponentActions(node)
		return &websocketConnWrap{f: f, send: func(typ string, d any) { f.dispatch(c, typ, d) }}
	}

	waitDefaultAck := func(id, tok string) {
		t.Helper()
		wantPath := "/interactions/" + id + "/" + tok + "/callback"
		select {
		case cb := <-rec.ch:
			if cb.path != wantPath {
				t.Fatalf("unexpected callback %s (body=%s), want %s", cb.path, cb.body, wantPath)
			}
			v, err := jsonx.Parse([]byte(cb.body))
			if err != nil {
				t.Fatalf("callback %s invalid JSON %q: %v", cb.path, cb.body, err)
			}
			o, ok := jsonx.AsObject(v)
			if !ok {
				t.Fatalf("callback %s body is not an object: %s", cb.path, cb.body)
			}
			if gotType := o.Val("type"); gotType != float64(6) {
				t.Fatalf("callback %s type = %v, want 6 (DEFERRED_UPDATE_MESSAGE); body=%s", cb.path, gotType, cb.body)
			}
			if o.Val("data") != nil {
				t.Fatalf("callback %s unexpected data field for deferUpdate: %s", cb.path, cb.body)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for callback %s", wantPath)
		}
	}

	assertNoExtraCallback := func() {
		t.Helper()
		select {
		case cb := <-rec.ch:
			t.Fatalf("unexpected extra callback %s (body=%s)", cb.path, cb.body)
		default:
		}
	}

	// 1. Default config: unknown button still gets type-6 deferUpdate callback.
	s.Boot()
	gw := ready()
	gw.send("INTERACTION_CREATE", interactionEvent("101", "tok-101", "ct_other_button", 2))
	waitDefaultAck("101", "tok-101")
	assertNoExtraCallback()
	if got := takeComponentActions(node); !reflect.DeepEqual(got, []string{"ct_other_button"}) {
		t.Fatalf("default config component actionIds = %#v, want [ct_other_button]", got)
	}
	f.took()

	// 2. Valid + mixed invalid entries: skip matching raw custom_id prefixes before ACK,
	//    while still ACKing non-matching custom_ids (including select menus whose value starts with an ignored prefix).
	prev, _ := jsonx.Parse([]byte(`{"discord":` + discordSettings + `}`))
	po, _ := jsonx.AsObject(prev)
	settingsMu.Lock()
	discordSettings = `{"enabled":true,"botToken":"t-own","ignoreInteractionCustomIdPrefixes":["","   ",42,null," ext: ","ext:","partner_"]}`
	settingsMu.Unlock()
	next, _ := jsonx.Parse([]byte(`{"discord":` + discordSettings + `}`))
	no, _ := jsonx.AsObject(next)
	s.SettingsWritten(po, no)
	gw = ready()

	// Dispatch ignored events ahead of sequential non-ignored sentinels on the
	// same ordered gateway stream: Owned invokes onInteraction synchronously
	// per frame before reading the next frame, so waiting for each sentinel's
	// callback deterministically proves the preceding ignored events completed
	// without spawning a component call or ACK.
	gw.send("INTERACTION_CREATE", interactionEvent("201", "tok-201", "ext:approve", 2))
	gw.send("INTERACTION_CREATE", interactionEvent("202", "tok-202", "partner_menu", 3, "plain_value"))
	gw.send("INTERACTION_CREATE", interactionEvent("203", "tok-203", "other_select", 3, "ext:value_only"))
	waitDefaultAck("203", "tok-203")

	gw.send("INTERACTION_CREATE", interactionEvent("204", "tok-204", "EXT:approve", 2))
	waitDefaultAck("204", "tok-204")

	gw.send("INTERACTION_CREATE", interactionEvent("205", "tok-205", "ct_other_button", 2))
	waitDefaultAck("205", "tok-205")
	assertNoExtraCallback()

	hits := strings.Join(f.took(), "\n")
	if strings.Contains(hits, "/interactions/201/") || strings.Contains(hits, "/interactions/202/") {
		t.Fatalf("ignored interaction prefix must not send callback, got:\n%s", hits)
	}
	wantActions := []string{"ext:value_only", "EXT:approve", "ct_other_button"}
	if got := takeComponentActions(node); !reflect.DeepEqual(got, wantActions) {
		t.Fatalf("component actionIds = %#v, want %#v", got, wantActions)
	}

	// 3. Entirely invalid config falls back to default type-6 ACK behavior.
	prev2 := no
	settingsMu.Lock()
	discordSettings = `{"enabled":true,"botToken":"t-own","ignoreInteractionCustomIdPrefixes":"not-json"}`
	settingsMu.Unlock()
	next2, _ := jsonx.Parse([]byte(`{"discord":` + discordSettings + `}`))
	no2, _ := jsonx.AsObject(next2)
	s.SettingsWritten(prev2, no2)
	gw = ready()

	gw.send("INTERACTION_CREATE", interactionEvent("301", "tok-301", "ext:approve", 2))
	waitDefaultAck("301", "tok-301")
	assertNoExtraCallback()
	if got := takeComponentActions(node); !reflect.DeepEqual(got, []string{"ext:approve"}) {
		t.Fatalf("invalid config fallback component actionIds = %#v, want [ext:approve]", got)
	}
}

type websocketConnWrap struct {
	f    *ownFake
	send func(typ string, d any)
}
