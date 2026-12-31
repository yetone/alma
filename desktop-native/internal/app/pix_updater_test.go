package app

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/easytier"
	"github.com/yetone/alma/desktop-native/internal/nupdate"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func resetPixUpdaterTestState(t *testing.T) {
	t.Helper()
	prevMode := pixUpdMode.Load()
	pixUpdMu.Lock()
	prevSrv, prevCfg, prevApp := pixUpdServerBase, pixUpdConfigURL, pixUpdAppConfigURL
	pixUpdServerBase, pixUpdConfigURL, pixUpdAppConfigURL = "", "", ""
	pixUpdMu.Unlock()
	prevEnabled, prevUpd := aboutUpdatesEnabled, aboutUpd
	t.Cleanup(func() {
		pixUpdMode.Store(prevMode)
		pixUpdMu.Lock()
		pixUpdServerBase, pixUpdConfigURL, pixUpdAppConfigURL = prevSrv, prevCfg, prevApp
		pixUpdMu.Unlock()
		aboutUpdatesEnabled, aboutUpd = prevEnabled, prevUpd
	})
}

func TestPixUpdaterURLPrecedenceAndIsolation(t *testing.T) {
	resetPixUpdaterTestState(t)
	t.Setenv("PIX_UPDATE_URL", "")
	t.Setenv("ALMA_UPDATE_URL", "")

	if got := pixNormalizeFeedURL("auto"); got != "" {
		t.Fatalf("expected auto normalized to empty, got %q", got)
	}
	if got := pixNormalizeFeedURL(nupdate.DefaultURL); got != "" {
		t.Fatalf("expected upstream DefaultURL refused, got %q", got)
	}
	if got := pixNormalizeFeedURL("https://updates.alma.now"); got != "" {
		t.Fatalf("expected upstream DefaultURL without slash refused, got %q", got)
	}
	if got := pixResolveUpdateURL(); got != "" {
		t.Fatalf("expected empty URL before connection, got %q", got)
	}
	if got := pixUpdaterSourceLabel(); !strings.Contains(got, "待连接") {
		t.Fatalf("expected pending label, got %q", got)
	}

	pixUpdaterSetServerURL("http://127.0.0.1:45678")
	if got := pixResolveUpdateURL(); got != "http://127.0.0.1:45678/api/pix-updates/" {
		t.Fatalf("expected server feed URL, got %q", got)
	}
	if got := pixUpdaterSourceLabel(); !strings.Contains(got, "自动") {
		t.Fatalf("expected auto connected label, got %q", got)
	}

	pixUpdMu.Lock()
	pixUpdAppConfigURL = "https://app.example/updates/"
	pixUpdMu.Unlock()
	if got := pixResolveUpdateURL(); got != "https://app.example/updates/" {
		t.Fatalf("expected app-update.yml URL over server fallback, got %q", got)
	}

	pixUpdaterSetConfigURL("https://cfg.example/updates")
	if got := pixResolveUpdateURL(); got != "https://cfg.example/updates/" {
		t.Fatalf("expected client.json updateUrl over app-update.yml, got %q", got)
	}

	t.Setenv("ALMA_UPDATE_URL", "https://alma-env.example/updates")
	if got := pixResolveUpdateURL(); got != "https://alma-env.example/updates/" {
		t.Fatalf("expected ALMA_UPDATE_URL over client.json, got %q", got)
	}

	t.Setenv("PIX_UPDATE_URL", "https://pix-env.example/updates")
	if got := pixResolveUpdateURL(); got != "https://pix-env.example/updates/" {
		t.Fatalf("expected PIX_UPDATE_URL highest precedence, got %q", got)
	}
}

func TestPixUpdaterCheckFlow(t *testing.T) {
	resetPixUpdaterTestState(t)
	sum := sha512.Sum512([]byte("dummy-zip-payload"))
	sumB64 := base64.StdEncoding.EncodeToString(sum[:])
	var body string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/pix-updates/pix-mac.yml" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(status)
		if status == http.StatusOK {
			_, _ = w.Write([]byte(body))
		}
	}))
	defer srv.Close()

	u := &nupdate.Updater{
		Config: &nupdate.Config{
			Channel: pixUpdateChannel,
			Product: pixUpdateProduct,
			Version: "0.4.3192",
			GOOS:    "darwin",
			GOARCH:  "arm64",
		},
		NotesBesideFeed: true,
	}
	feedURL := srv.URL + pixUpdateServerPath

	if _, err := pixCheckWithUpdater(context.Background(), u, ""); !errors.Is(err, errPixUpdateNotConnected) {
		t.Fatalf("expected errPixUpdateNotConnected, got %v", err)
	}

	status = http.StatusNotFound
	if _, err := pixCheckWithUpdater(context.Background(), u, feedURL); !errors.Is(err, errPixUpdateFeedNotConfigured) {
		t.Fatalf("expected errPixUpdateFeedNotConfigured on 404, got %v", err)
	}

	status = http.StatusOK
	body = "version: 0.4.3193\nproduct: alma-native\nfiles:\n  - url: pix-0.4.3193-mac-arm64.zip\n    sha512: " + sumB64 + "\n    size: 17\n"
	if _, err := pixCheckWithUpdater(context.Background(), u, feedURL); err == nil || !strings.Contains(err.Error(), "not a pix-native feed") {
		t.Fatalf("expected alma-native feed rejected, got %v", err)
	}

	body = "version: 0.4.3193\nproduct: pix-native\nfiles:\n  - url: pix-0.4.3193-mac-arm64.zip\n    sha512: " + sumB64 + "\n    size: 17\nreleaseNotes: 修复若干问题\n"
	up, err := pixCheckWithUpdater(context.Background(), u, feedURL)
	if err != nil || up == nil {
		t.Fatalf("expected update found, got up=%v err=%v", up, err)
	}
	if up.Version != "0.4.3193" || !strings.Contains(up.Notes, "修复若干问题") {
		t.Fatalf("unexpected update payload: version=%q notes=%q", up.Version, up.Notes)
	}

	u.Config.Version = "0.4.3193"
	up, err = pixCheckWithUpdater(context.Background(), u, feedURL)
	if err != nil || up != nil {
		t.Fatalf("expected up to date (nil, nil), got up=%v err=%v", up, err)
	}
}

func TestPixUpdaterBrandingAndAboutUI(t *testing.T) {
	resetPixUpdaterTestState(t)
	fxWithLang(t, "zh")

	pixUpdaterSetMode(false)
	if title, body := a2ReadyCopy("zh", "1.0.0"); !strings.Contains(title, "Alma") || !strings.Contains(body, "Alma") {
		t.Fatalf("expected Alma copy when Pix mode off, got %q / %q", title, body)
	}
	pixUpdaterSetMode(true)
	if title, body := a2ReadyCopy("zh", "1.0.0"); !strings.Contains(title, "Pix") || strings.Contains(title, "Alma") || strings.Contains(body, "Alma") {
		t.Fatalf("expected Pix copy in ready notice, got %q / %q", title, body)
	}
	if title, body := a2SilentCopy("zh", "1.0.0"); !strings.Contains(title, "Pix") || strings.Contains(title, "Alma") || strings.Contains(body, "Alma") {
		t.Fatalf("expected Pix copy in silent notice, got %q / %q", title, body)
	}

	aboutUpdatesEnabled = func() bool { return true }
	aboutUpd = aboutUpdate{}
	a := New()
	a.SetEasyTierMode(true)
	a.sw.tab, a.settingsTab = "about", "about"
	tt := ui.NewTester(func(c *ui.Context) {
		a.settingsAbout(c, theme.Light())
	}, 900, 720)
	tt.Frame()
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "Alma") || strings.Contains(strings.ToLower(txt), "yetone") || strings.Contains(txt, "Discord") {
			t.Fatalf("unexpected upstream text %q in Pix about page; texts=%q", txt, tt.Texts())
		}
	}
	for _, required := range []string{"更新源", "服务端更新源（待连接 · /api/pix-updates/）"} {
		if !tt.HasText(required) {
			t.Fatalf("expected %q in Pix about page; texts=%q", required, tt.Texts())
		}
	}
	if !tt.HasText("检查更新") && !tt.HasText("立即检查") {
		t.Fatalf("expected check-for-updates button in Pix about page; texts=%q", tt.Texts())
	}
}

func TestPixUpdaterLiveEasyTierAboutUI(t *testing.T) {
	outDir := os.Getenv("ALMA_PIX_LIVE_UPDATE_SHOT_DIR")
	if outDir == "" {
		t.Skip("set ALMA_PIX_LIVE_UPDATE_SHOT_DIR to render live EasyTier OTA UI screenshots")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	resetPixUpdaterTestState(t)
	prevVer := aboutVersion
	t.Cleanup(func() { aboutVersion = prevVer })
	aboutVersion = func() string { return "0.4.3192" }
	aboutUpdatesEnabled = func() bool { return true }
	t.Setenv("PIX_UPDATE_URL", "")
	t.Setenv("ALMA_UPDATE_URL", "")

	cfg, cfgPath, err := easytier.LoadActiveConfig()
	if err != nil || cfg == nil {
		t.Fatalf("LoadActiveConfig failed: cfg=%v err=%v", cfg, err)
	}
	cfgCopy := *cfg
	cfgCopy.Hostname = "verify-pix-ui-ota"
	tunnel, err := easytier.Start(context.Background(), &cfgCopy)
	if err != nil {
		t.Fatalf("easytier.Start failed: %v", err)
	}
	defer tunnel.Stop()
	if err := tunnel.WaitReady(context.Background(), 40*time.Second); err != nil {
		t.Fatalf("tunnel.WaitReady failed: %v", err)
	}

	fxWithLang(t, "zh")
	a := New()
	posted := make(chan func(), 256)
	drain := func() {
		for {
			select {
			case fn := <-posted:
				fn()
			default:
				return
			}
		}
	}
	a.post = func(fn func()) {
		select {
		case posted <- fn:
		default:
		}
	}
	a.SetEasyTierMode(true)
	a.SetEasyTierController(&EasyTierController{
		Tunnel:     func() *easytier.Tunnel { return tunnel },
		ConfigPath: cfgPath,
		Config:     func() *easytier.Config { return &cfgCopy },
	})
	a.ConnectRemote(tunnel.LocalBaseURL())
	defer a.Close()

	wantFeed := tunnel.LocalBaseURL() + pixUpdateServerPath
	if got := pixResolveUpdateURL(); got != wantFeed {
		t.Fatalf("expected pixResolveUpdateURL=%q, got %q", wantFeed, got)
	}
	u := &nupdate.Updater{
		Config: &nupdate.Config{
			Channel: pixUpdateChannel,
			Product: pixUpdateProduct,
			Version: "0.4.3192",
			GOOS:    "darwin",
			GOARCH:  "arm64",
		},
		NotesBesideFeed: true,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	up, err := pixCheckWithUpdater(ctx, u, wantFeed)
	if err != nil || up == nil {
		t.Fatalf("expected live update 0.4.3193, got up=%v err=%v", up, err)
	}
	if up.Version != "0.4.3193" || !strings.Contains(up.Notes, "0.4.3193") {
		t.Fatalf("unexpected live update payload: version=%q notes=%q", up.Version, up.Notes)
	}
	aboutUpd = aboutUpdate{
		status:    "update-available",
		version:   up.Version,
		pending:   up,
		checkedAt: time.Now(),
	}

	savePNG := func(name string, tt *ui.Tester) {
		dest := filepath.Join(outDir, name)
		f, err := os.Create(dest)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
		t.Logf("saved %s", dest)
	}
	waitCond := func(tt *ui.Tester, timeout time.Duration, fn func() bool) {
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			drain()
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
			if fn == nil || fn() {
				break
			}
			time.Sleep(80 * time.Millisecond)
		}
		for i := 0; i < 35; i++ {
			drain()
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
	}

	// 1. Settings -> 关于 showing 0.4.3192 -> 0.4.3193 update available + release notes
	a.sw.tab, a.settingsTab = "about", "about"
	ttAbout := ui.NewTester(a.SettingsView, 980, 760)
	ttAbout.SetScale(2)
	waitCond(ttAbout, 10*time.Second, func() bool {
		return a.connected && a.bots.loaded
	})
	for _, txt := range ttAbout.Texts() {
		if strings.Contains(txt, "Alma") || strings.Contains(strings.ToLower(txt), "yetone") || strings.Contains(txt, "Discord") {
			t.Fatalf("unexpected upstream text %q in live Pix about page; texts=%q", txt, ttAbout.Texts())
		}
	}
	for _, required := range []string{"0.4.3192", "0.4.3193", "更新源", "服务端更新源（自动 · /api/pix-updates/）", "立即下载"} {
		if !ttAbout.HasText(required) {
			t.Fatalf("expected %q in live Pix about page; texts=%q", required, ttAbout.Texts())
		}
	}
	savePNG("26-pix-about-update-043193.png", ttAbout)

	// 2. Main window sidebar showing update badge
	ttMain := ui.NewTester(a.View, 1280, 820)
	ttMain.SetScale(2)
	waitCond(ttMain, 10*time.Second, func() bool {
		return a.connected && a.modelsLoaded && a.threadsReady && len(a.models) >= 20 && a.bots.loaded && ttMain.HasText("今天聊点什么？")
	})
	for i := 0; i < 120; i++ {
		drain()
		ttMain.Advance(16 * time.Millisecond)
		ttMain.Frame()
	}
	if !ttMain.HasText("今天聊点什么？") {
		t.Fatalf("expected home hero rendered before screenshot; texts=%q", ttMain.Texts())
	}
	show, badgeLabel := a.cvUpdateBadge()
	if !show || !ttMain.HasText(badgeLabel) {
		t.Fatalf("expected sidebar update badge visible: show=%v label=%q texts=%q", show, badgeLabel, ttMain.Texts())
	}
	savePNG("27-pix-main-update-badge.png", ttMain)
}
