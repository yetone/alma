package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// Settings → Channels → QQ: the bot's App ID and secret, the test's
// answer, the Gateway connection's state, and a turned-away sender taken
// into the allowlist with one click. Blocked ids are bare openids — the
// kind, not a prefix, says whether one is a user or a group.
func TestQQPage(t *testing.T) {
	chIsolateLocal(t)
	var mu sync.Mutex
	connected := true
	var tested map[string]any
	restarts := 0
	sh := newSettingsHarnessWith(t, "channels", 1600, func(w http.ResponseWriter, r *http.Request) bool {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/api/qq/status":
			last := time.Now().Add(-2 * time.Minute).UnixMilli()
			st := map[string]any{"running": true, "connected": connected, "startedAt": last, "lastEventTime": last, "lastError": "",
				"blocked": []any{
					map[string]any{"kind": "user", "id": "u-openid-9", "preview": "hi", "at": last},
					map[string]any{"kind": "group", "id": "g-openid-1", "preview": "yo", "at": last},
				}}
			if !connected {
				st["lastError"] = "QQ gateway: invalid appSecret"
			}
			_ = json.NewEncoder(w).Encode(st)
		case "/api/settings/test-qq":
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &tested)
			_, _ = w.Write([]byte(`{"ok":false,"error":"invalid appSecret"}`))
		case "/api/qq/restart":
			restarts++
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			return false
		}
		return true
	})
	st := pageState[chState](&sh.a.sw, "channels")
	st.tab = "qq"
	sh.frames(10)
	if !sh.tt.HasText("QQ Bot") || sh.tt.HasText("App Secret") {
		t.Fatalf("off: %q", sh.tt.Texts())
	}
	chUpdate(&sh.a.sw, "qq", "enabled", true)
	chUpdate(&sh.a.sw, "qq", "appId", "1024TEST")
	chUpdate(&sh.a.sw, "qq", "appSecret", "s3cret")
	chUpdate(&sh.a.sw, "qq", "allowlistOnly", true)
	waitText := func(text string) {
		t.Helper()
		for i := 0; i < 300 && !sh.tt.HasText(text); i++ {
			sh.frames(1)
		}
		if !sh.tt.HasText(text) {
			t.Fatalf("no %q on screen: %q", text, sh.tt.Texts())
		}
	}
	for _, want := range []string{"App ID", "App Secret", "User Allowlist", "Group Allowlist", "Connected"} {
		waitText(want)
	}
	userChip, groupChip := "“hi” — u-openid-9", "“yo” — g-openid-1"
	waitText(userChip)
	waitText(groupChip)
	if !sh.tt.HasText("Last message 2m ago") {
		t.Errorf("no last message time: %q", sh.tt.Texts())
	}
	chShot(sh.tt, "qq-connected.png")

	sh.click(t, "Test")
	waitText("invalid appSecret")
	mu.Lock()
	if fmt.Sprint(tested["appId"], "/", tested["appSecret"]) != "1024TEST/s3cret" {
		t.Errorf("test sent %v", tested)
	}
	mu.Unlock()

	sh.click(t, userChip)
	sh.frames(5)
	if got := chStrList(sh.a.sw.get("qq.allowedUserIds")); strings.Join(got, ",") != "u-openid-9" {
		t.Errorf("allowedUserIds = %v", got)
	}
	if got := chStrList(sh.a.sw.get("qq.allowedChatIds")); len(got) != 0 {
		t.Errorf("a user chip went into the group list: %v", got)
	}
	sh.frames(5)
	if sh.tt.HasText(userChip) {
		t.Error("an allowlisted sender is still offered")
	}

	mu.Lock()
	connected = false
	mu.Unlock()
	for i := 0; i < 300 && st.qq.poll.busy; i++ {
		sh.frames(1)
	}
	st.qq.poll.at = time.Time{} // the next poll, not five seconds on
	waitText("Reconnect")
	waitText("QQ gateway: invalid appSecret")
	chShot(sh.tt, "qq-down.png")
	sh.click(t, "Reconnect")
	for i := 0; i < 300; i++ {
		mu.Lock()
		n := restarts
		mu.Unlock()
		if n > 0 {
			break
		}
		sh.frames(1)
	}
	mu.Lock()
	defer mu.Unlock()
	if restarts != 1 {
		t.Errorf("restarts = %d", restarts)
	}
}

// Cron delivery offers QQ with the other bots.
func TestQQCronPlatform(t *testing.T) {
	found := false
	for _, p := range cronPlatforms {
		found = found || p == "qq"
	}
	if !found || cronPlatformName("qq") != "QQ" {
		t.Fatalf("cronPlatforms %v, name %q", cronPlatforms, cronPlatformName("qq"))
	}
	if !a2ChannelAnchors["qq"] {
		t.Error("no Settings anchor for qq")
	}
}
