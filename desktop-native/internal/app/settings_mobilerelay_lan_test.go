package app

import (
	"encoding/json"
	"image/color"
	"net/http"
	"sync"
	"testing"
	"time"
)

// greenLeftOf counts greenish pixels just to the left of text: the status
// mark sRowOf draws before its description.
func greenLeftOf(t *testing.T, sh *settingsHarness, text string) int {
	t.Helper()
	r, ok := sh.tt.Find(text)
	if !ok {
		t.Fatalf("no %q: %q", text, sh.tt.Texts())
	}
	img := sh.tt.Image()
	b := img.Bounds()
	x1 := int(r.X) - 1
	x0 := max(b.Min.X, x1-20)
	y0 := max(b.Min.Y, int(r.Y)-2)
	y1 := min(b.Max.Y, int(r.Y+r.H)+2)
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x <= x1; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if int(c.G) > int(c.R)+10 && int(c.G) > int(c.B)+8 {
				n++
			}
		}
	}
	return n
}

// In LAN-only mode the top switch follows the LAN listener, not the relay's
// stopped state; a waiting network hides the code action until a listener
// answers again; a listener that failed to start says so instead of waiting.
func TestRemoteAccessLanOnlyStates(t *testing.T) {
	var mu sync.Mutex
	status := map[string]any{}
	sh := newSettingsHarnessWith(t, "mobileRelay", 1100, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/mobile-relay/status" {
			return false
		}
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(status)
		return true
	})
	st := pageState[mobileRelayState](&sh.a.sw, "mobileRelay")
	set := func(m map[string]any) {
		mu.Lock()
		status = m
		mu.Unlock()
		st.status, st.asked, st.pairOpen, st.appQR = nil, false, false, ""
		st.poll.kick()
		sh.until(t, "the status", func() bool { return st.status != nil })
		sh.frames(20)
	}
	has := func(where string, texts ...string) {
		t.Helper()
		for _, s := range texts {
			if !sh.tt.HasText(s) {
				t.Errorf("%s: no %q in %q", where, s, sh.tt.Texts())
			}
		}
	}
	hasNot := func(where string, texts ...string) {
		t.Helper()
		for _, s := range texts {
			if sh.tt.HasText(s) {
				t.Errorf("%s: %q shows", where, s)
			}
		}
	}
	seen := time.Now().UnixMilli()
	base := func(more map[string]any) map[string]any {
		m := map[string]any{
			"enabled": true, "lanOnly": true, "e2eEncryption": true, "autoDeviceName": "Studio",
			"phones": map[string]any{"connectedNow": false, "lastSeenAt": seen, "devices": []any{
				map[string]any{"id": "p1", "name": "iPhone", "appVersion": "1.69", "lastSeenAt": seen},
			}},
		}
		for k, v := range more {
			m[k] = v
		}
		return m
	}

	set(base(map[string]any{"pairingLink": nil}))
	has("lan waiting", "Waiting for network", "Waiting for a local network")
	hasNot("lan waiting", "Pair a phone", "Hide code")

	link := "alma://connect?k=test&e2e=1&lan=%7B%22port%22%3A23019%2C%22hosts%22%3A%5B%22192.168.1.10%22%5D%7D"
	set(base(map[string]any{"pairingLink": link}))
	if st.qrImg == nil {
		t.Fatal("lan listening: no QR")
	}
	if n := greenLeftOf(t, sh, "Direct connection only · End-to-end encrypted"); n == 0 {
		t.Error("lan listening: top switch dot is not green")
	}
	has("lan listening", "Pair a phone", "End-to-end encryption")
	hasNot("lan listening", "Disable")
	sh.click(t, "Pair a phone")
	sh.frames(8)
	has("lan listening pair", "Install Alma on your phone", "Hide code")

	lanErr := "listen tcp :23019: bind: permission denied"
	set(base(map[string]any{"pairingLink": nil, "lanError": lanErr}))
	has("lan error", "Couldn't start local network access", "Retry")
	hasNot("lan error", lanErr, "Waiting for network", "Waiting for a local network", "Pair a phone", "Hide code")

	set(base(map[string]any{"pairingLink": link, "lanFirewall": map[string]any{"name": "windows", "port": 23019}}))
	has("lan firewall", "Firewall blocks local network connections")
	hasNot("lan firewall", "Phones on this Wi-Fi go through the relay")
}
