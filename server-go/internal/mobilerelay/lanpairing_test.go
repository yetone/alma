package mobilerelay

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func TestLanPairingPrefersDistinctAdapters(t *testing.T) {
	adapters := []lanAdapter{
		ad("en1", "192.168.1.2", "10.0.0.2"), ad("en0", "30.1.2.3"),
		ad("en3", "30.172.1.7"), ad("en4", "10.1.2.3"), ad("en5", "10.2.3.4"),
	}
	if got := strings.Join(pairingHosts("mac", adapters), ","); got != "30.1.2.3,192.168.1.2,30.172.1.7,10.1.2.3" {
		t.Fatalf("unexpected pairing hosts: %s", got)
	}
	if got := pairingHosts("mac.local", nil); len(got) != 0 {
		t.Fatalf("expected no pairing hosts offline, got %v", got)
	}
	virtualOnly := []lanAdapter{ad("utun2", "10.1.1.1"), ad("Wintun", "198.18.0.1", "198.19.255.1")}
	if got := pairingHosts("mac.local", virtualOnly); len(got) != 0 {
		t.Fatalf("expected no pairing hosts on virtual/fake-ip adapters, got %v", got)
	}
	withFakeIP := []lanAdapter{ad("Wintun", "198.18.0.1"), ad("en0", "30.172.1.7")}
	if got := strings.Join(pairingHosts("mac.local", withFakeIP), ","); got != "mac.local,30.172.1.7" {
		t.Fatalf("expected fake-ip omitted from pairing hosts, got %s", got)
	}
	if got := strings.Join(lanHostsOf("mac.local", withFakeIP), ","); got != "mac.local,30.172.1.7" {
		t.Fatalf("expected fake-ip omitted from discovery hosts, got %s", got)
	}
}

func TestTeamRelayAccountUnderLanOnly(t *testing.T) {
	withTok := parseObj(t, `{"mobileRelay":{"enabled":true,"lanOnly":true,"connectCode":"c1","registrationKey":"tok"}}`)
	if u, k := TeamRelayAccount(withTok); u != defaultRelayURL || k != "tok" {
		t.Fatalf("with token: got (%q, %q)", u, k)
	}
	noTok := parseObj(t, `{"mobileRelay":{"enabled":true,"lanOnly":true,"connectCode":"c1"}}`)
	if u, k := TeamRelayAccount(noTok); u != defaultRelayURL || k != "" {
		t.Fatalf("without token: got (%q, %q)", u, k)
	}
	withURL := parseObj(t, `{"mobileRelay":{"enabled":true,"lanOnly":true,"serverUrl":"https://custom.example","connectCode":"c1","registrationKey":"tok"}}`)
	if u, k := TeamRelayAccount(withURL); u != "https://custom.example" || k != "tok" {
		t.Fatalf("with saved url: got (%q, %q)", u, k)
	}
}

func TestLanPairingOffline(t *testing.T) {
	lanFixture(t)
	lanAdapters = func() []lanAdapter {
		return []lanAdapter{
			ad("utun2", "10.1.1.1"), ad("en1", "192.168.1.2", "10.0.0.2"), ad("en3", "30.172.1.7"),
			ad("en0", "0.1.2.3", "127.0.0.1", "169.254.1.2", "224.0.0.1", "255.255.255.255", "100.64.0.1", "100.127.255.255", "30.1.2.3", "30.1.2.3"),
		}
	}
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !FromPhone(r, "") {
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	t.Cleanup(local.Close)
	rt := NewRuntime(RuntimeConfig{})
	t.Cleanup(rt.Close)
	var syncer *Syncer
	reg, _ := setupWith(t, "", func(s *Service) {
		s.code = nil
		syncer = NewSyncer(SyncerConfig{Relay: rt, Settings: s.Settings.Stored, LocalAddr: local.Listener.Addr().String()})
		t.Cleanup(syncer.Close)
		s.Sync = syncer.Sync
		s.Relay = rt
		s.Live = func(context.Context, bool, *jsonx.Object) (*jsonx.Object, error) {
			o := jsonx.NewObject()
			ph := jsonx.NewObject()
			ph.Set("connectedNow", false)
			ph.Set("lastSeenAt", nil)
			ph.Set("devices", []any{})
			o.Set("phones", ph)
			syncer.AddLanPairing(o)
			syncer.MergeLanPhones(o)
			return o, nil
		}
	})
	call := func(path, body string) *jsonx.Object {
		t.Helper()
		method := "POST"
		if path == "status" {
			method = "GET"
		}
		w, err := routetest.Do(t, reg, method, "/api/mobile-relay/"+path, body)
		if err != nil || w.Code != 200 {
			t.Fatalf("%s failed: %v %v", path, err, w)
		}
		return parseObj(t, w.Body.String())
	}
	enabled := call("enable", `{"lanOnly":true}`)
	if enabled.Val("lanOnly") != true || enabled.Val("e2eEncryption") != true {
		t.Fatalf("expected lanOnly enabled with e2e, got %v", enabled)
	}
	status := call("status", "")
	if status.Val("lanOnly") != true {
		t.Fatalf("expected lanOnly status, got %v", status)
	}
	if phones, _ := jsonx.AsObject(status.Val("phones")); phones == nil || phones.Val("connectedNow") != false || phones.Val("lastSeenAt") != nil {
		t.Fatalf("expected offline phone before handshake, got %v", status.Val("phones"))
	}
	if rt.Main() != nil || syncer.current().mapper != nil || containsStr(syncer.current().Candidates().Keys(), "public") {
		t.Fatal("local pairing started a relay or advertised a public route")
	}
	if _, err := syncer.current().AnswerRTC(context.Background(), ""); err != errRTCOff {
		t.Fatal("RTC enabled in LAN-only mode")
	}
	link, err := url.Parse(status.Val("pairingLink").(string))
	if err != nil || len(link.Query().Get("k")) != 43 || link.Query().Get("u") != "" || containsStr(status.Keys(), "lanPairing") {
		t.Fatal("invalid offline pairing status")
	}
	code := link.Query().Get("k")
	want := fmt.Sprintf(`{"port":%d,"hosts":["mac.local","30.1.2.3","192.168.1.2","30.172.1.7"]}`, syncer.current().Port())
	if link.String() != "alma://connect?k="+code+"&e2e=1&lan="+url.QueryEscape(want) {
		t.Fatalf("unexpected offline pairing link: %s", link.String())
	}
	prevAdapters := lanAdapters
	lanAdapters = func() []lanAdapter { return nil }
	if offline := call("status", ""); offline.Val("pairingLink") != nil {
		t.Fatalf("expected nil pairingLink without physical adapters, got %v", offline.Val("pairingLink"))
	}
	lanAdapters = prevAdapters
	lan := parseObj(t, link.Query().Get("lan"))
	port := int(lan.Val("port").(float64))
	phone := dialLanPhone(t, port, code)
	select {
	case <-phone.ready:
	case <-time.After(5 * time.Second):
		t.Fatal("offline handshake failed")
	}
	// Authenticated LAN-direct phone must appear online in status (wait briefly
	// for the responder goroutine to finish processing the initiator's final ok).
	deadline := time.Now().Add(2 * time.Second)
	for {
		liveStatus := call("status", "")
		if phones, _ := jsonx.AsObject(liveStatus.Val("phones")); phones != nil && phones.Val("connectedNow") == true && phones.Val("lastSeenAt") != nil {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("expected connected phone after handshake, got %v", liveStatus.Val("phones"))
		}
		time.Sleep(10 * time.Millisecond)
	}
	phone.s.SendFrame(frameOf("t", "hreq", "id", "1", "method", "GET", "path", "/hello", "headers", jsonx.NewObject()))
	if phone.next(t, "hres").Val("status") != 200.0 {
		t.Fatal("offline request missing phone proof")
	}
	phone.next(t, "hend")
	// The app replaces its cache with this authenticated response after a scan.
	phone.s.SendFrame(frameOf("t", "hreq", "id", "2", "method", "GET", "path", "/__alma_lan__", "headers", jsonx.NewObject()))
	if phone.next(t, "hres").Val("status") != 200.0 {
		t.Fatal("candidate refresh failed")
	}
	refresh := parseObj(t, string(phone.next(t, "hchunk").Val("b").([]byte)))
	phone.next(t, "hend")
	if refresh.Val("port") != lan.Val("port") || string(jsonx.Marshal(refresh.Val("hosts"))) != `["mac.local","30.1.2.3","192.168.1.2","30.172.1.7","10.0.0.2"]` {
		t.Fatalf("unexpected reconnect candidates: %s", jsonx.Marshal(refresh))
	}
	call("regenerate", "")
	select {
	case <-phone.done:
	case <-time.After(5 * time.Second):
		t.Fatal("old session survived regeneration")
	}
	if active, _ := syncer.current().PhoneActivity(); active != 0 {
		t.Fatalf("expected 0 active phones after disconnect, got %d", active)
	}
	old := dialLanPhone(t, syncer.current().Port(), code)
	select {
	case <-old.done:
	case <-old.ready:
		t.Fatal("retired code accepted")
	case <-time.After(5 * time.Second):
		t.Fatal("retired session not closed")
	}
	for _, got := range []*jsonx.Object{call("e2e", `{"enabled":false}`), call("enable", `{"lanOnly":true,"e2eEncryption":false}`)} {
		if got.Val("e2eEncryption") != true || rt.Main() != nil || len(rt.retired) != 0 {
			t.Fatal("local pairing allowed plaintext or registered retired codes")
		}
	}
	listener := syncer.current()
	if listener.Port() == 0 {
		t.Fatal("listener did not restart")
	}
	for _, status := range []*jsonx.Object{call("disable", ""), call("status", "")} {
		if listener.Port() != 0 || containsStr(status.Keys(), "lanPairing") || status.Val("lanOnly") != nil || status.Val("pairingLink") != nil {
			t.Fatal("LAN advertised while off")
		}
	}
}

func TestLanOnlyEnablePreservesCustomRelayKey(t *testing.T) {
	reg, f := setup(t, `{"mobileRelay":{"enabled":false,"serverUrl":"https://r.test","connectCode":"c0","e2eEncryption":true,"registrationKey":"ka"}}`)
	w, err := routetest.Do(t, reg, "POST", "/api/mobile-relay/enable", `{"lanOnly":true}`)
	if err != nil || w.Code != 200 {
		t.Fatalf("enable lanOnly: %v %v", w, err)
	}
	want := `{"mobileRelay":{"enabled":true,"serverUrl":"https://r.test","connectCode":"c0","e2eEncryption":true,"registrationKey":"ka","lanOnly":true}}`
	if got := stored(t, f); got != want {
		t.Fatalf("after enable lanOnly\nstored %s\nwant   %s", got, want)
	}
}
