package server

import (
	"context"
	"regexp"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func g290Op(t *testing.T, s *Server, body string) *jsonx.Object {
	t.Helper()
	o, ok := s.teamOrgHost(context.Background(), g287Obj(t, body))
	if !ok {
		t.Fatalf("%s: left to Node", body)
	}
	v, _ := jsonx.AsObject(o.Val("value"))
	if v == nil {
		t.Fatalf("%s: %s", body, jsonx.MarshalString(o))
	}
	return v
}

func g290Host(t *testing.T, s *Server) *jsonx.Object {
	t.Helper()
	st, err := s.Settings.Stored(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	team, _ := jsonx.AsObject(st.Val("team"))
	host, _ := jsonx.AsObject(team.Val("host"))
	return host
}

// TestG290FreshSettingsDoesNotPanic verifies that the first team-host write
// on an empty database initializes settings instead of panicking while cloning
// the missing settings row.
func TestG290FreshSettingsDoesNotPanic(t *testing.T) {
	s, db, _, _ := g287Host(t)
	s.TeamHost.Stop()
	if _, err := db.Exec(`DELETE FROM app_settings WHERE id = 'default'`); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("fresh team-host write panicked: %v", r)
		}
	}()

	if _, ok := s.teamOrgHost(context.Background(), g287Obj(t, `{"op":"enable","patch":{"enabled":true,"name":"Org"}}`)); !ok {
		t.Fatal("fresh settings write was not handled by Go")
	}
}

// TestG290OrgHostSettings: team-name, relay, disable and enable are
// writeHostSettings and syncTeamHostFromSettings in Go, answered with
// hostParts; stopping and starting the host send TeamCore's team_status.
func TestG290OrgHostSettings(t *testing.T) {
	s, srv, synced := g288WS(t)
	c := g288Dial(t, srv)
	g288Next(t, c)
	port, _, _ := s.TeamHost.IdleHost()

	// team-name: stored, the members view again, no relay parts.
	v := g290Op(t, s, `{"op":"team-name","teamName":"Crew"}`)
	hs, _ := jsonx.AsObject(v.Val("hostSettings"))
	st, _ := jsonx.AsObject(v.Val("hostStatus"))
	if hs.Val("teamName") != "Crew" || st.Val("running") != true || v.Has("relay") || v.Has("lanAddresses") {
		t.Fatalf("team-name %s", jsonx.MarshalString(v))
	}
	if g290Host(t, s).Val("teamName") != "Crew" {
		t.Fatal("teamName not stored")
	}
	if f := g288Next(t, c); f.Val("type") != "team_members_changed" {
		t.Fatalf("members frame %s", jsonx.MarshalString(f))
	}

	// relay on with no relay account: a relay code minted, no tunnel.
	v = g290Op(t, s, `{"op":"relay","enabled":true}`)
	relay, _ := jsonx.AsObject(v.Val("relay"))
	if relay == nil || relay.Val("enabled") != true || relay.Val("state") != "stopped" || !v.Has("lanAddresses") {
		t.Fatalf("relay %s", jsonx.MarshalString(v))
	}
	if code, _ := g290Host(t, s).Val("relayCode").(string); !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).MatchString(code) {
		t.Fatalf("relay code %q", code)
	}
	g290Op(t, s, `{"op":"relay","enabled":false}`)

	// A new port while hosting is Node's stop and start.
	if _, ok := s.teamOrgHost(context.Background(), g287Obj(t, `{"op":"enable","patch":{"enabled":true,"port":1}}`)); ok {
		t.Fatal("port change answered in Go")
	}

	// disable: the listener stops, team_status (not running) goes out.
	*synced = nil
	v = g290Op(t, s, `{"op":"disable"}`)
	st, _ = jsonx.AsObject(v.Val("hostStatus"))
	if st.Val("running") != false || s.TeamHost.Idle() || g290Host(t, s).Val("enabled") != false {
		t.Fatalf("disable %s", jsonx.MarshalString(v))
	}
	f := g288Next(t, c)
	d, _ := jsonx.AsObject(f.Val("data"))
	if f.Val("type") != "team_status" || d.Val("running") != false || d.Has("relay") {
		t.Fatalf("stop frame %s", jsonx.MarshalString(f))
	}
	if len(*synced) != 1 || (*synced)[0].typ != "team_status" {
		t.Fatalf("thread sync %+v", *synced)
	}

	// enable with nothing hosted: Go hosts again on the stored port.
	v = g290Op(t, s, `{"op":"enable","patch":{"enabled":true,"name":"Org"}}`)
	st, _ = jsonx.AsObject(v.Val("hostStatus"))
	if st.Val("running") != true || st.Val("port") != float64(port) || !s.TeamHost.Idle() || !v.Has("relay") {
		t.Fatalf("enable %s", jsonx.MarshalString(v))
	}
	f = g288Next(t, c)
	d, _ = jsonx.AsObject(f.Val("data"))
	if f.Val("type") != "team_status" || d.Val("running") != true {
		t.Fatalf("start frame %s", jsonx.MarshalString(f))
	}

	// A patch key the route never builds goes to Node.
	if _, ok := s.teamOrgHost(context.Background(), g287Obj(t, `{"op":"enable","patch":{"relayCode":"x"}}`)); ok {
		t.Fatal("relayCode answered in Go")
	}
}
