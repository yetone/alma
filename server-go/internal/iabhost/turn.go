package iabhost

import (
	"bytes"
	"context"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/providers"
)

// DefaultRelayURL is DEFAULT_MOBILE_RELAY_URL.
const DefaultRelayURL = "https://relay.alma.now"

const legacyRelayURL = "https://alma-relay.yetoneful.workers.dev"

// turnTimeout is fetchTurnIceServers' abort.
var turnTimeout = 8 * time.Second

// turnCache is server.ts turnCache and turnInFlight.
type turnCache struct {
	mu        sync.Mutex
	servers   []any
	expiresAt float64 // ms: asked for again after this
	validTo   float64 // ms: still good until then
	inflight  chan struct{}
	last      []any
}

func nowMS() float64 { return float64(time.Now().UnixNano()) / 1e6 }

func (h *Hub) cachedIceServers() ([]any, bool) {
	t := &h.turn
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.servers != nil && t.expiresAt > nowMS() {
		return t.servers, true
	}
	return nil, false
}

// iceServers is fetchTurnIceServers(): the relay's TURN credentials,
// cached until shortly before they expire, [] when there are none.
func (h *Hub) iceServers() []any {
	t := &h.turn
	now := nowMS()
	t.mu.Lock()
	if t.servers != nil && t.expiresAt > now {
		s := t.servers
		t.mu.Unlock()
		return s
	}
	if t.servers != nil && t.validTo > now {
		// Old enough to renew, good enough to start with: the video doesn't
		// wait for the request.
		s := t.servers
		if t.inflight == nil {
			t.inflight = make(chan struct{})
			go h.renewIceServers(t.inflight)
		}
		t.mu.Unlock()
		return s
	}
	if ch := t.inflight; ch != nil {
		t.mu.Unlock()
		<-ch
		t.mu.Lock()
		s := t.last
		t.mu.Unlock()
		return s
	}
	ch := make(chan struct{})
	t.inflight = ch
	t.mu.Unlock()
	return h.renewIceServers(ch)
}

// renewIceServers asks the relay and closes ch, the request in flight.
func (h *Hub) renewIceServers(ch chan struct{}) []any {
	t := &h.turn
	now := nowMS()
	servers, ttlMS := h.fetchTurn()
	t.mu.Lock()
	if servers == nil {
		servers = []any{}
	} else {
		t.servers, t.expiresAt, t.validTo = servers, now+ttlMS*0.8, now+ttlMS*0.95
	}
	t.last = servers
	t.inflight = nil
	close(ch)
	t.mu.Unlock()
	return servers
}

// relayTarget is readMobileRelaySettings()'s serverUrl and registrationKey.
func relayTarget(st *jsonx.Object) (string, string) {
	if st == nil {
		return "", ""
	}
	relay, ok := jsonx.AsObject(st.Val("mobileRelay"))
	if !ok {
		return "", ""
	}
	u, _ := relay.Val("serverUrl").(string)
	u = strings.TrimRight(u, "/")
	if u == legacyRelayURL {
		u = DefaultRelayURL
	}
	key, _ := relay.Val("registrationKey").(string)
	return u, key
}

// fetchTurn is the request: nil servers for none (not cached).
func (h *Hub) fetchTurn() ([]any, float64) {
	var st *jsonx.Object
	if h.cfg.Settings != nil {
		var err error
		if st, err = h.cfg.Settings(context.Background()); err != nil {
			st = nil
		}
	}
	base, key := relayTarget(st)
	if base == "" {
		base = DefaultRelayURL
	}
	ctx, cancel := context.WithTimeout(context.Background(), turnTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/turn", bytes.NewReader(nil))
	if err != nil {
		h.cfg.Logf("[iab-rtc] TURN credentials unavailable: %v", err)
		return nil, 0
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := http.DefaultClient
	if h.cfg.Client != nil {
		client = h.cfg.Client()
	}
	resp, err := client.Do(req)
	if err != nil {
		h.cfg.Logf("[iab-rtc] TURN credentials unavailable: %v", err)
		return nil, 0
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		if resp.StatusCode != 401 && resp.StatusCode != 404 {
			h.cfg.Logf("[iab-rtc] TURN credentials: HTTP %d", resp.StatusCode)
		}
		return nil, 0
	}
	data, err := providers.ReadBody(resp)
	if err != nil {
		h.cfg.Logf("[iab-rtc] TURN credentials unavailable: %v", err)
		return nil, 0
	}
	v, err := jsonx.Parse(data)
	if err != nil {
		return nil, 0
	}
	body, ok := jsonx.AsObject(v)
	if !ok {
		return nil, 0
	}
	list, _ := body.Val("iceServers").([]any)
	var servers []any
	for _, s := range list {
		if o, ok := jsonx.AsObject(s); ok && jsonx.Truthy(o.Val("urls")) {
			servers = append(servers, s)
		}
	}
	if len(servers) == 0 {
		return nil, 0
	}
	ttl := jsonx.ToNumber(body.Val("ttl"))
	if ttl == 0 || math.IsNaN(ttl) {
		ttl = 3600
	}
	return servers, math.Max(60, ttl) * 1000
}
