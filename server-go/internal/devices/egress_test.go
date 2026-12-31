package devices

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"database/sql"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/alma/server-go/internal/router"
)

func startFakeDesktopEgress(t *testing.T, wsURL string) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ws, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		cancel()
		t.Fatalf("dial egress ws: %v", err)
	}
	ws.SetReadLimit(4 << 20)
	var writeMu sync.Mutex
	send := func(typ byte, id uint32, payload []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, wc := context.WithTimeout(ctx, 5*time.Second)
		defer wc()
		return ws.Write(wctx, websocket.MessageBinary, encodeEgressFrame(typ, id, payload))
	}
	var mu sync.Mutex
	conns := map[uint32]net.Conn{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			mu.Lock()
			for _, c := range conns {
				_ = c.Close()
			}
			mu.Unlock()
			_ = ws.Close(websocket.StatusNormalClosure, "")
		}()
		for {
			mt, raw, rerr := ws.Read(ctx)
			if rerr != nil {
				return
			}
			if mt != websocket.MessageBinary {
				continue
			}
			typ, id, payload, ok := decodeEgressFrame(raw)
			if !ok {
				continue
			}
			switch typ {
			case egressFrameOpen:
				target := string(payload)
				go func() {
					c, derr := net.DialTimeout("tcp", target, 5*time.Second)
					if derr != nil {
						_ = send(egressFrameOpenErr, id, []byte(derr.Error()))
						return
					}
					mu.Lock()
					conns[id] = c
					mu.Unlock()
					_ = send(egressFrameOpenOK, id, nil)
					buf := make([]byte, 16*1024)
					for {
						n, err := c.Read(buf)
						if n > 0 {
							_ = send(egressFrameData, id, buf[:n])
						}
						if err != nil {
							mu.Lock()
							delete(conns, id)
							mu.Unlock()
							_ = c.Close()
							_ = send(egressFrameClose, id, nil)
							return
						}
					}
				}()
			case egressFrameData:
				mu.Lock()
				c := conns[id]
				mu.Unlock()
				if c != nil {
					_, _ = c.Write(payload)
				}
			case egressFrameClose:
				mu.Lock()
				c := conns[id]
				delete(conns, id)
				mu.Unlock()
				if c != nil {
					_ = c.Close()
				}
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

func newEgressTestServer(t *testing.T) (*Hub, *httptest.Server, string) {
	t.Helper()
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "egress.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	hub := NewHub(Config{DB: func() *sql.DB { return db }, ServerVersion: "0.4.3202"})
	t.Cleanup(hub.Close)
	if err := hub.StartEgressProxy("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	reg := router.New("")
	Register(reg, hub)
	reg.HandleWS(WSPath, Group, http.HandlerFunc(hub.ServeWS))
	reg.HandleWS(EgressWSPath, Group, http.HandlerFunc(hub.ServeEgressWS))
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if ws := reg.LookupWS(r); ws != nil {
			ws.Handler.ServeHTTP(w, r)
			return
		}
		rt := reg.Lookup(r)
		if rt == nil {
			http.NotFound(w, r)
			return
		}
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(r.Body)
		_ = rt.Handler(w, r, buf.Bytes(), true)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return hub, srv, "ws" + strings.TrimPrefix(srv.URL, "http")
}

func TestEgressProxyHTTPAndHTTPSConnectTunnel(t *testing.T) {
	hub, srv, wsBase := newEgressTestServer(t)
	hub.allowPrivateForTest = true

	devA := dialTestDevice(t, wsBase, "dev_a", "Mac A")
	devA.waitType(t, "state")
	defer devA.ws.Close(websocket.StatusNormalClosure, "")

	upHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("http-via-egress"))
	}))
	defer upHTTP.Close()

	upTLS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("https-via-egress"))
	}))
	defer upTLS.Close()

	on := true
	if _, err := hub.UpdateDevice("dev_a", nil, nil, &on); err != nil {
		t.Fatal(err)
	}
	stopEgress := startFakeDesktopEgress(t, wsBase+EgressWSPath+"?deviceId=dev_a")
	defer stopEgress()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if hub.activeEgressSession() != nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if hub.activeEgressSession() == nil {
		t.Fatal("egress session did not register")
	}

	proxyURL, _ := url.Parse("http://" + hub.EgressProxyAddr())
	cl := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
		Timeout: 5 * time.Second,
	}
	resp, err := cl.Get(upHTTP.URL)
	if err != nil {
		t.Fatalf("http via egress: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "http-via-egress" {
		t.Fatalf("bad http response: %d %q", resp.StatusCode, string(body))
	}

	resp, err = cl.Get(upTLS.URL)
	if err != nil {
		t.Fatalf("https via egress: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "https-via-egress" {
		t.Fatalf("bad https response: %d %q", resp.StatusCode, string(body))
	}
	_ = srv
}

func TestEgressProxyBlocksPrivateAndCounts(t *testing.T) {
	hub, _, wsBase := newEgressTestServer(t)
	devA := dialTestDevice(t, wsBase, "dev_a", "Mac A")
	devA.waitType(t, "state")
	defer devA.ws.Close(websocket.StatusNormalClosure, "")

	on := true
	if _, err := hub.UpdateDevice("dev_a", nil, nil, &on); err != nil {
		t.Fatal(err)
	}
	stopEgress := startFakeDesktopEgress(t, wsBase+EgressWSPath+"?deviceId=dev_a")
	defer stopEgress()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if hub.activeEgressSession() != nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	proxyURL, _ := url.Parse("http://" + hub.EgressProxyAddr())
	cl := &http.Client{
		Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
		Timeout:   5 * time.Second,
	}
	for _, target := range []string{"http://127.0.0.1:9999/", "http://192.168.1.1/", "http://100.64.0.1/"} {
		resp, err := cl.Get(target)
		if err != nil {
			t.Fatalf("expected 403 for %s, got err=%v", target, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for %s, got %d", target, resp.StatusCode)
		}
	}

	// CONNECT to 10.0.0.1:443 must also return 403.
	conn, err := net.DialTimeout("tcp", hub.EgressProxyAddr(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = conn.Write([]byte("CONNECT 10.0.0.1:443 HTTP/1.1\r\nHost: 10.0.0.1:443\r\n\r\n"))
	line, _ := bufio.NewReader(conn).ReadString('\n')
	_ = conn.Close()
	if !strings.Contains(line, "403") {
		t.Fatalf("expected 403 for CONNECT 10.0.0.1:443, got %q", line)
	}
	if st := hub.ComputerStatus(); st.EgressBlockedCount < 4 {
		t.Fatalf("expected EgressBlockedCount >= 4, got %d", st.EgressBlockedCount)
	}
}

func TestEgressSingleActiveRouterAndDirectPassthrough(t *testing.T) {
	hub, srv, wsBase := newEgressTestServer(t)
	devA := dialTestDevice(t, wsBase, "dev_a", "Mac A")
	devA.waitType(t, "state")
	defer devA.ws.Close(websocket.StatusNormalClosure, "")
	devB := dialTestDevice(t, wsBase, "dev_b", "Mac B")
	devB.waitType(t, "state")
	defer devB.ws.Close(websocket.StatusNormalClosure, "")

	code, body := doJSONReq(t, http.MethodPut, srv.URL+"/api/devices/dev_a", map[string]any{"routeTraffic": true})
	if code != 200 || body["routeTraffic"] != true {
		t.Fatalf("enable A failed: %d %v", code, body)
	}
	code, body = doJSONReq(t, http.MethodPut, srv.URL+"/api/devices/dev_b", map[string]any{"routeTraffic": true})
	if code != 200 || body["routeTraffic"] != true {
		t.Fatalf("enable B failed: %d %v", code, body)
	}
	a, _ := hub.GetDevice("dev_a")
	b, _ := hub.GetDevice("dev_b")
	if a.RouteTraffic || !b.RouteTraffic {
		t.Fatalf("expected only B routing: a=%v b=%v", a.RouteTraffic, b.RouteTraffic)
	}

	off := false
	_, _ = hub.UpdateDevice("dev_b", nil, nil, &off)
	upHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("direct-ok"))
	}))
	defer upHTTP.Close()
	proxyURL, _ := url.Parse("http://" + hub.EgressProxyAddr())
	cl := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}, Timeout: 5 * time.Second}
	resp, err := cl.Get(upHTTP.URL)
	if err != nil {
		t.Fatalf("direct passthrough failed: %v", err)
	}
	data, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || string(data) != "direct-ok" {
		t.Fatalf("unexpected direct body: %d %q", resp.StatusCode, string(data))
	}
}
