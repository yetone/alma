package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func TestPixDevicesSettingsAndApprovalUI(t *testing.T) {
	fxWithLang(t, "zh")
	var mu sync.Mutex
	var lastDecision string
	var lastUpdateBody string
	resetCalled := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "PUT" && r.URL.Path == "/api/devices/dev_studio":
			buf := make([]byte, 1024)
			n, _ := r.Body.Read(buf)
			mu.Lock()
			lastUpdateBody = string(buf[:n])
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.PixDevice{
				ID: "dev_studio", Name: "Studio Mac", Platform: "darwin", Arch: "arm64", ExecPolicy: "always", Online: true,
			})
		case r.Method == "POST" && r.URL.Path == "/api/devices/approvals/exec_1/decide":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			lastDecision, _ = body["decision"].(string)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.PixDeviceExecLog{ID: "exec_1", DeviceID: "dev_studio", DeviceName: "Studio Mac", Status: "approved", Command: "ls"})
		case r.Method == "POST" && r.URL.Path == "/api/computer/reset-browser":
			resetCalled = true
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "vnc": map[string]any{"running": false}})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{})
		}
	}))
	defer srv.Close()

	a := New()
	a.SetEasyTierMode(true)
	a.client = api.NewClient(srv.URL)
	a.connected = true
	a.pixUI.devices.localID = "dev_work"
	a.pixUI.devices.localName = "Work Mac"
	a.pixUI.devices.wsConnected = true
	a.pixUI.devices.loaded = true
	a.pixUI.devices.computerLoaded = true
	a.pixUI.devices.computer = api.PixComputerStatus{
		Hostname:       "alma-server",
		OS:             "linux",
		Arch:           "arm64",
		UptimeSec:      3700,
		DiskFreeBytes:  120 * 1024 * 1024 * 1024,
		DiskTotalBytes: 500 * 1024 * 1024 * 1024,
		BwrapEnabled:   true,
		VNCAvailable:   true,
		OnlineDevices:  2,
		TotalDevices:   2,
		RoutingDeviceID:    "dev_work",
		RoutingDeviceName:  "Work Mac",
		EgressBlockedCount: 3,
	}
	a.pixUI.devices.list = []api.PixDevice{
		{ID: "dev_work", Name: "Work Mac", Platform: "darwin", Arch: "arm64", AppVersion: "0.4.3201", ExecPolicy: "ask", RouteTraffic: true, EgressConnected: true, Online: true},
		{ID: "dev_studio", Name: "Studio Mac", Platform: "darwin", Arch: "arm64", AppVersion: "0.4.3201", ExecPolicy: "ask", Online: true},
	}

	tt := ui.NewTester(func(c *ui.Context) {
		p := a.palette(c)
		ui.Scroll(c.Key("test-comp-scroll")).Fill().Padding(16).Children(func() {
			a.settingsComputerPix(c, p)
		})
	}, 900, 920)
	tt.Frame()
	for _, want := range []string{"你的电脑", "Bot 的电脑", "在此电脑上运行命令", "通过此电脑路由流量", "路由中", "已拦截 3 个内网/VPN 地址", "Work Mac", "Studio Mac", "管理设备（2）", "出口路由", "设为出口", "重置浏览器环境"} {
		if !tt.HasText(want) {
			t.Fatalf("settingsComputerPix missing %q; texts=%v", want, tt.Texts())
		}
	}

	alwaysBtns := tt.FindAll("始终允许")
	if len(alwaysBtns) < 3 {
		t.Fatalf("expected 3 始终允许 buttons (self card + 2 device rows), got %d", len(alwaysBtns))
	}
	if _, err := a.client.PixDeviceUpdate(context.Background(), "dev_studio", nil, ptr("always")); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	ub := lastUpdateBody
	mu.Unlock()
	if !strings.Contains(ub, `"always"`) {
		t.Fatalf("expected policy always update body, got %q", ub)
	}

	tt.Click("重置浏览器环境")
	tt.Frame()
	if !tt.HasText("确认重置") {
		t.Fatalf("expected 确认重置 after first click")
	}
	_, _ = a.client.PixComputerResetBrowser(context.Background())
	if !resetCalled {
		t.Fatalf("expected reset-browser API called")
	}

	a.pixUI.devices.pending = []api.PixDeviceApproval{
		{ExecID: "exec_1", DeviceID: "dev_studio", DeviceName: "Studio Mac", Command: "ls -la ~/Projects", RequestedBy: "Pix", ExpiresAt: time.Now().Add(95 * time.Second).UnixMilli()},
	}
	// When no modal covers composer: inline card shows and overlay stays hidden.
	ttInline := ui.NewTester(func(c *ui.Context) {
		p := a.palette(c)
		a.pixInlineApprovalCard(c, p)
		a.pixDeviceApprovalOverlay(c, p)
	}, 900, 600)
	ttInline.Frame()
	for _, want := range []string{"Pix 请求在「Studio Mac」上运行命令", "ls -la ~/Projects", "仅此次允许", "始终允许此设备", "拒绝", "管理规则"} {
		if !ttInline.HasText(want) {
			t.Fatalf("inline approval card missing %q; texts=%v", want, ttInline.Texts())
		}
	}
	if a.pixModalCoversComposer() {
		t.Fatalf("expected pixModalCoversComposer false when no modal open")
	}
	// When a modal covers composer: floating overlay renders.
	a.pixUI.appsOpen = true
	ttAppr := ui.NewTester(func(c *ui.Context) {
		p := a.palette(c)
		a.pixDeviceApprovalOverlay(c, p)
	}, 900, 600)
	ttAppr.Frame()
	for _, want := range []string{"Pix 请求在「Studio Mac」上运行命令", "ls -la ~/Projects", "仅此次允许", "始终允许此设备", "拒绝"} {
		if !ttAppr.HasText(want) {
			t.Fatalf("approval overlay missing %q; texts=%v", want, ttAppr.Texts())
		}
	}
	a.pixUI.appsOpen = false

	// Test docked right-hand Computer Preview <-> expanded modal switch.
	a.pixOpenVNC()
	if !a.pixUI.vnc.open || !a.pixUI.vnc.docked {
		t.Fatalf("expected pixOpenVNC to open docked panel")
	}
	ttSide := ui.NewTester(func(c *ui.Context) {
		p := a.palette(c)
		ui.Row(c).Fill().Children(func() {
			a.pixComputerSidePanel(c, p)
		})
	}, 1280, 800)
	ttSide.Frame()
	for _, want := range []string{"Bot 的电脑", "放大", "实时浏览器预览", "出口：经「Work Mac」路由"} {
		if !ttSide.HasText(want) {
			t.Fatalf("docked side panel missing %q; texts=%v", want, ttSide.Texts())
		}
	}
	ttSide.Click("放大")
	ttSide.Frame()
	if a.pixUI.vnc.docked {
		t.Fatalf("expected docked=false after clicking 放大")
	}
	ttModal := ui.NewTester(func(c *ui.Context) {
		p := a.palette(c)
		a.pixVNCModal(c, p)
	}, 1280, 800)
	ttModal.Frame()
	if !ttModal.HasText("停靠右侧") {
		t.Fatalf("expected 停靠右侧 in expanded VNC modal; texts=%v", ttModal.Texts())
	}
	ttModal.Click("停靠右侧")
	ttModal.Frame()
	if !a.pixUI.vnc.docked {
		t.Fatalf("expected docked=true after clicking 停靠右侧")
	}
	a.pixCloseVNC()
	_, _ = a.client.PixDeviceDecideApproval(context.Background(), "exec_1", "allow_once", "dev_work")
	mu.Lock()
	dec := lastDecision
	mu.Unlock()
	if dec != "allow_once" {
		t.Fatalf("expected allow_once decision, got %q", dec)
	}

	a.pixOpenManageOrg()
	ttOrg := ui.NewTester(func(c *ui.Context) {
		p := a.palette(c)
		a.pixManageOrgModal(c, p)
	}, 960, 720)
	ttOrg.Frame()
	if !ttOrg.HasText("管理分类与群聊") {
		t.Fatalf("expected 管理分类与群聊 modal title")
	}
}
