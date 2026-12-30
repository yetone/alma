package app

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

func TestWSLNames(t *testing.T) {
	s := "\ufeffUbuntu\r\ndocker-desktop\r\nUbuntu\r\nMy Linux\n"
	var wide []byte
	for _, c := range utf16.Encode([]rune(s)) {
		wide = append(wide, byte(c), byte(c>>8))
	}
	for _, raw := range [][]byte{wide, []byte(s)} {
		if got := wslNames(raw); !slices.Equal(got, []string{"Ubuntu", "My Linux"}) {
			t.Fatal(got)
		}
	}
}

func TestWSLHostManagement(t *testing.T) {
	paired := herdr.Host{ID: hoHostID("paired:test"), Remote: true}
	guest := herdr.Host{ID: hoHostID("wsl:test"), Remote: true}
	if !hdmCanManage(paired) || hdmCanManage(herdr.Host{ID: herdr.LocalHostID}) {
		t.Fatal("only paired computers should be manageable")
	}
	remove := hdmRemote().RegisterLocalEndpoint(herdr.RemoteHost{ID: guest.ID}, 12345)
	defer remove()
	if !hdmCanManage(paired) || hdmCanManage(guest) {
		t.Fatal("registering a local endpoint changed the manageable computers")
	}
}

func TestWSLHostLive(t *testing.T) {
	d := os.Getenv("ALMA_TEST_WSL_DISTRO")
	if d == "" {
		t.Skip("set ALMA_TEST_WSL_DISTRO to install and run a Linux Alma host")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m := hdmRemote()
	id := hoHostID("wsl:test")
	err := runWSLHost(ctx, d, func(port int) func() {
		defer cancel()
		remove := m.RegisterLocalEndpoint(herdr.RemoteHost{ID: id, Label: d}, port)
		token, _, _, _ := m.Info()
		for _, path := range []string{"/api/health", "/api/settings", "/api/herdr/agents"} {
			prefix := herdr.ChatPrefix
			if path == "/api/herdr/agents" {
				prefix = herdr.RemotePrefix
			}
			client := http.Client{Timeout: 15 * time.Second}
			res, err := client.Get(m.Base() + prefix + token + "/" + id + path)
			if err != nil {
				t.Error(err)
				continue
			}
			var result struct {
				Installed []string
				DataDir   string
			}
			err = json.NewDecoder(res.Body).Decode(&result)
			res.Body.Close()
			if res.StatusCode != 200 || err != nil {
				t.Errorf("%s: %s, %v", path, res.Status, err)
			}
			if path == "/api/health" && !strings.HasSuffix(result.DataDir, "/data") {
				t.Errorf("expected Linux data directory, got %q", result.DataDir)
			}
			if path == "/api/herdr/agents" {
				for _, agent := range strings.Fields(os.Getenv("ALMA_TEST_WSL_AGENTS")) {
					if !slices.Contains(result.Installed, agent) {
						t.Errorf("expected %s in %v", agent, result.Installed)
					}
				}
			}
			t.Log(path, res.Status, result)
		}
		// Exercise the same network tunnel used by browser tabs and localhost previews.
		tr := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return hoNetDial(ctx, rcNetOpen(id), addr)
		}}
		defer tr.CloseIdleConnections()
		client := http.Client{Transport: tr, Timeout: 10 * time.Second}
		res, err := client.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/api/health")
		if err != nil {
			t.Error(err)
		} else {
			res.Body.Close()
			if res.StatusCode != 200 {
				t.Error(res.Status)
			}
			t.Log("browser tunnel", res.Status)
		}
		return remove
	})
	if err != nil {
		t.Fatal(err)
	}
}
