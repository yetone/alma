package app

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ACP account switcher in the chat composer toolbar: lets the user switch
// between the default login and any configured AgentAccount for Claude Code,
// Codex, or Antigravity mid-thread while keeping conversation context.

const cmpACPAccountMetaKey = "acpAccountId"

type cmpACPAccountFg struct{}

// cmpACPAgentKind returns the AgentAccount kind ("claude", "codex", "agy")
// for an ACP model in the composer, or "" for non-ACP / unsupported models.
func (a *App) cmpACPAgentKind(m *api.CmpModel) string {
	if m == nil || m.ProviderType != "acp" {
		return ""
	}
	if st := a.provState(); st != nil {
		if prov := st.byID(m.ProviderID); prov != nil {
			return provACPAgentKind(prov)
		}
	}
	switch m.ProviderID {
	case "claude-code-acp":
		return "claude"
	case "codex-acp":
		return "codex"
	case "antigravity-acp":
		return "agy"
	}
	hint := strings.ToLower(m.ProviderID + " " + m.ProviderName)
	switch {
	case strings.Contains(hint, "claude"):
		return "claude"
	case strings.Contains(hint, "codex"):
		return "codex"
	case strings.Contains(hint, "antigravity") || strings.Contains(hint, "agy"):
		return "agy"
	}
	return ""
}

// cmpACPAccountsFor returns the configured AgentAccounts for agent.
func (a *App) cmpACPAccountsFor(agent string) []api.AgentAccount {
	if agent == "" {
		return nil
	}
	a.hdsAccountsAsk(false)
	s := &a.hds.accounts
	if !s.known || s.got.Off {
		return nil
	}
	var out []api.AgentAccount
	for _, x := range s.got.Accounts {
		if x.Agent == agent {
			out = append(out, x)
		}
	}
	return out
}

// cmpThreadACPAccount reads metadata.acpAccountId from the thread's data.
func (a *App) cmpThreadACPAccount(key string) string {
	d := a.cmpThreadData(key)
	if d == nil || len(d.Metadata) == 0 {
		return ""
	}
	var meta struct {
		ACPAccountID string `json:"acpAccountId"`
	}
	if json.Unmarshal(d.Metadata, &meta) != nil {
		return ""
	}
	return strings.TrimSpace(meta.ACPAccountID)
}

// cmpACPDefaultLogin returns whether the system CLI default login is signed in
// for agent (true when the server is older and didn't report defaults).
func (a *App) cmpACPDefaultLogin(agent string) (available bool, email string) {
	defs := a.hds.accounts.got.Defaults
	if len(defs) == 0 {
		return true, "" // older server didn't report defaults; preserve compatibility
	}
	d := defs[agent]
	return d.SignedIn, d.Email
}

// cmpACPAccount returns the active account id for composer key and model m
// ("" means the default login). An account removed since it was picked falls
// back to "" (or the first managed account when no system default login exists).
func (a *App) cmpACPAccount(key string, m *api.CmpModel) string {
	agent := a.cmpACPAgentKind(m)
	if agent == "" {
		return ""
	}
	accounts := a.cmpACPAccountsFor(agent)
	if len(accounts) == 0 {
		return ""
	}
	defAvail, _ := a.cmpACPDefaultLogin(agent)
	fallback := func() string {
		if defAvail {
			return ""
		}
		for _, x := range accounts {
			if x.SignedIn {
				return x.ID
			}
		}
		return accounts[0].ID
	}
	valid := func(id string) string {
		if id == "" {
			return fallback()
		}
		if slices.ContainsFunc(accounts, func(x api.AgentAccount) bool { return x.ID == id }) {
			return id
		}
		return fallback()
	}
	if a.cmp.acpAccount != nil {
		if id, ok := a.cmp.acpAccount[key]; ok {
			return valid(id)
		}
	}
	if base, ok := ux34DraftBase(key); ok {
		return a.cmpACPAccount(base, m)
	}
	if key == "" {
		var pref hdsLaunchPref
		if artPrefGet(hdsLaunchPrefKey(herdr.AgentKind(agent)), &pref) {
			return valid(pref.Account)
		}
		return fallback()
	}
	return valid(a.cmpThreadACPAccount(key))
}

// cmpACPAccountPatch attaches metadata.acpAccountId to a thread patch map.
func cmpACPAccountPatch(patch map[string]any, accountID string) {
	meta, _ := patch["metadata"].(map[string]any)
	if meta == nil {
		meta = map[string]any{}
		patch["metadata"] = meta
	}
	meta[cmpACPAccountMetaKey] = accountID
}

// cmpSetACPAccount switches the ACP account for composer key without touching
// thread messages, persisting metadata.acpAccountId on existing threads.
func (a *App) cmpSetACPAccount(key, agent, accountID string) {
	if a.cmp.acpAccount == nil {
		a.cmp.acpAccount = map[string]string{}
	}
	a.cmp.acpAccount[key] = accountID
	if agent != "" {
		hdsRememberAccount(herdr.AgentKind(agent), accountID)
	}
	if key != "" && !ux34IsDraftKey(key) {
		a.cmpSetLocalThreadMetaKey(key, cmpACPAccountMetaKey, accountID)
		patch := map[string]any{}
		cmpACPAccountPatch(patch, accountID)
		a.cmpPatchThread(key, patch)
	}
}

// cmpSetLocalThreadMetaKey updates one metadata key on the local thread header
// in place without touching its message array (postmortem/011).
func (a *App) cmpSetLocalThreadMetaKey(key, field string, val any) {
	updateMeta := func(raw json.RawMessage) json.RawMessage {
		m := map[string]any{}
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &m)
		}
		m[field] = val
		b, err := json.Marshal(m)
		if err != nil {
			return raw
		}
		return b
	}
	if ts := a.states[key]; ts != nil && ts.data != nil {
		next := *ts.data
		next.Metadata = updateMeta(next.Metadata)
		ts.data = &next
	}
	if t := a.threadByID(key); t != nil {
		t.Metadata = updateMeta(t.Metadata)
	}
}

// cmpACPAccountQuota looks up the compact quota badge, status color, and
// detailed tooltip for (agent, acc) from the sidebar's /api/quotas snapshot.
func (a *App) cmpACPAccountQuota(agent string, acc *api.AgentAccount) (badge string, ink ui.Color, tip string) {
	q := quotaMatchAccount(a.sb.quota.from[""], agent, acc)
	if q == nil {
		return "", ui.Color{}, ""
	}
	if _, b, c, ok := quotaCompactSummary(q); ok {
		return b, c, quotaDetailTooltip(q, time.Now())
	}
	return "", ui.Color{}, ""
}

// cmpACPAccountChip draws the compact account selector next to the model chip
// when the active ACP provider has extra accounts configured.
func (a *App) cmpACPAccountChip(c *ui.Context, p *theme.Palette, key string, m *api.CmpModel) {
	agent := a.cmpACPAgentKind(m)
	if agent == "" {
		return
	}
	accounts := a.cmpACPAccountsFor(agent)
	if len(accounts) == 0 {
		if a.cmp.acpAccountP.owner == key {
			a.cmp.acpAccountP.open = false
		}
		return
	}
	T := i18n.T
	defAvail, defEmail := a.cmpACPDefaultLogin(agent)
	activeID := a.cmpACPAccount(key, m)
	label := T("settings.providersUi.systemLogin", "System login")
	shortLabel := T("common.default", "Default")
	if defEmail != "" {
		label = a.displayAccountEmail(defEmail)
	}
	for _, x := range accounts {
		if x.ID == activeID {
			label, shortLabel = x.Name, x.Name
			break
		}
	}
	pop := &a.cmp.acpAccountP
	open := pop.open && pop.owner == key
	if !open && pop.owner == key {
		a.cmp.acpAccountQ = ""
	}
	fg := p.MutedForeground
	if activeID != "" || open {
		fg = p.Foreground.Alpha(0.85)
	}
	tip := T("herdr.launch.accountOf", "Account: {{name}}", "name", label)
	b := cmpAction(c.Key("acp-acct"), p, tip, false).Tooltip(tip)
	if b.Hovered() || open {
		fg = p.Foreground
	}
	if open {
		b.Background(rowHover(p))
	}
	fg = fadeColor(b, cmpACPAccountFg{}, fg, hoverDuration)
	b.Children(func() {
		ui.Icon(c, siProvUser).Size(12, 12).TextColor(fg).Shrink(0)
		ui.Text(c, shortLabel).FontSize(textXs).FontWeight(500).LineHeight(lhXs).TextColor(fg).
			SingleLine().Ellipsis("…").MaxWidth(96)
	})
	if b.Clicked() {
		if open {
			pop.open = false
		} else {
			pop.owner = key
			pop.open = true
			pop.top = true
			a.cmp.acpAccountQ = ""
		}
	}
	if pop.owner != key {
		return
	}
	totalMenuCount := len(accounts)
	if defAvail {
		totalMenuCount++
	}
	a.cmpCard(c, p, b, pop, 276, 6, func(_ ui.Element) {
		ui.Column(c.Key("acp-acct-menu")).Padding(4).Gap(1).Children(func() {
			if totalMenuCount > 6 {
				ui.Row(c.Key("search")).Margin(2, 4, 4, 4).Padding(0, 7).Height(26).Radius(radiusSm).
					Background(p.Muted.Alpha(0.45)).BorderWidth(1).BorderColor(p.Border.Alpha(0.6)).
					AlignItems(ui.Center).Gap(5).Children(func() {
					ui.Icon(c, luSearch).Size(12, 12).TextColor(p.MutedForeground).Shrink(0)
					ui.TextInputBase(c.Key("q"), &a.cmp.acpAccountQ).PlainSelection().TextColor(p.Foreground).
						Placeholder(T("sidebar.quota.search", "Search accounts...")).Grow(1).Height(24).
						Padding(3, 0).Background(ui.Transparent).BorderWidth(0).FontSize(textXs).LineHeight(lhXs)
				})
			}
			query := strings.ToLower(strings.TrimSpace(a.cmp.acpAccountQ))
			matches := func(name, email string) bool {
				if query == "" {
					return true
				}
				for _, f := range []string{name, email, a.displayAccountEmail(email)} {
					if f != "" && strings.Contains(strings.ToLower(f), query) {
						return true
					}
				}
				return false
			}
			row := func(rkey, name, sub, quota string, qColor ui.Color, qTip string, on bool, color ui.Color) bool {
				it := ui.ButtonBase(c.Key(rkey)).FillWidth().MinHeight(30).Padding(4, 8).Gap(6).Radius(7).AlignItems(ui.Center).Label(name)
				if qTip != "" {
					it.Tooltip(qTip)
				}
				if it.Hovered() {
					it.Background(hoverFill(p))
				}
				it.Children(func() {
					ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(1).Children(func() {
						ui.Text(c, name).FontSize(textSm).LineHeight(lhSm).TextColor(color).SingleLine().Ellipsis("…")
						if sub != "" {
							ui.Text(c, sub).FontSize(10.5).LineHeight(lhXs).TextColor(p.MutedForeground).SingleLine().Ellipsis("…")
						}
					})
					if quota != "" {
						ui.Row(c).Height(18).Shrink(0).Padding(0, 5).Radius(999).Background(qColor.Alpha(0.14)).AlignItems(ui.Center).Children(func() {
							ui.Text(c, quota).FontSize(10.5).FontWeight(500).LineHeight(lhXs).TextColor(qColor).NoWrap()
						})
					}
					op := float32(0)
					if on {
						op = 1
					}
					ui.Icon(c, siChCheck).Size(13, 13).Shrink(0).TextColor(p.Foreground).Opacity(op)
				})
				return it.Clicked()
			}
			pick := func(to string) {
				pop.open = false
				a.cmp.acpAccountQ = ""
				a.cmpSetACPAccount(key, agent, to)
			}
			renderItems := func() {
				shownAny := false
				ui.Column(c.Key("items")).Gap(1).Children(func() {
					if defAvail {
						title := T("settings.providersUi.systemLogin", "System login")
						if matches(title, defEmail) {
							shownAny = true
							qBadge, qCol, qTip := a.cmpACPAccountQuota(agent, nil)
							if row("default", title, a.displayAccountEmail(defEmail), qBadge, qCol, qTip, activeID == "", p.Foreground) {
								pick("")
							}
						}
					}
					for i := range accounts {
						x := accounts[i]
						if !matches(x.Name, x.Email) {
							continue
						}
						shownAny = true
						sub := a.displayAccountEmail(x.Email)
						if !x.SignedIn {
							sub = T("settings.general.accountSignsIn", "Signs in with its first chat")
						}
						qBadge, qCol, qTip := a.cmpACPAccountQuota(agent, &x)
						if row("a-"+x.ID, x.Name, sub, qBadge, qCol, qTip, activeID == x.ID, p.Foreground) {
							pick(x.ID)
						}
					}
					if !shownAny {
						ui.Text(c.Key("nomatch"), T("sidebar.quota.noMatch", "No matching accounts")).
							FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).TextAlign(ui.Center).Padding(10, 4)
					}
				})
			}
			if totalMenuCount > 6 {
				ui.Scroll(c.Key("acct-scroll")).MaxHeight(260).FillWidth().Children(renderItems)
			} else {
				renderItems()
			}
			ui.Row(c.Key("sep")).FillWidth().Padding(3, 4).Children(func() {
				ui.Box(c).Grow(1).Height(1).Background(p.Border.Alpha(.6))
			})
			if row("manage", T("herdr.launch.manageAccounts", "Manage accounts…"), "", "", ui.Color{}, "", false, p.MutedForeground) {
				pop.open = false
				a.showSettings("general", hdsAccountsAnchor)
			}
			if key != "" {
				ui.Text(c.Key("hint"), T("chat.acpAccount.switchHint", "Switching accounts keeps this conversation's context.")).
					FontSize(10.5).LineHeight(lhXs).TextColor(p.MutedForeground).Padding(4, 8, 2, 8).Wrap()
			}
		})
	})
}
