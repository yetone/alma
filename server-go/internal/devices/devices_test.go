package devices

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	_ "github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/embed"

	"github.com/yetone/alma/server-go/internal/router"
)

type testWSClient struct {
	ws   *websocket.Conn
	msgs chan map[string]any
	done chan struct{}
}

func dialTestDevice(t *testing.T, baseWS, id, name string) *testWSClient {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, baseWS+WSPath, nil)
	if err != nil {
		t.Fatalf("dial %s: %v", id, err)
	}
	hello, _ := json.Marshal(map[string]any{
		"type":       "hello",
		"deviceId":   id,
		"name":       name,
		"hostname":   name + ".local",
		"platform":   "darwin",
		"arch":       "arm64",
		"appVersion": "0.4.3201",
	})
	if err := ws.Write(ctx, websocket.MessageText, hello); err != nil {
		t.Fatalf("hello %s: %v", id, err)
	}
	cl := &testWSClient{ws: ws, msgs: make(chan map[string]any, 64), done: make(chan struct{})}
	go func() {
		defer close(cl.done)
		for {
			_, raw, err := ws.Read(context.Background())
			if err != nil {
				return
			}
			var m map[string]any
			if json.Unmarshal(raw, &m) == nil {
				cl.msgs <- m
			}
		}
	}()
	return cl
}

func (c *testWSClient) waitType(t *testing.T, typ string) map[string]any {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case m := <-c.msgs:
			if m["type"] == typ {
				return m
			}
		case <-deadline:
			t.Fatalf("timeout waiting for WS message type %q", typ)
		}
	}
}

func (c *testWSClient) sendJSON(t *testing.T, payload any) {
	t.Helper()
	raw, _ := json.Marshal(payload)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := c.ws.Write(ctx, websocket.MessageText, raw); err != nil {
		t.Fatalf("sendJSON: %v", err)
	}
}

func doJSONReq(t *testing.T, method, url string, body any) (int, map[string]any) {
	t.Helper()
	var r *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		r = bytes.NewReader(raw)
	} else {
		r = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, url, r)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestCrossDeviceControlAndApprovals(t *testing.T) {
	tmp := t.TempDir()
	db, err := sql.Open("sqlite3", filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	resetProfileDir := filepath.Join(tmp, "browser-profile")
	if err := os.MkdirAll(resetProfileDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(resetProfileDir, "Cookies")
	if err := os.WriteFile(sentinel, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	hub := NewHub(Config{
		DB:            func() *sql.DB { return db },
		ServerVersion: "0.4.3201",
		BwrapEnabled:  true,
		DiskPath:      tmp,
		VNCStatus:     func() (bool, bool, bool) { return false, false, true },
		VNCReset: func() (any, error) {
			entries, err := os.ReadDir(resetProfileDir)
			if err != nil {
				return nil, err
			}
			for _, e := range entries {
				if err := os.RemoveAll(filepath.Join(resetProfileDir, e.Name())); err != nil {
					return nil, err
				}
			}
			return map[string]any{"running": false}, nil
		},
		VNCRestart: func(context.Context) (any, error) {
			return map[string]any{"running": true}, nil
		},
	})
	defer hub.Close()

	reg := router.New("")
	Register(reg, hub)
	reg.HandleWS(WSPath, Group, http.HandlerFunc(hub.ServeWS))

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
	defer srv.Close()
	wsBase := "ws" + strings.TrimPrefix(srv.URL, "http")

	hostA := dialTestDevice(t, wsBase, "dev_host_a", "Host A")
	hostA.waitType(t, "state")
	hostB := dialTestDevice(t, wsBase, "dev_host_b", "Host B")
	hostB.waitType(t, "state")
	hostA.waitType(t, "devices_updated")

	// Cross-device rename & policy update to never.
	code, updated := doJSONReq(t, http.MethodPut, srv.URL+"/api/devices/dev_host_b", map[string]any{
		"name":       "Host B Studio",
		"execPolicy": "never",
	})
	if code != 200 || updated["name"] != "Host B Studio" || updated["execPolicy"] != "never" {
		t.Fatalf("update failed: code=%d body=%v", code, updated)
	}
	hostA.waitType(t, "devices_updated")

	// Policy never rejects exec with 403.
	code, denied := doJSONReq(t, http.MethodPost, srv.URL+"/api/devices/exec", map[string]any{
		"device":  "Host B Studio",
		"command": "whoami",
	})
	if code != 403 {
		t.Fatalf("expected 403 for never policy, got %d body=%v", code, denied)
	}

	// Set policy back to ask and test cross-device approval (Host A approves for Host B).
	code, _ = doJSONReq(t, http.MethodPut, srv.URL+"/api/devices/dev_host_b", map[string]any{"execPolicy": "ask"})
	if code != 200 {
		t.Fatalf("expected 200 setting ask, got %d", code)
	}
	execDone := make(chan map[string]any, 1)
	go func() {
		c, out := doJSONReq(t, http.MethodPost, srv.URL+"/api/devices/exec", map[string]any{
			"device":              "dev_host_b",
			"command":             "echo hello-cross-device",
			"requestedBy":         "Host A",
			"requestedByDeviceId": "dev_host_a",
		})
		if c != 200 {
			t.Errorf("expected 200 exec after approval, got %d body=%v", c, out)
		}
		execDone <- out
	}()
	apprMsg := hostA.waitType(t, "approval_requested")
	reqObj := apprMsg["request"].(map[string]any)
	execID := reqObj["execId"].(string)

	code, _ = doJSONReq(t, http.MethodPost, srv.URL+"/api/devices/approvals/"+execID+"/decide", map[string]any{
		"decision":          "allow_once",
		"decidedByDeviceId": "dev_host_a",
	})
	if code != 200 {
		t.Fatalf("approve failed: code=%d", code)
	}
	runMsg := hostB.waitType(t, "exec_run")
	if runMsg["command"] != "echo hello-cross-device" {
		t.Fatalf("unexpected exec_run: %v", runMsg)
	}
	hostB.sendJSON(t, map[string]any{
		"type":     "exec_result",
		"execId":   execID,
		"exitCode": 0,
		"stdout":   "hello-cross-device\n",
	})
	res := <-execDone
	if res["status"] != "completed" || res["stdout"] != "hello-cross-device\n" {
		t.Fatalf("unexpected exec result: %v", res)
	}

	// Test always_allow upgrades policy and subsequent exec skips approval.
	execDone2 := make(chan map[string]any, 1)
	go func() {
		_, out := doJSONReq(t, http.MethodPost, srv.URL+"/api/devices/dev_host_b/exec", map[string]any{
			"command": "uname -a",
		})
		execDone2 <- out
	}()
	appr2 := hostA.waitType(t, "approval_requested")["request"].(map[string]any)
	execID2 := appr2["execId"].(string)
	code, _ = doJSONReq(t, http.MethodPost, srv.URL+"/api/devices/approvals/"+execID2+"/decide", map[string]any{
		"decision":          "always_allow",
		"decidedByDeviceId": "dev_host_a",
	})
	if code != 200 {
		t.Fatalf("always_allow failed: %d", code)
	}
	hostB.waitType(t, "exec_run")
	hostB.sendJSON(t, map[string]any{"type": "exec_result", "execId": execID2, "exitCode": 0, "stdout": "Darwin\n"})
	<-execDone2

	dev128, err := hub.GetDevice("dev_host_b")
	if err != nil || dev128.ExecPolicy != PolicyAlways {
		t.Fatalf("expected policy always after always_allow, got %+v err=%v", dev128, err)
	}

	// Direct execution under always policy succeeds without approval.
	execDone3 := make(chan map[string]any, 1)
	go func() {
		_, out := doJSONReq(t, http.MethodPost, srv.URL+"/api/devices/dev_host_b/exec", map[string]any{
			"command": "pwd",
		})
		execDone3 <- out
	}()
	run3 := hostB.waitType(t, "exec_run")
	hostB.sendJSON(t, map[string]any{"type": "exec_result", "execId": run3["execId"], "exitCode": 0, "stdout": "/Users/test\n"})
	res3 := <-execDone3
	if res3["status"] != "completed" || res3["stdout"] != "/Users/test\n" {
		t.Fatalf("unexpected direct exec result: %v", res3)
	}

	// Online delete returns 409; after disconnect returns 200.
	if code, _ = doJSONReq(t, http.MethodDelete, srv.URL+"/api/devices/dev_host_b", nil); code != 409 {
		t.Fatalf("expected 409 deleting online device, got %d", code)
	}
	_ = hostB.ws.Close(websocket.StatusNormalClosure, "bye")
	<-hostB.done
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		d, _ := hub.GetDevice("dev_host_b")
		if d != nil && !d.Online {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if code, _ = doJSONReq(t, http.MethodDelete, srv.URL+"/api/devices/dev_host_b", nil); code != 200 {
		t.Fatalf("expected 200 deleting offline device, got %d", code)
	}

	// Test computer status and reset-browser.
	code, cst := doJSONReq(t, http.MethodGet, srv.URL+"/api/computer/status", nil)
	if code != 200 || cst["serverVersion"] != "0.4.3201" || cst["bwrapEnabled"] != true {
		t.Fatalf("unexpected computer status: code=%d body=%v", code, cst)
	}
	code, rst := doJSONReq(t, http.MethodPost, srv.URL+"/api/computer/reset-browser", nil)
	if code != 200 || rst["ok"] != true {
		t.Fatalf("reset-browser failed: code=%d body=%v", code, rst)
	}
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatalf("expected sentinel removed by reset-browser, err=%v", err)
	}

	_ = hostA.ws.Close(websocket.StatusNormalClosure, "bye")
}

func TestAccountScopedDeviceIsolation(t *testing.T) {
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "iso.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	hub := NewHub(Config{DB: func() *sql.DB { return db }})
	defer hub.Close()

	if err := hub.upsertConnectedDevice("dev_a", "acc_a", "Mac A", "a.local", "darwin", "arm64", "0.4.3203"); err != nil {
		t.Fatal(err)
	}
	if err := hub.upsertConnectedDevice("dev_b", "acc_b", "Mac B", "b.local", "darwin", "arm64", "0.4.3203"); err != nil {
		t.Fatal(err)
	}

	devsA, err := hub.ListDevicesForAccount("acc_a")
	if err != nil || len(devsA) != 1 || devsA[0].ID != "dev_a" {
		t.Fatalf("expected only dev_a for acc_a, got %+v err=%v", devsA, err)
	}
	if _, err := hub.UpdateDeviceForAccount("acc_a", "dev_b", nil, nil, nil); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound updating dev_b from acc_a, got %v", err)
	}
	if err := hub.DeleteDeviceForAccount("acc_a", "dev_b"); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound deleting dev_b from acc_a, got %v", err)
	}
	if _, err := hub.ExecForAccount(context.Background(), "acc_a", ExecRequest{Device: "dev_b", Command: "whoami"}); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound executing on dev_b from acc_a, got %v", err)
	}
	// Internal loopback (accountID=="") sees both devices.
	all, _ := hub.ListDevicesForAccount("")
	if len(all) != 2 {
		t.Fatalf("expected 2 devices for internal call, got %d", len(all))
	}
}
func TestPerAccountEgressProxyIsolation(t *testing.T) {
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "egress.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	hub := NewHub(Config{DB: func() *sql.DB { return db }, ServerVersion: "0.4.3204"})
	hub.allowPrivateForTest = true
	defer hub.Close()

	proxyA, err := hub.EnsureAccountEgressProxy("acc_a")
	if err != nil || proxyA == "" {
		t.Fatalf("proxyA failed: %v %q", err, proxyA)
	}
	proxyB, err := hub.EnsureAccountEgressProxy("acc_b")
	if err != nil || proxyB == "" {
		t.Fatalf("proxyB failed: %v %q", err, proxyB)
	}
	if proxyA == proxyB {
		t.Fatalf("expected distinct loopback proxies per account, both=%q", proxyA)
	}
	if hub.activeEgressSessionForAccount("acc_a") != nil || hub.activeEgressSessionForAccount("acc_b") != nil {
		t.Fatal("expected nil egress sessions initially")
	}
}
