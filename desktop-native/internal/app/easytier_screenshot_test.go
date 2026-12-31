package app

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/easytier"
)

func TestEasyTierLiveScreenshots(t *testing.T) {
	outDir := os.Getenv("ALMA_EASYTIER_SHOT_DIR")
	if outDir == "" {
		t.Skip("set ALMA_EASYTIER_SHOT_DIR to render live EasyTier UI screenshots")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg, cfgPath, err := easytier.LoadActiveConfig()
	if err != nil || cfg == nil {
		t.Fatalf("LoadActiveConfig failed: cfg=%v err=%v", cfg, err)
	}
	tunnel, err := easytier.Start(context.Background(), cfg)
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
		Config:     func() *easytier.Config { return cfg },
	})
	a.ConnectRemote(tunnel.LocalBaseURL())
	defer a.Close()

	saveShot := func(name string, view func(*ui.Context), w, h int, waitFn func() bool) {
		t.Helper()
		tt := ui.NewTester(view, w, h)
		tt.SetScale(2)
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			drain()
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
			if waitFn == nil || waitFn() {
				break
			}
			time.Sleep(80 * time.Millisecond)
		}
		for i := 0; i < 35; i++ {
			drain()
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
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

	// 1. Main chat view connected over EasyTier
	saveShot("01-main-chat.png", a.View, 1280, 820, func() bool {
		return a.connected && a.modelsLoaded && a.threadsReady
	})

	// 2. Settings -> EasyTier panel (live client & server peer status + masked config)
	a.sw.tab, a.settingsTab = "easytier", "easytier"
	saveShot("02-settings-easytier.png", a.SettingsView, 980, 1220, func() bool {
		st := pageState[etPageState](&a.sw, "easytier")
		return st.serverStatus != nil && !st.refreshing && len(st.localPeers) > 0
	})

	// 3. Settings -> Bots & rooms panel
	a.sw.tab, a.settingsTab = "bots", "bots"
	saveShot("03-settings-bots.png", a.SettingsView, 980, 760, nil)
}
