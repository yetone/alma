package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func TestPixAuthLoginAndMultiAccountUI(t *testing.T) {
	fxWithLang(t, "zh")
	acctFile := filepath.Join(t.TempDir(), "accounts.json")
	t.Setenv("PIX_ACCOUNTS_PATH", acctFile)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/auth/config":
			_ = json.NewEncoder(w).Encode(api.PixAuthConfig{Enabled: true, RequireLogin: true, SMTPConfigured: true, FromEmail: "member@example.com", AllowlistCount: 3})
		case r.Method == "POST" && r.URL.Path == "/api/auth/send-code":
			_ = json.NewEncoder(w).Encode(api.PixSendCodeResp{OK: true, CooldownSec: 60, ExpiresInSec: 600})
		case r.Method == "POST" && r.URL.Path == "/api/auth/verify-code":
			_ = json.NewEncoder(w).Encode(api.PixVerifyCodeResp{
				Token:   "pix_test_token_123456",
				Account: api.PixAccount{ID: "acc_1", Email: "member@example.com", DisplayName: "Alice", Role: "member"},
			})
		case r.Method == "GET" && r.URL.Path == "/api/auth/me":
			if r.Header.Get("X-Pix-Session") != "pix_test_token_123456" {
				w.WriteHeader(401)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "unauthorized"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"account": api.PixAccount{ID: "acc_1", Email: "member@example.com", DisplayName: "Alice", Role: "member"}})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{})
		}
	}))
	defer srv.Close()

	a := New()
	a.SetEasyTierMode(true)
	a.client = api.NewClient(srv.URL)
	a.connected = true
	a.pixUI.auth.cfgLoaded = true
	a.pixUI.auth.cfg = api.PixAuthConfig{Enabled: true, RequireLogin: true, SMTPConfigured: true}
	a.pixUI.auth.loginRequired = true
	a.pixUI.auth.step = "email"
	a.pixUI.auth.emailDraft = "member@example.com"

	// Login overlay renders Step 1 cleanly.
	tt := ui.NewTester(func(c *ui.Context) {
		a.pixAuthOverlay(c, a.palette(c))
	}, 900, 700)
	tt.Frame()
	for _, want := range []string{"登录 Pix", "使用白名单邮箱接收 6 位一次性验证码", "发送验证码"} {
		if !tt.HasText(want) {
			t.Fatalf("login overlay missing %q; texts=%v", want, tt.Texts())
		}
	}

	// Verify API + WSURL token injection.
	if _, err := a.client.PixAuthSendCode(context.Background(), "member@example.com"); err != nil {
		t.Fatal(err)
	}
	vresp, err := a.client.PixAuthVerifyCode(context.Background(), "member@example.com", "123456", "Work Mac")
	if err != nil || vresp.Token != "pix_test_token_123456" {
		t.Fatalf("verify failed: %+v err=%v", vresp, err)
	}
	a.pixApplySessionToken(a.client, vresp.Token)
	if !strings.Contains(a.client.WSURL("/ws/threads"), "pix_session=pix_test_token_123456") {
		t.Fatalf("expected WSURL to carry pix_session, got %q", a.client.WSURL("/ws/threads"))
	}
	if _, err := a.client.PixAuthMe(context.Background()); err != nil {
		t.Fatalf("PixAuthMe with session token failed: %v", err)
	}

	// Multi-account General card renders active + saved account + Add account.
	a.pixUI.auth.loginRequired = false
	a.pixUI.auth.account = &vresp.Account
	a.pixUI.auth.activeEmail = vresp.Account.Email
	a.pixUI.auth.saved = []pixSavedAccount{
		{Email: "member@example.com", DisplayName: "Alice", Token: vresp.Token},
		{Email: "admin@example.com", DisplayName: "Admin", Token: "pix_tok_2"},
	}
	a.pixPersistAuthStateLocked()
	if info, err := os.Stat(acctFile); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected accounts.json mode 0600, got info=%v err=%v", info, err)
	}

	ttGen := ui.NewTester(func(c *ui.Context) {
		ui.Scroll(c.Key("test-gen")).Fill().Padding(16).Children(func() {
			a.settingsGeneralPix(c, a.palette(c))
		})
	}, 900, 900)
	ttGen.Frame()
	for _, want := range []string{"账号", "桌面端支持多账号", "当前使用", "member@example.com", "退出登录", "admin@example.com", "切换", "移除", "添加账号"} {
		if !ttGen.HasText(want) {
			t.Fatalf("general settings account card missing %q; texts=%v", want, ttGen.Texts())
		}
	}

	// Account popover renders Switch account + Logout.
	a.pixUI.accountMenuOpen = true
	ttPop := ui.NewTester(func(c *ui.Context) {
		a.pixAccountPopover(c, a.palette(c))
	}, 600, 600)
	ttPop.Frame()
	for _, want := range []string{"member@example.com", "切换账号", "退出登录"} {
		if !ttPop.HasText(want) {
			t.Fatalf("account popover missing %q; texts=%v", want, ttPop.Texts())
		}
	}

	// Role badges, member read-only plugins UI, and session cache reset.
	a.pixUI.auth.account.Role = "member"
	if a.pixIsAdmin() {
		t.Fatal("expected member not to be admin")
	}
	ttMemGen := ui.NewTester(func(c *ui.Context) {
		ui.Scroll(c.Key("test-gen-mem")).Fill().Padding(16).Children(func() {
			a.settingsGeneralPix(c, a.palette(c))
		})
	}, 900, 900)
	ttMemGen.Frame()
	if !ttMemGen.HasText("成员") {
		t.Fatalf("expected member role badge in settings, texts=%v", ttMemGen.Texts())
	}
	ttMemPl := ui.NewTester(func(c *ui.Context) {
		ui.Scroll(c.Key("test-pl-mem")).Fill().Padding(16).Children(func() {
			a.settingsPlugins(c, a.palette(c))
		})
	}, 900, 700)
	ttMemPl.Frame()
	if !ttMemPl.HasText("仅管理员可安装、卸载或修改插件；当前账号可直接使用已启用插件。") {
		t.Fatalf("expected read-only banner for member plugins, texts=%v", ttMemPl.Texts())
	}
	if ttMemPl.HasText("Install plugin") || ttMemPl.HasText("Create with AI") {
		t.Fatalf("member must not see plugin install/create actions, texts=%v", ttMemPl.Texts())
	}

	a.pixUI.auth.account.Role = "admin"
	if !a.pixIsAdmin() {
		t.Fatal("expected admin role to return true")
	}
	a.threads = []api.Thread{{ID: "th_old"}}
	a.bots.loaded = true
	a.pixUI.devices.loaded = true
	a.pixResetSessionCachesLocked()
	if len(a.threads) != 0 || a.bots.loaded || a.pixUI.devices.loaded {
		t.Fatal("expected session caches cleared on reset")
	}
}
