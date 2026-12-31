package app

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/nupdate"
)

const (
	pixUpdateProduct    = "pix-native"
	pixUpdateChannel    = "pix"
	pixUpdateServerPath = "/api/pix-updates/"
)

var (
	errPixUpdateNotConnected      = errors.New("尚未连接到 Pix 服务端，暂时无法检查更新")
	errPixUpdateFeedNotConfigured = errors.New("服务端暂未配置更新源（/api/pix-updates/pix-mac.yml）")
)

var (
	pixUpdMode         atomic.Bool
	pixUpdMu           sync.Mutex
	pixUpdServerBase   string
	pixUpdConfigURL    string
	pixUpdAppConfigURL string
	pixUpdInst         *nupdate.Updater
	pixUpdLoaded       bool
	pixUpdCheckMu      sync.Mutex
)

func pixUpdaterSetMode(on bool) {
	pixUpdMode.Store(on)
}

func pixUpdaterSetServerURL(base string) {
	trimmed := strings.TrimRight(strings.TrimSpace(base), "/")
	pixUpdMu.Lock()
	pixUpdServerBase = trimmed
	pixUpdMu.Unlock()
}

func pixUpdaterSetConfigURL(raw string) {
	norm := pixNormalizeFeedURL(raw)
	pixUpdMu.Lock()
	pixUpdConfigURL = norm
	pixUpdMu.Unlock()
}

func pixNormalizeFeedURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, "auto") {
		return ""
	}
	if strings.EqualFold(strings.TrimRight(s, "/"), strings.TrimRight(nupdate.DefaultURL, "/")) {
		return ""
	}
	return strings.TrimRight(s, "/") + "/"
}

func pixResolveUpdateURL() string {
	if v := pixNormalizeFeedURL(os.Getenv("PIX_UPDATE_URL")); v != "" {
		return v
	}
	if v := pixNormalizeFeedURL(os.Getenv("ALMA_UPDATE_URL")); v != "" {
		return v
	}
	pixUpdMu.Lock()
	cfgURL := pixUpdConfigURL
	appURL := pixUpdAppConfigURL
	srvBase := pixUpdServerBase
	pixUpdMu.Unlock()
	if cfgURL != "" {
		return cfgURL
	}
	if appURL != "" {
		return appURL
	}
	if srvBase != "" {
		return srvBase + pixUpdateServerPath
	}
	return ""
}

func pixUpdaterSourceLabel() string {
	if v := pixNormalizeFeedURL(os.Getenv("PIX_UPDATE_URL")); v != "" {
		return v
	}
	if v := pixNormalizeFeedURL(os.Getenv("ALMA_UPDATE_URL")); v != "" {
		return v
	}
	pixUpdMu.Lock()
	cfgURL := pixUpdConfigURL
	appURL := pixUpdAppConfigURL
	srvBase := pixUpdServerBase
	pixUpdMu.Unlock()
	if cfgURL != "" {
		return cfgURL
	}
	if appURL != "" {
		return appURL
	}
	if srvBase != "" {
		return "服务端更新源（自动 · /api/pix-updates/）"
	}
	return "服务端更新源（待连接 · /api/pix-updates/）"
}

func pixUpdCacheDir() string {
	d, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "pix-native-updater")
}

func pixUpdHTTPClient(feedURL string) *http.Client {
	if feedURL != "" {
		if u, err := url.Parse(feedURL); err == nil {
			host := u.Hostname()
			if host == "localhost" {
				tr := http.DefaultTransport.(*http.Transport).Clone()
				tr.Proxy = nil
				return &http.Client{Transport: tr}
			}
			if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
				tr := http.DefaultTransport.(*http.Transport).Clone()
				tr.Proxy = nil
				return &http.Client{Transport: tr}
			}
		}
	}
	return c3UpdClient()
}

func pixNativeUpdater() *nupdate.Updater {
	pixUpdMu.Lock()
	if pixUpdLoaded {
		u := pixUpdInst
		pixUpdMu.Unlock()
		return u
	}
	pixUpdLoaded = true
	pixUpdMu.Unlock()

	res, err := mygo.App.Path(mygo.PathResources)
	if err != nil {
		return nil
	}
	exe, _ := os.Executable()
	c, err := nupdate.Load(res, exe, mygo.App.Version())
	if err != nil {
		if !errors.Is(err, nupdate.ErrNotPackaged) {
			log.Printf("pix updater: %v", err)
		}
		return nil
	}
	appURL := pixNormalizeFeedURL(c.URL)
	if c.Product == "" || c.Product == nupdate.Product {
		c.Product = pixUpdateProduct
	}
	if c.Channel == "" || c.Channel == nupdate.DefaultChannel {
		c.Channel = pixUpdateChannel
	}
	c.URL = ""
	if r := c.DisabledReason(); r != "" {
		log.Printf("pix updater: %s cannot update itself: %s", c.Target, r)
	}
	u := &nupdate.Updater{
		Config:          c,
		Client:          pixUpdHTTPClient(""),
		CacheDir:        pixUpdCacheDir(),
		NotesBesideFeed: true,
		Language:        i18n.Language,
	}
	go u.CleanLeftovers()

	pixUpdMu.Lock()
	pixUpdAppConfigURL = appURL
	pixUpdInst = u
	pixUpdMu.Unlock()
	return u
}

func pixCheckWithUpdater(ctx context.Context, u *nupdate.Updater, feedURL string) (*pkgUpdate, error) {
	if u == nil || u.Config == nil {
		return nil, mygo.ErrUpdatesDisabled
	}
	if strings.TrimSpace(feedURL) == "" {
		return nil, errPixUpdateNotConnected
	}
	u.Config.URL = feedURL
	u.Client = pixUpdHTTPClient(feedURL)
	up, err := u.Check(ctx)
	if errors.Is(err, nupdate.ErrNoUpdate) {
		return nil, nil
	}
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "404 ") || strings.Contains(msg, "501 ") {
			return nil, errPixUpdateFeedNotConfigured
		}
		return nil, err
	}
	return &pkgUpdate{Version: up.Version, Notes: up.Notes, native: up}, nil
}

func pixCheck(ctx context.Context) (*pkgUpdate, error) {
	pixUpdCheckMu.Lock()
	defer pixUpdCheckMu.Unlock()
	u := pixNativeUpdater()
	if u == nil || !u.Config.Enabled() {
		return nil, mygo.ErrUpdatesDisabled
	}
	return pixCheckWithUpdater(ctx, u, pixResolveUpdateURL())
}
