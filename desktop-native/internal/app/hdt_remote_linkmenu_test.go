package app

import (
	"testing"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// A click on a link in a conversation on another computer opens it here, in
// the system browser or the dock's (mxOpenHTTP);
// its right-click menu offers that computer's browser, by its name. On
// this computer, or for a computer whose Alma can't open links, there is
// no such item.
func TestHdtRemoteLinkItem(t *testing.T) {
	t.Cleanup(func() { hdcTestSelect = nil })
	remote := &hdcSel{HostID: "mini", HostName: "Studio Mac", Remote: true, Store: &herdr.Store{Backend: &herdr.Backend{HostID: "mini"}}}
	hdcTestSelect = func(*App) *hdcSel { return remote }
	a := &App{}

	label, run, ok := a.hdtRemoteLinkItem("https://admin.internal/orders")
	if !ok || run == nil || label != "Open on Studio Mac" {
		t.Fatalf("remote web link: %q %v", label, ok)
	}
	if _, _, ok := a.hdtRemoteLinkItem("mailto:x@y.z"); ok {
		t.Fatal("a mailto link offered the computer's browser")
	}
	a.hdt().linksHere["mini"] = true
	if _, _, ok := a.hdtRemoteLinkItem("https://admin.internal/orders"); ok {
		t.Fatal("offered on a computer that can't open links")
	}
	hdcTestSelect = func(*App) *hdcSel {
		return &hdcSel{HostID: "local", Store: &herdr.Store{Backend: &herdr.Backend{HostID: "local"}}}
	}
	if _, _, ok := a.hdtRemoteLinkItem("https://example.test"); ok {
		t.Fatal("offered in a conversation on this computer")
	}
}

// A click on a chat link opens the system browser unless the built-in
// browser was asked for in Settings.
func TestMxOpenHTTPDefaultsToSystemBrowser(t *testing.T) {
	if v := settingsDefaults["chat.openLinksInApp"]; v != false {
		t.Fatalf("chat.openLinksInApp default = %v", v)
	}
}
