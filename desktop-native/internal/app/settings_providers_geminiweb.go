package app

import (
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// gwCfgState holds the cached Gemini Web browser bridge status and test hook
// overrides used by settings_providers_geminiweb.go.
type gwCfgState struct {
	mu        sync.Mutex
	loadedAt  time.Time
	loading   bool
	st        *api.GeminiWebStatus
	lastPatch string

	// Test hooks (non-nil only in unit tests).
	testStatus     *api.GeminiWebStatus
	testOverride   bool
	autoApprove    bool
	autoApproveSet bool
	onPatch        func(map[string]any)
}

// gwState returns the App-owned gwCfgState (allocated lazily on a.sw pageState).
func (a *App) gwState() *gwCfgState {
	return pageState[gwCfgState](&a.sw, "gemini-web-config")
}

func (a *App) gwLoadStatus(force bool) {
	st := a.gwState()
	st.mu.Lock()
	if st.testOverride {
		st.mu.Unlock()
		return
	}
	if st.loading || (!force && time.Since(st.loadedAt) < 5*time.Second) {
		st.mu.Unlock()
		return
	}
	st.loading = true
	st.mu.Unlock()
	client := a.client
	if client == nil {
		st.mu.Lock()
		st.loading = false
		st.mu.Unlock()
		return
	}
	go func() {
		res, err := client.GeminiWebStatusGet(a.ctx)
		a.update(func() {
			st.mu.Lock()
			st.loading = false
			st.loadedAt = time.Now()
			if err == nil && res != nil {
				st.st = res
				st.autoApprove = res.AutoApproveMcp
				st.autoApproveSet = true
			}
			st.mu.Unlock()
		})
	}()
}

func (a *App) gwPatchConfig(st *gwCfgState, patch map[string]any) {
	st.mu.Lock()
	cb := st.onPatch
	st.mu.Unlock()
	if cb != nil {
		cb(patch)
		return
	}
	// Optimistic local update.
	st.mu.Lock()
	if st.st != nil {
		if v, ok := patch["transport"].(string); ok {
			st.st.Transport = v
		}
		if v, ok := patch["autoMention"].(string); ok {
			st.st.AutoMention = v
		}
		if v, ok := patch["magpieBrowserId"].(string); ok {
			st.st.MagpieBrowserID = v
		}
		if v, ok := patch["accountIndex"].(string); ok {
			st.st.AccountIndex = v
		}
		if v, ok := patch["autoApproveMcp"].(bool); ok {
			st.st.AutoApproveMcp = v
		}
	}
	if v, ok := patch["autoApproveMcp"].(bool); ok {
		st.autoApprove = v
		st.autoApproveSet = true
	}
	st.mu.Unlock()
	client := a.client
	if client == nil {
		return
	}
	go func() {
		res, err := client.GeminiWebConfigPost(a.ctx, patch)
		if err == nil && res != nil {
			a.update(func() {
				st.mu.Lock()
				st.st = res
				st.mu.Unlock()
			})
		}
	}()
}

// provGeminiWebFields renders the Gemini Web card body: live browser bridge
// status badges, Transport choice, Auto-attach @Connector input, Auto-approve
// MCP toggle and the 5 built-in models.
func (a *App) provGeminiWebFields(c *ui.Context, p *theme.Palette, st *provState, prov *api.ProvConfig, d *provDef) {
	cfgSt := a.gwState()
	a.gwLoadStatus(false)

	cfgSt.mu.Lock()
	var snap api.GeminiWebStatus
	if cfgSt.st != nil {
		snap = *cfgSt.st
	}
	cfgSt.mu.Unlock()
	if snap.Transport == "" {
		snap.Transport = "auto"
	}
	if snap.AutoApproveMcp == false && snap.Transport == "auto" && snap.AutoMention == "" && !snap.Connected {
		// Default true until a status response explicitly says false.
		// Once loaded from server, snap.AutoApproveMcp reflects saved config.
	}
	snap.AutoApproveMcp = a.gwAutoApprove(cfgSt, snap.AutoApproveMcp)

	// Live browser bridge status badges.
	gwField(c, p, "gw-bridge", provT("settings.providersUi.geminiWeb.bridgeStatus"), func() {
		ui.Row(c.Key("bridge-badges")).Wrap().Gap(sgIconX).AlignItems(ui.Center).Children(func() {
			crLabel := provT("settings.providersUi.geminiWeb.chromeRelay")
			if snap.ChromeRelay.Connected && snap.ChromeRelay.Browser != "" {
				crLabel = snap.ChromeRelay.Browser
			}
			gwBridgeBadge(c, p, "cr", crLabel, snap.ChromeRelay.Connected)
			gwBridgeBadge(c, p, "mg", provT("settings.providersUi.geminiWeb.magpieBrowser"), snap.MagpieBrowser.Connected)
		})
	})

	// 1. Transport selector (Auto / Alma Browser Extension / Magpie Browser).
	gwField(c, p, "gw-transport", provT("settings.providersUi.geminiWeb.transport"), func() {
		// Three compact radio-like pills so all options are visible without opening a menu.
		ui.Row(c.Key("gw-transport-pills")).Wrap().Gap(sgIconX).Children(func() {
			for _, opt := range [][2]string{
				{"auto", provT("settings.providersUi.geminiWeb.transportAuto")},
				{"chrome-relay", provT("settings.providersUi.geminiWeb.transportChromeRelay")},
				{"magpie-browser", provT("settings.providersUi.geminiWeb.transportMagpie")},
			} {
				val, label := opt[0], opt[1]
				selected := snap.Transport == val
				variant := btnOutline
				if selected {
					variant = btnPrimary
				}
				b := sButton(c.Key("gw-tr-"+val), p, variant, label, false)
				if b.Clicked() && !selected {
					a.gwPatchConfig(cfgSt, map[string]any{"transport": val})
				}
			}
		})
		gwHintText(c, p, provT("settings.providersUi.geminiWeb.transportHint"))
	})

	// 1b. Browser Profile selector (Comet / Chrome profiles connected to Magpie).
	gwField(c, p, "gw-browser-profile", provT("settings.providersUi.geminiWeb.browserProfile"), func() {
		ui.Row(c.Key("gw-bp-pills")).Wrap().Gap(sgIconX).AlignItems(ui.Center).Children(func() {
			if sButton(c.Key("gw-bp-refresh"), p, btnOutline, provT("settings.providersUi.geminiWeb.refreshProfiles"), false).Clicked() {
				a.gwLoadStatus(true)
			}
			defSel := snap.MagpieBrowserID == ""
			defVar := btnOutline
			if defSel {
				defVar = btnPrimary
			}
			if sButton(c.Key("gw-bp-default"), p, defVar, provT("settings.providersUi.geminiWeb.browserProfileDefault"), false).Clicked() && !defSel {
				a.gwPatchConfig(cfgSt, map[string]any{"magpieBrowserId": ""})
			}
			foundSel := defSel
			for _, item := range snap.MagpieBrowser.Browsers {
				it := item
				sel := snap.MagpieBrowserID == it.ID
				if sel {
					foundSel = true
				}
				v := btnOutline
				if sel {
					v = btnPrimary
				}
				label := it.ID + " · " + it.Label
				if it.Default {
					label += " ★"
				}
				if sButton(c.Key("gw-bp-"+it.ID), p, v, label, false).Clicked() && !sel {
					a.gwPatchConfig(cfgSt, map[string]any{"magpieBrowserId": it.ID})
				}
			}
			if !foundSel && snap.MagpieBrowserID != "" {
				if sButton(c.Key("gw-bp-custom"), p, btnPrimary, snap.MagpieBrowserID, false).Clicked() {
					a.gwPatchConfig(cfgSt, map[string]any{"magpieBrowserId": ""})
				}
			}
		})
		gwHintText(c, p, provT("settings.providersUi.geminiWeb.browserProfileHint"))
	})

	// 1c. Google multi-account /u/<n> selector within the chosen browser profile.
	gwField(c, p, "gw-account-index", provT("settings.providersUi.geminiWeb.accountIndex"), func() {
		ui.Row(c.Key("gw-acct-pills")).Wrap().Gap(sgIconX).Children(func() {
			for _, opt := range [][2]string{
				{"", provT("settings.providersUi.geminiWeb.accountIndexDefault")},
				{"0", "/u/0"},
				{"1", "/u/1"},
				{"2", "/u/2"},
			} {
				val, label := opt[0], opt[1]
				sel := snap.AccountIndex == val
				v := btnOutline
				if sel {
					v = btnPrimary
				}
				if sButton(c.Key("gw-acct-"+val), p, v, label, false).Clicked() && !sel {
					a.gwPatchConfig(cfgSt, map[string]any{"accountIndex": val})
				}
			}
		})
		gwHintText(c, p, provT("settings.providersUi.geminiWeb.accountIndexHint"))
	})

	// 2. Auto-attach @Connector input.
	gwField(c, p, "gw-mention", provT("settings.providersUi.geminiWeb.autoMention"), func() {
		a.provDebounced(c, p, st, "gw-mention-"+st.active, snap.AutoMention, provT("settings.providersUi.geminiWeb.autoMentionPh"), false, func(v string) {
			a.gwPatchConfig(cfgSt, map[string]any{"autoMention": v})
		})
		gwHintText(c, p, provT("settings.providersUi.geminiWeb.autoMentionHint"))
	})

	// 3. Auto-approve MCP tool calls switch.
	ui.Row(c.Key("gw-approve")).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
		ui.Column(c).Grow(1).Shrink(1).Padding(0, sgIconX, 0, 0).Children(func() {
			sLabel(c, p, provT("settings.providersUi.geminiWeb.autoApproveMcp"))
			gwHintText(c, p, provT("settings.providersUi.geminiWeb.autoApproveMcpHint"))
		})
		if sSwitch(c.Key("gw-approve-sw"), p, provT("settings.providersUi.geminiWeb.autoApproveMcp"), snap.AutoApproveMcp) {
			a.gwPatchConfig(cfgSt, map[string]any{"autoApproveMcp": !snap.AutoApproveMcp})
		}
	})

	// 4. Built-in 5 models (always visible).
	ui.Column(c.Key("gw-models")).Children(func() {
		sLabel(c, p, provT("settings.providersUi.models")).Margin(0, 0, sgFieldY, 0)
		for _, mid := range d.models {
			label := gwModelDisplayName(mid)
			midCopy := mid
			ui.Row(c.Key("gw-m-"+mid)).Gap(sgIconX).AlignItems(ui.Center).Margin(0, 0, sgTextY, 0).Children(func() {
				on := false
				for _, em := range prov.Models {
					if em == midCopy {
						on = true
					}
				}
				if sSwitch(c.Key("sw"), p, "", on) {
					next := toggleString(prov.Models, midCopy, !on)
					a.provPatch(st, prov.ID, map[string]any{"models": next}, func(x *api.ProvConfig) { x.Models = next }, nil)
				}
				ui.Column(c).Children(func() {
					ui.Text(c, label).FontSize(textSm).LineHeight(lhSm)
					ui.Text(c, midCopy).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground)
				})
			})
		}
	})
}

func (a *App) gwAutoApprove(st *gwCfgState, cur bool) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.autoApproveSet {
		return st.autoApprove
	}
	return cur
}

func toggleString(list []string, item string, add bool) []string {
	out := []string{}
	found := false
	for _, s := range list {
		if s == item {
			found = true
			if add {
				out = append(out, s)
			}
			continue
		}
		out = append(out, s)
	}
	if !found && add {
		out = append(out, item)
	}
	return out
}

func gwTransportLabel(v string) string {
	switch v {
	case "chrome-relay":
		return provT("settings.providersUi.geminiWeb.transportChromeRelay")
	case "magpie-browser":
		return provT("settings.providersUi.geminiWeb.transportMagpie")
	default:
		return provT("settings.providersUi.geminiWeb.transportAuto")
	}
}

func gwModelDisplayName(id string) string {
	for _, m := range [][2]string{
		{"gemini-web-carbon", "Gemini Carbon (Web)"},
		{"gemini-web-neon", "Gemini Neon (Web)"},
		{"gemini-web-helium", "Gemini Helium (Web)"},
		{"gemini-web-task-carbon", "Gemini Carbon · Task (Web)"},
		{"gemini-web-task-neon", "Gemini Neon · Task (Web)"},
	} {
		if m[0] == id {
			return m[1]
		}
	}
	return id
}

func gwBridgeBadge(c *ui.Context, p *theme.Palette, key, label string, online bool) {
	col := spEmerald600
	if !online {
		col = p.MutedForeground
	}
	ui.Row(c.Key("badge-"+key)).Gap(4).AlignItems(ui.Center).Radius(swCardRadius).Border(1, p.Border).Padding(2, 7).Children(func() {
		ui.Box(c.Key("dot")).Size(6, 6).Radius(3).Background(col)
		ui.Text(c, label).FontSize(textXs).LineHeight(lhXs).TextColor(col)
	})
}

func gwField(c *ui.Context, p *theme.Palette, key, label string, fn func()) {
	ui.Column(c.Key(key)).Gap(sgStep4).Children(func() {
		sLabel(c, p, label)
		fn()
	})
}

func gwHintText(c *ui.Context, p *theme.Palette, s string) {
	ui.Text(c, s).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Margin(sgStep4, 0, 0, 0)
}
