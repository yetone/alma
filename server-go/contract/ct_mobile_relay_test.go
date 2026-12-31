//go:build contract

package contract

import (
	"bytes"
	"encoding/base64"
	"net/url"
	"strings"
	"testing"
)

// Remote Access (the phone relay). The relay URL used here is always
// http://127.0.0.1:1, where nothing listens, so the relay client only ever
// fails to connect locally; relay.alma.now is never contacted. The
// sign-in flow is completed against the loopback callback with a fake
// token, never through the community site.

var mobileRelayStatusShape = obj{
	"enabled": "bool", "serverUrl": "string", "e2eEncryption": "bool", "connectUrl": "string|null", "pairingLink": "string|null",
	"hasToken": "bool", "accountEmail": "string|null", "autoDeviceName": "string", "state": "string", "lastError": "string|null",
	"connectedAt": "any", "phones": obj{"connectedNow": "bool", "lastSeenAt": "number|null", "devices": "array"}, "lanFirewall": "object|null", "lanError": "string|null",
}

const ctRelayURL = "http://127.0.0.1:1"

func ctFakeRelayToken(email string) string {
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"none"}`)) + "." + enc([]byte(`{"email":"`+email+`"}`)) + "." + enc([]byte("ct-signature"))
}

func TestCtMobileRelay(t *testing.T) {
	c := newClient(t)

	// route: GET /api/mobile-relay/status
	st := c.get("/api/mobile-relay/status").Want(200).Obj()
	assertShape(t, "status", st, mobileRelayStatusShape)
	if st["hasToken"] == true || st["enabled"] == true {
		t.Skipf("this server already has Remote Access set up (enabled=%v hasToken=%v); the test would replace it", st["enabled"], st["hasToken"])
	}
	settings := c.get("/api/settings").Want(200).Obj()
	beforeRelay, _ := settings["mobileRelay"].(map[string]any)
	t.Cleanup(func() {
		c.post("/api/mobile-relay/disable", nil)
		c.post("/api/mobile-relay/token", map[string]any{"relayToken": ""})
		restore := map[string]any{"enabled": false, "serverUrl": "", "connectCode": ""}
		for k, v := range beforeRelay {
			if k != "registrationKey" {
				restore[k] = v
			}
		}
		c.put("/api/settings", map[string]any{"mobileRelay": restore})
	})

	// route: POST /api/mobile-relay/lan-firewall/allow
	wantErr(t, c.post("/api/mobile-relay/lan-firewall/allow", nil), 500, "LAN direct is not running")

	// route: DELETE /api/mobile-relay/phones/:id
	wantErr(t, c.del("/api/mobile-relay/phones/ct-nope"), 404, "No such phone")
	pc := newClient(t)
	pc.hdr.Set("x-alma-device", "ct-phone-device")
	wantErr(t, pc.del("/api/mobile-relay/phones/ct-nope"), 403, "Only this computer can remove a paired phone")

	// route: POST /api/mobile-relay/enable
	bad := "Relay server URL must start with http:// or https://"
	wantErr(t, c.post("/api/mobile-relay/enable", map[string]any{}), 400, bad)
	wantErr(t, c.post("/api/mobile-relay/enable", map[string]any{"serverUrl": "ftp://127.0.0.1:1"}), 400, bad)
	wantErr(t, c.post("/api/mobile-relay/enable", map[string]any{"serverUrl": 7}), 400, bad)
	e := c.post("/api/mobile-relay/enable", map[string]any{"serverUrl": " " + ctRelayURL + "// ", "e2eEncryption": false}).Want(200).Obj()
	assertShape(t, "enable", e, mobileRelayStatusShape)
	connect := str(e["connectUrl"])
	if e["enabled"] != true || e["serverUrl"] != ctRelayURL || e["e2eEncryption"] != false || e["hasToken"] != false ||
		!strings.HasPrefix(connect, ctRelayURL+"/c/") || e["pairingLink"] != "alma://connect?u="+url.QueryEscape(connect) {
		t.Fatalf("enable: %v", e)
	}
	if strings.Contains(str(e["serverUrl"]), "alma.now") {
		t.Fatalf("relay URL is a real relay")
	}
	code := strings.TrimPrefix(connect, ctRelayURL+"/c/")
	// Enabling again keeps the connect code.
	e = c.post("/api/mobile-relay/enable", map[string]any{"serverUrl": ctRelayURL}).Want(200).Obj()
	if e["connectUrl"] != connect {
		t.Fatalf("re-enable changed the code: %v", e["connectUrl"])
	}

	// route: POST /api/mobile-relay/e2e
	wantErr(t, c.post("/api/mobile-relay/e2e", map[string]any{}), 400, "enabled must be a boolean")
	wantErr(t, c.post("/api/mobile-relay/e2e", map[string]any{"enabled": "true"}), 400, "enabled must be a boolean")
	e = c.post("/api/mobile-relay/e2e", map[string]any{"enabled": true}).Want(200).Obj()
	// In E2E mode the code never appears in a URL the relay sees.
	wantPrefix := "alma://connect?u=" + url.QueryEscape(ctRelayURL) + "&k=" + url.QueryEscape(code) + "&e2e=1"
	gotLink := str(e["pairingLink"])
	if e["e2eEncryption"] != true || e["connectUrl"] != nil ||
		!(gotLink == wantPrefix || strings.HasPrefix(gotLink, wantPrefix+"&lan=")) {
		t.Fatalf("e2e on: %v", e)
	}
	e = c.post("/api/mobile-relay/e2e", map[string]any{"enabled": false}).Want(200).Obj()
	if e["e2eEncryption"] != false || e["connectUrl"] != connect {
		t.Fatalf("e2e off: %v", e)
	}

	// route: POST /api/mobile-relay/regenerate
	g := c.post("/api/mobile-relay/regenerate", nil).Want(200).Obj()
	assertShape(t, "regenerate", g, mobileRelayStatusShape)
	if g["connectUrl"] == connect || !strings.HasPrefix(str(g["connectUrl"]), ctRelayURL+"/c/") {
		t.Fatalf("regenerate kept the code: %v", g["connectUrl"])
	}

	// route: POST /api/mobile-relay/reconnect
	rc := c.post("/api/mobile-relay/reconnect", nil).Want(200).Obj()
	assertShape(t, "reconnect", rc, mobileRelayStatusShape)
	if rc["enabled"] != true || rc["state"] == "connected" {
		t.Fatalf("reconnect against a closed port: %v", rc)
	}

	// route: POST /api/mobile-relay/token
	tk := c.post("/api/mobile-relay/token", map[string]any{"relayToken": "  " + ctFakeRelayToken("ct@example.invalid") + "  "}).Want(200).Obj()
	if tk["hasToken"] != true || tk["accountEmail"] != "ct@example.invalid" {
		t.Fatalf("token: %v", tk)
	}
	// A self-host registration key (not a JWT) has no account email.
	tk = c.post("/api/mobile-relay/token", map[string]any{"relayToken": "ct-self-host-key"}).Want(200).Obj()
	if tk["hasToken"] != true || tk["accountEmail"] != nil {
		t.Fatalf("self-host key: %v", tk)
	}
	tk = c.post("/api/mobile-relay/token", map[string]any{"relayToken": ""}).Want(200).Obj()
	if tk["hasToken"] != false || tk["accountEmail"] != nil {
		t.Fatalf("clear token: %v", tk)
	}

	// route: POST /api/mobile-relay/connect-account
	ca := c.post("/api/mobile-relay/connect-account", nil).Want(200).Obj()
	assertShape(t, "connect-account", ca, obj{"url": "string", "state": "string"})
	if !strings.Contains(str(ca["url"]), "/connect-desktop?redirect_port=") || !strings.HasSuffix(str(ca["url"]), "&state="+str(ca["state"])) {
		t.Fatalf("connect-account url: %v", ca)
	}

	// route: GET /api/mobile-relay/oauth-callback
	cb := func(state, token string) *ctResp {
		return c.get("/api/mobile-relay/oauth-callback?state=" + url.QueryEscape(state) + "&token=" + url.QueryEscape(token))
	}
	r := cb("ct-stale-state", ctFakeRelayToken("x@example.invalid"))
	if r.Status != 400 || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") || !bytes.Contains(r.Body, []byte("stale")) {
		t.Fatalf("callback with a stale state: %d %s", r.Status, r.Body)
	}
	r = cb(str(ca["state"]), "not-a-jwt")
	if r.Status != 400 || !bytes.Contains(r.Body, []byte("malformed")) {
		t.Fatalf("callback with a malformed token: %d %s", r.Status, r.Body)
	}
	// The state was consumed by that attempt.
	if r = cb(str(ca["state"]), ctFakeRelayToken("x@example.invalid")); r.Status != 400 || !bytes.Contains(r.Body, []byte("stale")) {
		t.Fatalf("reused state: %d %s", r.Status, r.Body)
	}
	c.post("/api/mobile-relay/disable", nil).Want(200)
	ca = c.post("/api/mobile-relay/connect-account", nil).Want(200).Obj()
	r = cb(str(ca["state"]), ctFakeRelayToken("signed@example.invalid"))
	if r.Status != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") || !bytes.Contains(r.Body, []byte("Alma is connected")) {
		t.Fatalf("callback success: %d %s", r.Status, r.Body)
	}
	s := c.get("/api/mobile-relay/status").Want(200).Obj()
	// Signing in turns Remote Access on with the stored relay URL.
	if s["enabled"] != true || s["hasToken"] != true || s["accountEmail"] != "signed@example.invalid" || s["serverUrl"] != ctRelayURL {
		t.Fatalf("status after sign-in: %v", s)
	}

	// route: POST /api/mobile-relay/disable
	d := c.post("/api/mobile-relay/disable", nil).Want(200).Obj()
	assertShape(t, "disable", d, mobileRelayStatusShape)
	if d["enabled"] != false || d["connectUrl"] != nil || d["pairingLink"] != nil || d["state"] != "stopped" || d["hasToken"] != true {
		t.Fatalf("disable: %v", d)
	}
	wantErr(t, c.post("/api/mobile-relay/lan-firewall/allow", nil), 500, "LAN direct is not running")
	c.post("/api/mobile-relay/token", map[string]any{"relayToken": ""}).Want(200)
}

// A phone that registered for pushes shows up as a paired phone and can be
// removed; once removed it cannot register again.
func TestCtMobileRelayPairedPhone(t *testing.T) {
	c := newClient(t)
	tok := ctAPNsToken()
	devID := "ct-" + tok[:20]
	name := uniq("CT iPhone")
	t.Cleanup(func() { c.del("/api/mobile/push-devices/" + tok) })
	c.post("/api/mobile/push-devices", map[string]any{"token": tok, "deviceId": devID, "deviceName": name, "appVersion": "9.9"}).Want(200)

	var row map[string]any
	for _, p := range c.get("/api/mobile-relay/status").Want(200).Obj()["phones"].(map[string]any)["devices"].([]any) {
		if dig(p, "name") == name {
			row = p.(map[string]any)
		}
	}
	if row == nil {
		t.Fatalf("registered phone %q not among paired phones", name)
	}
	assertShape(t, "paired phone", row, obj{"id": "string", "name": name, "appVersion": "9.9", "platform": "ios", "lastSeenAt": "number", "revocable": true})

	// route: DELETE /api/mobile-relay/phones/:id
	r := c.del("/api/mobile-relay/phones/" + esc(str(row["id"]))).Want(200).Obj()
	assertShape(t, "remove phone", r, obj{"ok": true, "revocable": true, "status": mobileRelayStatusShape})
	for _, p := range dig(r, "status", "phones", "devices").([]any) {
		if dig(p, "name") == name {
			t.Fatalf("removed phone still listed")
		}
	}
	wantErr(t, c.del("/api/mobile-relay/phones/"+esc(str(row["id"]))), 404, "No such phone")
	// The phone is refused from now on.
	wantErr(t, c.post("/api/mobile/push-devices", map[string]any{"token": ctAPNsToken(), "deviceId": devID}), 403, "device_revoked")
}
