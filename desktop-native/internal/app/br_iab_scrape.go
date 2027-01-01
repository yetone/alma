package app

// The "scrape" host op: the server's WebSearch reads a search engine's
// result page in a web view of its own, as Electron's WebSearch does in its
// off-screen BrowserWindow. The server runs headless, and Google answers
// plain HTTP with a page that needs JavaScript, so without this the native
// app's searches never reached Google whatever Settings → Web Search said.
//
// The view is never shown: it is made, loads the URL, waits until the
// server's `ready` expression holds (or its `blocked` one: a captcha), runs
// `extract` and is destroyed. It shares the in-app browser's session
// (bpSession(""), Electron's tool partition) so a Google sign-in or consent
// made there counts here, and Settings → Network's proxy.
//
// `alma iab fetch` (POST /api/iab/fetch) reads its pages the same way: one
// hidden view per URL, never a tab (electron/tools/iabFetch.ts). It may
// name a browser environment (`env`, an id or a name; the default when
// left out) whose session the view gets, and fetch http:// pages too. A
// main-frame load that fails ends the wait at once with the engine's
// reason, as Electron's loadURL rejects, rather than at the timeout.
//
// Not one of `alma iab`'s routes: only the server asks for it, and a server
// that does not know the op never sends it; an app without it answers 404
// or "no browser", and the server searches (or fetches) over HTTP as before.

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

const (
	brScrapeDefaultTimeout = 20 * time.Second
	brScrapeMaxTimeout     = 45 * time.Second
	brScrapePoll           = 250 * time.Millisecond
	brScrapeMaxConcurrent  = 3
)

// brScrapeSlots caps the hidden views alive at once (parallel subagents).
var brScrapeSlots = make(chan struct{}, brScrapeMaxConcurrent)

// brScrapeSafariUA is a WKWebView's own user agent with Safari's tail.
// WKWebView leaves out "Version/… Safari/…", and Google serves such a
// browser its basic HTML page, whose links are opaque tokens.
func brScrapeSafariUA(ua string) string {
	if !strings.Contains(ua, "AppleWebKit/") || strings.Contains(ua, "Safari/") {
		return ""
	}
	return strings.TrimSpace(ua) + " Version/26.0 Safari/605.1.15"
}

func (a *App) brIabScrape(body map[string]any) (int, any) {
	u := brIabStr(body, "url")
	ready, extract := brIabStr(body, "ready"), brIabStr(body, "extract")
	if !brScrapeURLOK(u) || ready == "" || extract == "" {
		return brIabErr(400, errors.New("scrape needs an http(s) url, ready and extract"))
	}
	blocked := brIabStr(body, "blocked")
	timeout := time.Duration(brIabNum(body, "timeoutMs", float64(brScrapeDefaultTimeout/time.Millisecond))) * time.Millisecond
	if timeout <= 0 || timeout > brScrapeMaxTimeout {
		timeout = brScrapeMaxTimeout
	}
	if a.win == nil || !mygo.WebViewAvailable() {
		return brIabFail(errors.New("No web view is available."))
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	select {
	case brScrapeSlots <- struct{}{}:
		defer func() { <-brScrapeSlots }()
	case <-ctx.Done():
		return brIabFail(errors.New("Too many searches at once."))
	}

	var sess *mygo.Session
	var envErr error
	if !a.brIabUI(func() {
		envID, err := a.brIabEnvID(brIabStr(body, "env"))
		if err != nil {
			envErr = err
			return
		}
		sess = a.bpSession(envID)
	}) {
		return brIabFail(errors.New("The app did not answer in time."))
	}
	if envErr != nil {
		return brIabErr(400, envErr)
	}
	if sess == nil {
		return brIabFail(errors.New("The app did not answer in time."))
	}
	px, hasPx := brScrapeProxyOf(body["proxy"]) // br_scrape_proxy.go: Settings → Web Search's own proxy
	if hasPx {
		if ps := brScrapeProxySession(px); ps != nil {
			sess = ps
		} else {
			hasPx = false
		}
	}
	if !hasPx {
		x3SessionProxy(sess) // x3_webproxy.go: Settings → Network's proxy
	}
	v, err := a.win.NewWebView(mygo.WebViewOptions{
		BackgroundColor: "#ffffff",
		Page: mygo.PageOptions{
			Session:              sess,
			Untrusted:            true,
			BackgroundThrottling: mygo.ThrottlingOff,
		},
	})
	if err != nil || v == nil {
		if err == nil {
			err = errors.New("the web view was not made")
		}
		return brIabFail(err)
	}
	defer v.Destroy()
	pg := v.Page()
	if hasPx {
		pg.SetAuthHandler(brScrapeProxyAuth(px))
	} else {
		x3ProxyAuth(pg) // x3_webproxy.go: setupProxyAuth
	}
	(&bpPageLocale{}).apply(v)
	p := brIabView{v}
	if runtime.GOOS == "darwin" {
		if cur, _ := brScrapeEval(ctx, pg, "navigator.userAgent"); cur != nil {
			if ua := brScrapeSafariUA(fmt.Sprint(cur)); ua != "" {
				pg.SetUserAgent(ua)
			}
		}
	}
	failed := make(chan *mygo.LoadError, 1)
	defer pg.OnDidFailLoad(func(e *mygo.LoadError) {
		select {
		case failed <- e:
		default:
		}
	})()
	if err := p.LoadURL(u); err != nil {
		return brIabFail(err)
	}
	check := "(() => { try { if (" + ready + ") return 'ready'; } catch (e) {} "
	if blocked != "" {
		check += "try { if (" + blocked + ") return 'blocked'; } catch (e) {} "
	}
	check += "return ''; })()"
	tick := time.NewTicker(brScrapePoll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return 200, map[string]any{"success": false, "error": "The page did not load in time.", "url": p.URL()}
		case e := <-failed:
			return 200, map[string]any{"success": false, "error": brScrapeLoadError(e), "url": p.URL()}
		case <-tick.C:
		}
		state, _ := brScrapeEval(ctx, pg, check)
		switch state {
		case "blocked":
			return 200, map[string]any{"success": false, "blocked": true, "error": "The page asks to prove a human is searching (a captcha).", "url": p.URL()}
		case "ready":
			val, err := brScrapeEval(ctx, pg, "(async () => { return ("+extract+"); })()")
			if err != nil {
				return brIabFail(err)
			}
			return 200, map[string]any{"success": true, "value": val, "url": p.URL()}
		}
	}
}

// brScrapeURLOK: only web pages; never file:, data: or javascript:.
func brScrapeURLOK(u string) bool {
	l := strings.ToLower(u)
	return strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://")
}

// brScrapeLoadError is a failed load's message, the engine's reason in it.
func brScrapeLoadError(e *mygo.LoadError) string {
	if e == nil || strings.TrimSpace(e.Description) == "" {
		return "The page failed to load."
	}
	return "The page failed to load: " + strings.TrimSpace(e.Description)
}

// brScrapeEval evaluates js within ctx, with the script's own error message.
func brScrapeEval(ctx context.Context, pg *mygo.Page, js string) (any, error) {
	v, err := pg.EvalContext(ctx, js)
	var ee *mygo.EvalError
	if errors.As(err, &ee) {
		return nil, errors.New(ee.Message)
	}
	return v, err
}
