package mobilerelay

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func parseObj(t *testing.T, s string) *jsonx.Object {
	t.Helper()
	v, err := jsonx.Parse([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	o, _ := jsonx.AsObject(v)
	return o
}

const syncNow = int64(1_800_000_000_000)

// The key and config syncMobileRelayFromSettings computes in Node.
func TestSyncConfigMatchesNode(t *testing.T) {
	st := parseObj(t, `{"mobileRelay":{"enabled":true,"serverUrl":"https://alma-relay.yetoneful.workers.dev/","connectCode":"c2",
		"registrationKey":"rk","retiredCodes":[{"code":"c0","at":`+strconv.FormatInt(syncNow-retiredTTLms, 10)+`},{"code":"c1","at":`+strconv.FormatInt(syncNow-1000, 10)+`},{"code":"c2","at":`+strconv.FormatInt(syncNow, 10)+`}]}}`)
	cfg, key := SyncConfig(st, "Mac", "/u/logs/mobile-relay.log", syncNow)
	if key != `["https://relay.alma.now","c2","rk",true,"Mac",["c1"]]` {
		t.Fatalf("key %s", key)
	}
	if got := string(jsonx.Marshal(cfg)); got != `{"serverUrl":"https://relay.alma.now","connectCode":"c2","registrationKey":"rk","e2eEncryption":true,"deviceName":"Mac","retiredCodes":["c1"],"logFile":"/u/logs/mobile-relay.log"}` {
		t.Fatalf("cfg %s", got)
	}

	// Plain (no E2E): no retired codes; no registration key: '' in the key, absent in the config.
	st = parseObj(t, `{"mobileRelay":{"enabled":true,"serverUrl":"http://r.test","connectCode":"c","e2eEncryption":false,"registrationKey":"",
		"retiredCodes":[{"code":"c1","at":`+strconv.FormatInt(syncNow, 10)+`}]}}`)
	cfg, key = SyncConfig(st, "Mac", "", syncNow)
	if key != `["http://r.test","c","",false,"Mac",[]]` {
		t.Fatalf("plain key %s", key)
	}
	if got := string(jsonx.Marshal(cfg)); got != `{"serverUrl":"http://r.test","connectCode":"c","e2eEncryption":false,"deviceName":"Mac","retiredCodes":[],"logFile":null}` {
		t.Fatalf("plain cfg %s", got)
	}

	for _, s := range []string{
		`{}`,
		`{"mobileRelay":null}`,
		`{"mobileRelay":"yes"}`,
		`{"mobileRelay":{"enabled":"true","serverUrl":"http://r.test","connectCode":"c"}}`,
		`{"mobileRelay":{"enabled":true,"serverUrl":"http://r.test","connectCode":""}}`,
		`{"mobileRelay":{"enabled":true,"connectCode":"c","serverUrl":""}}`,
		`{"mobileRelay":{"enabled":false,"serverUrl":"http://r.test","connectCode":"c"}}`,
	} {
		if cfg, key := SyncConfig(parseObj(t, s), "Mac", "", syncNow); cfg != nil || key != "null" {
			t.Fatalf("%s: %s %s", s, jsonx.Marshal(cfg), key)
		}
	}
}

func TestSyncerRestoresLocalPairing(t *testing.T) {
	lanFixture(t)
	st := parseObj(t, `{"mobileRelay":{"enabled":true,"lanOnly":true,"connectCode":"existing","e2eEncryption":false,"registrationKey":"token"}}`)
	rt := NewRuntime(RuntimeConfig{})
	t.Cleanup(rt.Close)
	s := NewSyncer(SyncerConfig{Relay: rt, Settings: func(context.Context) (*jsonx.Object, error) { return st, nil }})
	t.Cleanup(s.Close)
	ctx := context.Background()
	s.Sync(ctx)
	lan := s.current()
	s.Sync(ctx)
	if lan.Port() == 0 || lan.cfg.Code != "existing" || lan != s.current() || rt.Main() != nil || rt.Reconnect() {
		t.Fatal("stored LAN-only pairing was not restored idempotently")
	}
	section, _ := relaySection(st)
	section.Delete("lanOnly")
	section.Set("serverUrl", "http://127.0.0.1:1")
	s.Sync(ctx)
	if lan.Port() != 0 || rt.Main() == nil || s.current() != nil {
		t.Fatal("could not switch to ordinary plaintext relay")
	}
	section.Set("lanOnly", true)
	s.Sync(ctx)
	if rt.Main() != nil || s.current().Port() == 0 {
		t.Fatal("relay survived switch back to LAN-only")
	}
}

func TestSyncerAppliesAndRunsLanDirect(t *testing.T) {
	lanFixture(t)
	dir := t.TempDir()
	stored := `{"mobileRelay":{"enabled":true,"serverUrl":"http://127.0.0.1:1","connectCode":"c1"}}`
	reads := 0
	rt := NewRuntime(RuntimeConfig{LocalAddr: "127.0.0.1:9"})
	t.Cleanup(rt.Close)
	name := "Mac"
	s := NewSyncer(SyncerConfig{
		Relay: rt,
		Settings: func(context.Context) (*jsonx.Object, error) {
			reads++
			return parseObj(t, stored), nil
		},
		DeviceName: func(*jsonx.Object) string { return name },
		LogFile:    filepath.Join(dir, "logs", "mobile-relay.log"),
		LocalAddr:  "127.0.0.1:9",
		now:        func() time.Time { return time.UnixMilli(syncNow) },
	})
	t.Cleanup(s.Close)
	ctx := context.Background()

	s.Sync(ctx)
	main := rt.Main()
	if main == nil || main.cfg.ConnectCode != "c1" || !main.cfg.E2E || main.cfg.DeviceName != "Mac" {
		t.Fatal("relay not applied")
	}
	lan := s.current()
	if lan == nil || lan.Port() == 0 || lan.cfg.Code != "c1" {
		t.Fatal("LAN direct not started")
	}
	// The runtime's tunnels answer the LAN candidates from here.
	if got, _ := rt.host.LAN(ctx); got != lan.CandidatesJSON() || got == "null" {
		t.Fatalf("lan %s", got)
	}
	waitLog(t, filepath.Join(dir, "logs", "mobile-relay.log"), "LAN direct listening on tcp/"+strconv.Itoa(lan.Port()))

	// The same settings again: nothing restarts.
	s.Sync(ctx)
	if rt.Main() != main || s.current() != lan || reads != 2 {
		t.Fatal("a repeated sync restarted something")
	}
	// A Tailscale address typed in Settings is offered at once, with no
	// restart (Discord: Wakkana).
	stored = `{"mobileRelay":{"enabled":true,"serverUrl":"http://127.0.0.1:1","connectCode":"c1"},"network":{"tailnetAddress":"100.88.1.2"}}`
	s.Sync(ctx)
	if rt.Main() != main || s.current() != lan || !strings.Contains(lan.CandidatesJSON(), `"tailnet":["100.88.1.2","100.101.7.3"]`) {
		t.Fatalf("typed tailnet: %s", lan.CandidatesJSON())
	}
	// A rename re-registers.
	name = "Mac 2"
	s.Sync(ctx)
	if rt.Main() == main || rt.Main().cfg.DeviceName != "Mac 2" || s.current() == lan || lan.Port() != 0 {
		t.Fatal("rename not applied")
	}
	// Plain pairing: the relay without LAN direct.
	stored = `{"mobileRelay":{"enabled":true,"serverUrl":"http://127.0.0.1:1","connectCode":"c1","e2eEncryption":false}}`
	s.Sync(ctx)
	if rt.Main() == nil || rt.Main().cfg.E2E || s.current() != nil || s.LANJSON() != "null" || s.LanFirewall() != nil {
		t.Fatal("plain")
	}
	// Off: everything stops.
	stored = `{"mobileRelay":{"enabled":false}}`
	s.Sync(ctx)
	if rt.Main() != nil || s.current() != nil {
		t.Fatal("off")
	}

	// Node's sync op runs the same sync.
	stored = `{"mobileRelay":{"enabled":true,"serverUrl":"http://127.0.0.1:1","connectCode":"c3"}}`
	if rt.onSync == nil || rt.lanJSON == nil {
		t.Fatal("runtime not wired")
	}
	rt.onSync(ctx)
	if rt.Main() == nil || rt.Main().cfg.ConnectCode != "c3" || s.current() == nil {
		t.Fatal("sync op")
	}

	// Close stops LAN direct; later syncs do nothing.
	lan = s.current()
	s.Close()
	if lan.Port() != 0 {
		t.Fatal("LAN direct still up after Close")
	}
	stored = `{"mobileRelay":{"enabled":true,"serverUrl":"http://127.0.0.1:1","connectCode":"c4"}}`
	s.Sync(ctx)
	if s.current() != nil || rt.Main().cfg.ConnectCode != "c3" {
		t.Fatal("sync after Close")
	}
}

func TestSyncerReportsLanStartError(t *testing.T) {
	lanFixture(t)
	okListen := lanListen
	st := parseObj(t, `{"mobileRelay":{"enabled":true,"lanOnly":true,"connectCode":"c1"}}`)
	rt := NewRuntime(RuntimeConfig{})
	t.Cleanup(rt.Close)
	s := NewSyncer(SyncerConfig{Relay: rt, Settings: func(context.Context) (*jsonx.Object, error) { return st, nil }})
	t.Cleanup(s.Close)
	ctx := context.Background()

	lanListen = func(int) (net.Listener, error) { return nil, errors.New("bind failed") }
	s.Sync(ctx)
	if s.current() != nil {
		t.Fatal("LAN direct reported listening after its listener failed")
	}
	live := jsonx.NewObject()
	s.AddLanPairing(live)
	if live.Val("lanError") != "bind failed" || live.Val("lanPairing") != nil {
		t.Fatalf("failed start status: %s", jsonx.Marshal(live))
	}

	// A retry sync with the same settings restarts the listener and clears the error.
	lanListen = okListen
	s.Sync(ctx)
	live = jsonx.NewObject()
	s.AddLanPairing(live)
	if s.current() == nil || live.Val("lanError") != nil || live.Val("lanPairing") == nil {
		t.Fatalf("recovered status: %s", jsonx.Marshal(live))
	}

	// Turning Remote Access off clears it too.
	section, _ := relaySection(st)
	section.Set("enabled", false)
	s.Sync(ctx)
	live = jsonx.NewObject()
	s.AddLanPairing(live)
	if live.Val("lanError") != nil || live.Val("lanPairing") != nil {
		t.Fatalf("off status: %s", jsonx.Marshal(live))
	}
}

func TestSyncerFirewallBridge(t *testing.T) {
	lanFixture(t)
	stored := `{"mobileRelay":{"enabled":true,"serverUrl":"http://127.0.0.1:1","connectCode":"c1"}}`
	rt := NewRuntime(RuntimeConfig{})
	t.Cleanup(rt.Close)
	s := NewSyncer(SyncerConfig{Relay: rt, Settings: func(context.Context) (*jsonx.Object, error) { return parseObj(t, stored), nil }})
	t.Cleanup(s.Close)
	ctx := context.Background()
	out, _ := s.Firewall(ctx, "state", nil)
	if string(jsonx.Marshal(out)) != `{"running":false}` {
		t.Fatalf("idle %s", jsonx.Marshal(out))
	}
	s.Sync(ctx)
	out, _ = s.Firewall(ctx, "state", nil)
	inst, _ := out.Val("instance").(float64)
	if out.Val("running") != true || out.Val("port") != float64(s.current().Port()) || inst == 0 || out.Val("execPath") != lanExecPath() {
		t.Fatalf("state %s", jsonx.Marshal(out))
	}
	set := func(args string) any {
		o, _ := s.Firewall(ctx, "set", parseObj(t, args))
		return o.Val("stored")
	}
	if set(`{"instance":`+jsonx.FormatNumber(inst+1)+`,"found":"windows"}`) != false {
		t.Fatal("stale instance stored")
	}
	if set(`{"instance":"x","found":"windows"}`) != false {
		t.Fatal("bad instance stored")
	}
	if set(`{"instance":`+jsonx.FormatNumber(inst)+`,"found":"windows"}`) != true {
		t.Fatal("not stored")
	}
	if got := string(jsonx.Marshal(s.LanFirewall())); got != `{"name":"windows","port":`+strconv.Itoa(s.current().Port())+`}` {
		t.Fatalf("lanFirewall %s", got)
	}
	// Anything but "windows" clears it, as in Node.
	if set(`{"instance":`+jsonx.FormatNumber(inst)+`,"found":"ufw"}`) != true || s.LanFirewall() != nil {
		t.Fatal("not cleared")
	}
}
