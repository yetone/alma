package herdr

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestRemoteLocalEndpoint(t *testing.T) {
	guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws/herdr" {
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer c.CloseNow()
			c.Write(r.Context(), websocket.MessageText, []byte("ready"))
			return
		}
		io.WriteString(w, r.RequestURI)
	}))
	defer guest.Close()
	m := NewRemoteHosts(RemoteHostsConfig{})
	defer m.Close()
	host := RemoteHost{ID: "1234567890abcdef", Label: "Linux"}
	remove := m.RegisterLocalEndpoint(host, guest.Listener.Addr().(*net.TCPAddr).Port)
	token, _, hosts, err := m.Info()
	if err != nil || len(hosts) != 1 || hosts[0] != host {
		t.Fatal(hosts, err)
	}
	reg := NewRegistry("http://127.0.0.1:1", m, nil)
	defer reg.Close()
	reg.Refresh()
	if st := reg.State(); len(st.Hosts) != 2 || st.Hosts[0].ID != LocalHostID || !st.Hosts[1].Remote || st.Hosts[1].ID != host.ID {
		t.Fatal(st)
	}
	reg.Select(host.ID)
	route := token + "/" + host.ID
	for _, tc := range []struct {
		prefix, path string
		code         int
	}{
		{ChatPrefix, "/api/settings", 200},
		{RemotePrefix, "/api/herdr/agents?q=x%20y", 200},
		{RemotePrefix, "/api/settings", 404},
		{ChatPrefix, "/api/herdr/%2e%2e/settings", 404},
	} {
		res, err := http.Get(m.Base() + tc.prefix + route + tc.path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != tc.code || tc.code == 200 && string(body) != tc.path {
			t.Fatalf("%s: %d %s", tc.path, res.StatusCode, body)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, strings.Replace(m.Base(), "http", "ws", 1)+RemotePrefix+route+"/ws/herdr", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if _, msg, err := c.Read(ctx); err != nil || string(msg) != "ready" {
		t.Fatal(string(msg), err)
	}
	remove()
	reg.Refresh()
	if st := reg.State(); len(st.Hosts) != 1 || st.Selected != LocalHostID {
		t.Fatal(st)
	}
	if _, _, hosts, _ := m.Info(); len(hosts) != 0 {
		t.Fatal("local endpoint still registered")
	}
}
