package app

import (
	"encoding/json"
	"log"
	"runtime"
	"strings"
	"sync"

	"github.com/egoist/mygo"
)

// bpPageLocale serializes the first navigation's language with settings changes.
type bpPageLocale struct {
	mu       sync.Mutex
	language string
}

func (l *bpPageLocale) apply(v *mygo.WebView) {
	if l == nil || runtime.GOOS != "windows" || !v.Page().HasDevTools() {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	language := fxChromiumLocale(fxAppLocale())
	if l.language == language {
		return
	}
	if err := bpSetPageLanguage(v.Page().CallDevTools, language); err != nil {
		log.Printf("[browser] apply language: %v", err)
		return
	}
	l.language = language
}

func bpSetPageLanguage(call func(string, json.RawMessage) (json.RawMessage, error), language string) error {
	languages := language
	if base, _, ok := strings.Cut(language, "-"); ok {
		languages += "," + base
	}
	// An empty userAgent leaves Chromium's UA and client hints alone.
	params, _ := json.Marshal(map[string]string{"userAgent": "", "acceptLanguage": languages})
	_, err := call("Emulation.setUserAgentOverride", params)
	return err
}

func (a *App) bpRefreshLocale() {
	if runtime.GOOS != "windows" {
		return
	}
	for _, ws := range a.bpS().ws {
		for _, tab := range ws.tabs {
			if v := tab.view; v != nil {
				go tab.locale.apply(v)
			}
		}
	}
}
