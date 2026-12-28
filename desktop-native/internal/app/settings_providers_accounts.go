package app

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/lazyre"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

var codexACPRe = lazyre.New(`(?i)codex-acp`)

func isCodexACP(command string, args []string) bool {
	if command == "codex-acp" {
		return true
	}
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(command, `\`, "/")))
	for _, ext := range []string{".cmd", ".exe", ".ps1"} {
		base = strings.TrimSuffix(base, ext)
	}
	if base == "codex-acp" {
		return true
	}
	return codexACPRe.MatchString(strings.Join(append([]string{command}, args...), " "))
}

// provACPAgentKind returns the AgentAccount kind ("claude", "codex", "agy")
// for an ACP provider, or "" when the provider has no isolated accounts.
func provACPAgentKind(prov *api.ProvConfig) string {
	if prov == nil || prov.Type != "acp" {
		return ""
	}
	switch {
	case isClaudeCodeACP(prov.AcpCommand, prov.AcpArgs):
		return "claude"
	case isCodexACP(prov.AcpCommand, prov.AcpArgs):
		return "codex"
	case isAgyACP(prov.AcpCommand):
		return "agy"
	default:
		return ""
	}
}

// quotaMatchAccount finds the entry in f matching (kind, acc).
// acc == nil matches the system CLI default login (q.Label == "").
func quotaMatchAccount(f *quotaFrom, kind string, acc *api.AgentAccount) *api.QuotaAccount {
	if f == nil || len(f.accounts) == 0 {
		return nil
	}
	for i := range f.accounts {
		q := &f.accounts[i]
		if quotaVendor(q) != kind {
			continue
		}
		if acc == nil {
			if q.Label == "" {
				return q
			}
			continue
		}
		if (q.Label != "" && strings.EqualFold(q.Label, acc.Name)) ||
			(acc.Email != "" && q.Account != "" && strings.EqualFold(q.Account, acc.Email)) {
			return q
		}
	}
	return nil
}

// provQuotaForAccount finds the /api/quotas entry matching (kind, acc).
func (a *App) provQuotaForAccount(kind string, acc *api.AgentAccount) *api.QuotaAccount {
	return quotaMatchAccount(a.quotaHere(), kind, acc)
}

// provACPAccountsSection shows the unified Accounts & Quota card for an ACP
// provider (Claude Code, Codex, or Antigravity) inside Settings → Providers.
// Returns true when it already covers per-account quota display (so callers
// skip rendering a redundant legacy quota box below).
func (a *App) provACPAccountsSection(c *ui.Context, p *theme.Palette, prov *api.ProvConfig) bool {
	kind := provACPAgentKind(prov)
	if kind == "" {
		return false
	}
	a.hdsAccountsAsk(false)
	s := &a.hds.accounts
	if !s.known || s.got.Off {
		return false
	}
	qf := a.quotaHere()
	var list []api.AgentAccount
	for _, x := range s.got.Accounts {
		if x.Agent == kind {
			list = append(list, x)
		}
	}
	defLogin := s.got.Defaults[kind]
	totalCount := len(list)
	if defLogin.SignedIn {
		totalCount++
	}
	if s.search == nil {
		s.search = map[string]string{}
	}
	if s.expanded == nil {
		s.expanded = map[string]bool{}
	}
	if s.expandAll == nil {
		s.expandAll = map[string]bool{}
	}
	query := strings.ToLower(strings.TrimSpace(s.search[kind]))
	matches := func(name, email string) bool {
		if query == "" {
			return true
		}
		for _, field := range []string{name, email, a.displayAccountEmail(email)} {
			if field != "" && strings.Contains(strings.ToLower(field), query) {
				return true
			}
		}
		return false
	}
	// With 1–2 accounts, expand quota bars by default so details are visible at
	// a glance; with 3+ accounts (e.g. 10–20), default to compact collapsible
	// rows so the Settings page stays crisp and scannable.
	defaultExpanded := totalCount <= 2
	isExpanded := func(rowKey string) bool {
		if v, ok := s.expanded[rowKey]; ok {
			return v
		}
		if s.expandAll[kind] {
			return true
		}
		return defaultExpanded
	}
	toggleExpanded := func(rowKey string) {
		s.expanded[rowKey] = !isExpanded(rowKey)
	}

	T := i18n.T
	brOaBox(c.Key("acp-accounts-"+prov.ID), p, false, 9.75, func() {
		// Card header: title + count pill on left; expand-all, mask toggle, refresh, Add on right.
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(sgIconX).Children(func() {
			ui.Row(c).Gap(sgIconX).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, siProvUser).Size(13, 13).TextColor(p.Foreground)
				ui.Text(c, T("settings.providersUi.acpAccounts", "Accounts")).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground)
				if totalCount > 0 {
					provBadge(c, p, itoa(totalCount), false)
				}
			})
			ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
				if totalCount >= 3 {
					expAll := s.expandAll[kind]
					expLbl := T("sidebar.quota.expandAll", "Expand all")
					expIcon := artFIChevronDown
					if expAll {
						expLbl = T("sidebar.quota.collapseAll", "Collapse all")
						expIcon = artFIChevronRight
					}
					eb := ui.ButtonBase(c.Key("exp-all")).Size(22.75, 22.75).Shrink(0).Radius(radiusSm).
						Justify(ui.Center).AlignItems(ui.Center).Label(expLbl).Tooltip(expLbl)
					if eb.Hovered() {
						eb.Background(rowHover(p))
					}
					eb.Children(func() { ui.Icon(c, expIcon).Size(12, 12).TextColor(p.MutedForeground) })
					if eb.Clicked() {
						s.expandAll[kind] = !expAll
						for k := range s.expanded {
							if strings.HasPrefix(k, kind+":") {
								delete(s.expanded, k)
							}
						}
					}
				}
				if totalCount > 0 {
					a.accountMaskButton(c, p, "mask-acp-"+kind)
					busy := qf != nil && qf.busy
					rb := ui.ButtonBase(c.Key("refresh-quota")).Size(22.75, 22.75).Shrink(0).Radius(radiusSm).
						Justify(ui.Center).AlignItems(ui.Center).Label(T("common.refresh", "Refresh")).
						Tooltip(T("settings.providersUi.refreshQuotasTitle", "Refresh quotas")).Disabled(busy)
					if rb.Hovered() && !busy {
						rb.Background(rowHover(p))
					}
					rb.Children(func() {
						if qf != nil && qf.spin {
							provSpinner(c, rb, brOaIRefreshCw, 11.375, p.MutedForeground)
						} else {
							ui.Icon(c, brOaIRefreshCw).Size(11.375, 11.375).TextColor(p.MutedForeground)
						}
					})
					if rb.Clicked() {
						a.hdsAccountsAsk(true)
						if qf != nil {
							a.quotaFetch(qf, true)
						}
					}
				}
				if sButton(c.Key("add-acp-account"), p, btnOutlineSm, T("settings.general.addAccount", "Add account…"), false).Clicked() {
					a.hdsOpenAddAccount(kind, true)
				}
			})
		})

		// Search filter appears automatically once the user has > 5 accounts.
		if totalCount > 5 {
			qVal := s.search[kind]
			ui.Row(c.Key("search")).FillWidth().Padding(0, 8).Height(28).Radius(radiusSm).
				Background(p.Muted.Alpha(0.4)).BorderWidth(1).BorderColor(p.Border.Alpha(0.6)).
				AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Icon(c, luSearch).Size(12, 12).TextColor(p.MutedForeground).Shrink(0)
				ui.TextInputBase(c.Key("q"), &qVal).PlainSelection().TextColor(p.Foreground).
					Placeholder(T("sidebar.quota.search", "Search accounts...")).Grow(1).Height(26).
					Padding(4, 0).Background(ui.Transparent).BorderWidth(0).FontSize(textXs).LineHeight(lhXs)
			})
			s.search[kind] = qVal
		}

		renderQuotaDetails := func(q *api.QuotaAccount) {
			if q == nil || len(q.Windows) == 0 {
				return
			}
			now := time.Now()
			ui.Box(c.Key("qsep")).FillWidth().Height(1).Margin(4, 0, 2, 0).Background(p.Border.Alpha(0.45))
			ui.Column(c.Key("qbars")).Gap(4).Padding(2, 2, 2, 22).Children(func() {
				group := ""
				for i, w := range quotaByGroup(q.Windows) {
					if w.Text != "" || w.Unlimited {
						continue
					}
					if w.Group != group {
						group = w.Group
						if group != "" {
							gt := ui.Text(c.Key(fmt.Sprintf("grp-%d", i)), group).
								FontSize(11).FontWeight(500).LineHeight(lhXs).TextColor(p.Foreground.Alpha(0.8))
							if i > 0 {
								gt.Margin(3, 0, 0, 0)
							}
						}
					}
					wCopy := w
					wCopy.Group = ""
					rem := max(0, min(100, 100-w.Used))
					ink := brOaQuotaColor(w.Used)
					ui.Row(c.Key(fmt.Sprintf("w-%d", i))).Height(18).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, gwQuotaWindowName(wCopy)).FontSize(11).LineHeight(lhXs).TextColor(p.MutedForeground).
							Width(72).Shrink(0).MaxLines(1).Ellipsis("…")
						ui.Row(c).Height(5).Grow(1).MinWidth(0).Radius(999).Background(p.Foreground.Alpha(0.08)).Clip().Children(func() {
							ui.Box(c).Height(5).Grow(float32(rem / 100)).Background(ink)
							ui.Box(c).Height(5).Grow(float32(1 - rem/100))
						})
						ui.Text(c, brOaClT("left", "{{pct}} left", "pct", brOaPct(math.Round(rem)))).
							FontSize(11).FontWeight(500).LineHeight(lhXs).TextColor(p.Foreground).Shrink(0).TextAlign(ui.End)
						if w.ResetsAt != "" {
							res := brOaClT("resetsAt", "resets {{time}}", "time", quotaResetTime(w.ResetsAt, now))
							full := brOaClT("resetsAt", "resets {{time}}", "time", brOaResetTime(w.ResetsAt, now))
							rt := ui.Text(c, res).FontSize(11).LineHeight(lhXs).TextColor(p.MutedForeground).Shrink(0)
							if full != res {
								rt.Tooltip(full)
							}
						}
					})
				}
			})
		}

		renderAccountCard := func(rowKey, title, email, dirTip string, signedIn, isDefault bool, acc *api.AgentAccount, q *api.QuotaAccount) {
			hasQuota := q != nil && len(q.Windows) > 0
			exp := hasQuota && isExpanded(rowKey)
			card := ui.Column(c.Key("card-" + rowKey)).FillWidth().Padding(6, 8).Gap(2).Radius(8).
				Background(p.Muted.Alpha(0.24)).BorderWidth(1).BorderColor(p.Border.Alpha(0.45))
			card.Children(func() {
				ui.Row(c).MinHeight(26).AlignItems(ui.Center).Gap(6).Children(func() {
					// Clickable left/middle area toggles quota details when quota exists.
					leftBtn := ui.ButtonBase(c.Key("head")).Grow(1).Shrink(1).MinWidth(0).Gap(6.5).AlignItems(ui.Center).
						Padding(2, 2).Radius(radiusSm).Label(title)
					if hasQuota && leftBtn.Hovered() {
						leftBtn.Background(rowHover(p))
					}
					if hasQuota && !exp {
						if tip := quotaDetailTooltip(q, time.Now()); tip != "" {
							leftBtn.Tooltip(tip)
						}
					} else if dirTip != "" {
						leftBtn.Tooltip(dirTip)
					}
					leftBtn.Children(func() {
						if hasQuota {
							ch := artFIChevronRight
							if exp {
								ch = artFIChevronDown
							}
							ui.Icon(c, ch).Size(11, 11).TextColor(p.MutedForeground).Shrink(0)
						}
						hdsAgentMark(c, p, kind, false, false)
						ui.Text(c, title).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground).
							NoWrap().Shrink(0)
						who := a.displayAccountEmail(email)
						if !signedIn && !isDefault {
							who = T("settings.general.accountSignsIn", "Signs in with its first chat")
						}
						if who != "" {
							ui.Text(c, who).Grow(1).Shrink(1).MinWidth(0).FontSize(textXs).LineHeight(lhXs).
								TextColor(p.MutedForeground).SingleLine().Ellipsis("…")
						}
					})
					if hasQuota && leftBtn.Clicked() {
						toggleExpanded(rowKey)
					}

					// Compact quota pill (when collapsed or always as a clean glance)
					if hasQuota && !exp {
						if pct, badge, ink, ok := quotaCompactSummary(q); ok {
							ui.Row(c.Key("qpill")).Height(20).Shrink(0).Gap(5).AlignItems(ui.Center).Padding(0, 6).Radius(999).
								Background(p.Background.Alpha(0.65)).BorderWidth(1).BorderColor(p.Border.Alpha(0.45)).Children(func() {
								ui.Row(c).Width(36).Height(3.5).Radius(999).Background(p.Foreground.Alpha(0.1)).Clip().Children(func() {
									ui.Box(c).Height(3.5).Grow(float32(pct / 100)).Background(ink)
									ui.Box(c).Height(3.5).Grow(float32(1 - pct/100))
								})
								ui.Text(c, badge).FontSize(11).FontWeight(500).LineHeight(lhXs).TextColor(p.Foreground).NoWrap()
							})
						}
					}

					// Right actions
					if isDefault {
						ui.Text(c, "CLI").Shrink(0).FontSize(10.5).LineHeight(lhXs).TextColor(p.MutedForeground).Padding(0, 4)
					} else if acc != nil {
						ui.Row(c.Key("do")).Gap(1.625).Shrink(0).AlignItems(ui.Center).Children(func() {
							if !acc.SignedIn {
								lbl := T("settings.general.accountSignIn", "Sign in")
								busy := s.signingIn != ""
								if s.signingIn == acc.ID {
									lbl = T("settings.general.accountSigningIn", "Signing in…")
								}
								if sButton(c.Key("signin"), p, btnOutlineSm, lbl, busy).Clicked() {
									a.hdsAccountSignIn(*acc)
								}
							}
							if sIconButton(c, p, hdsIPencil, T("settings.general.renameAccount", "Rename account"), 24, 24).Clicked() {
								s.open, s.edit, s.agent, s.lockAgent, s.name, s.dir, s.err = true, acc.ID, acc.Agent, true, acc.Name, acc.Dir, ""
							}
							if sIconButton(c, p, hdsITrash2, T("settings.general.removeAccount", "Remove account"), 24, 24).Clicked() {
								s.removing, s.remove = true, *acc
							}
						})
					}
				})
				if exp {
					renderQuotaDetails(q)
				}
			})
		}

		if totalCount == 0 {
			ui.Text(c.Key("empty"), T("settings.providersUi.noAcpAccounts", "No accounts added yet.")).
				FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Padding(sgTextY, 0)
		} else {
			buildList := func() {
				shownAny := false
				ui.Column(c.Key("rows")).Gap(6).Children(func() {
					if defLogin.SignedIn {
						title := T("settings.providersUi.systemLogin", "System login")
						if matches(title, defLogin.Email) {
							shownAny = true
							renderAccountCard(kind+":default", title, defLogin.Email, "", true, true, nil, a.provQuotaForAccount(kind, nil))
						}
					}
					for i := range list {
						x := list[i]
						if !matches(x.Name, x.Email) {
							continue
						}
						shownAny = true
						renderAccountCard(kind+":"+x.ID, x.Name, x.Email, x.Dir, x.SignedIn, false, &x, a.provQuotaForAccount(kind, &x))
					}
					if !shownAny {
						ui.Text(c.Key("nomatch"), T("sidebar.quota.noMatch", "No matching accounts")).
							FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).TextAlign(ui.Center).Padding(10, 0)
					}
				})
			}
			// Keep the provider page height bounded when there are many accounts.
			if totalCount > 5 {
				ui.Scroll(c.Key("acct-scroll")).MaxHeight(360).FillWidth().Children(buildList)
			} else {
				buildList()
			}
		}
		provHintText(c, p, T("settings.providersUi.acpAccountsHint",
			"Each account uses its own isolated login and settings. Switch accounts anytime in the chat composer without losing context."))
	})
	return true
}
