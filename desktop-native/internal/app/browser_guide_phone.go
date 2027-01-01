package app

import (
	"errors"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
)

// The guide on a phone (iOS BrowserGuideCard.swift, Android
// BrowserGuideCard.kt): the extension goes into a browser on this computer,
// so the phone's buttons are pressed here. POST /api/chrome-relay/guide
// reaches the app over the in-app browser's host socket, op "browser-guide".

// bgdClipboard takes the page's address where a browser won't open it.
// Tests replace it.
var bgdClipboard = func(s string) error { return mygo.Clipboard.Write(transfer.TextData(s)) }

// bgdPhone answers {action, browser?}: "look" with the browsers here (and
// the page's address where it has to be pasted), "store" by opening the
// extension's page in the store, "extensions" by opening the browser's own
// with the folder over it, "browser" by starting it, "close" by putting the
// panel away. It runs off the UI thread. look's store says that this
// computer can open it: one from before only has the steps by hand.
func (a *App) bgdPhone(body map[string]any) (int, any) {
	fail := func(code, msg string) (int, any) {
		return 200, map[string]any{"success": false, "code": code, "error": msg}
	}
	local, client := false, a.client
	if !a.brIabPeek(func() { local, client = a.ux59Local(), a.client }) {
		return fail("busy", "Alma is busy on this computer.")
	}
	if !local {
		return fail("elsewhere", "Alma is running on another computer.")
	}
	action := brIabStr(body, "action")
	if action == "close" {
		a.brIabUI(a.bgdPanelClose)
		return brIabOK(true)
	}
	found := bgdFind()
	if len(found) == 0 {
		return fail("no_browser", "No Chrome, or browser built on it, on this computer.")
	}
	if action == "look" {
		list := []map[string]any{}
		for _, b := range found {
			e := map[string]any{"id": b.ID, "name": b.Name}
			if !bgdOpensPages() {
				e["page"] = b.Page
			}
			list = append(list, e)
		}
		return 200, map[string]any{"success": true, "browsers": list, "store": true}
	}
	pick, id := 0, brIabStr(body, "browser")
	for i, b := range found {
		if b.ID == id {
			pick = i
		}
	}
	b := found[pick]
	switch action {
	case "browser":
		go bgdStart(b)
	case "store", "extensions":
		byHand := action == "extensions"
		st, err := client.ChromeRelayStatus(a.ctx)
		if err != nil {
			return brIabFail(err)
		}
		if byHand && !bgdOpensPages() {
			if err := bgdClipboard(b.Page); err != nil {
				return brIabFail(err)
			}
		}
		// The card here, if the chat is open, shows the same step done.
		a.brIabUI(func() {
			s := &a.bgd
			s.browsers, s.looked, s.pick, s.opened, s.status = found, true, pick, true, st
			if st.Outdated {
				return
			}
			s.byHand = byHand
			if !byHand || st.ExtensionPath != "" {
				a.bgdPanelOpen()
			}
		})
		if byHand {
			go bgdOpenPage(b)
		} else {
			go bgdOpenStore(b)
		}
	default:
		return brIabFail(errors.New("unknown action"))
	}
	return 200, map[string]any{"success": true, "browser": b.Name}
}
