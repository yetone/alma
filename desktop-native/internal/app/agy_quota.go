package app

import (
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/lazyre"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// agyQuotaState is what `agy usage` last said: each model group's
// five-hour and weekly limits, shown under an Antigravity ACP provider as
// the Claude Pro/Max card shows its quota (Discord: GuanM).
type agyQuotaState struct {
	profile string
	scope   string
	at      time.Time
	asked   bool
	loading bool
	failed  bool
	windows []api.AgyUsageWindow
}

// isAgyACP is electron/acp-launch.ts isAgyCommand: agy itself (agy acp) or
// the older agy-acp adapter.
func isAgyACP(command string) bool {
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(command, `\`, "/")))
	for _, ext := range []string{".cmd", ".exe", ".ps1"} {
		base = strings.TrimSuffix(base, ext)
	}
	return base == "agy" || base == "agy-acp"
}

func (a *App) agyQuotaFetch(s *agyQuotaState) {
	if a.client == nil || s.loading {
		return
	}
	s.asked, s.loading = true, true
	client, ctx := a.client, a.ctx
	go func() {
		w, err := client.AgyUsage(ctx, s.profile)
		a.update(func() {
			s.at = time.Now()
			s.loading = false
			s.failed = err != nil || len(w) == 0
			if s.failed && runtime.GOOS == "windows" {
				s.windows = nil
			} else if !s.failed {
				s.windows = w
			}
		})
	}()
}

// agyQuotaWindowLabel names a row: "Gemini Models · 5-hour".
func agyQuotaWindowLabel(w api.AgyUsageWindow) string {
	win := w.Window
	switch win {
	case "fiveHour":
		win = brOaClT("fiveHour", "5-hour")
	case "weekly":
		win = brOaClT("weekly", "Weekly")
	}
	return w.Group + " · " + win
}

// Keep each in-flight read attached to the settings that started it. Even
// an edit of the same provider must not paint the previous login's limits.
func (st *provState) agyAccountQuota(prov *api.ProvConfig) *agyQuotaState {
	if runtime.GOOS != "windows" {
		return &st.agyQuota
	}
	// On Windows even a differently cased home override can change the
	// login. If the server can't identify it, never query the default.
	var homes []string
	for k, v := range prov.AcpEnv {
		switch strings.ToUpper(k) {
		case "HOME", "USERPROFILE", "GEMINI_HOME", "AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "AGY_ACP_FORCE_FILE_STORAGE":
			homes = append(homes, k+"="+v)
		}
	}
	args := strings.Join(prov.AcpArgs, "\x00")
	if len(homes) == 0 && !strings.Contains(args, "-gemini-dir") && !strings.Contains(args, "-app-data-dir") {
		return &st.agyQuota
	}
	if st.agyByID == nil {
		st.agyByID = map[string]*agyQuotaState{}
	}
	slices.Sort(homes)
	scope := strings.Join([]string{prov.AcpCommand, args, strings.Join(homes, "\x00")}, "\x00")
	s := st.agyByID[prov.ID]
	if s == nil || s.scope != scope {
		s = &agyQuotaState{profile: prov.ID, scope: scope}
		st.agyByID[prov.ID] = s
	}
	return s
}

func acpQuotaHeader(c *ui.Context, p *theme.Palette, loading bool) (refresh bool) {
	ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
		ui.Text(c, brOaClT("usageQuota", "Usage Quota")).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground)
		rb := ui.ButtonBase(c.Key("refresh")).Size(22.75, 22.75).Radius(swCardRadius).Justify(ui.Center).AlignItems(ui.Center).
			Label(i18n.T("common.refresh", "Refresh")).Disabled(loading)
		if rb.Hovered() && !loading {
			rb.Background(rowHover(p))
		}
		if loading {
			rb.Opacity(0.5)
		}
		rb.Children(func() {
			if loading {
				provSpinner(c, rb, brOaIRefreshCw, 11.375, p.Foreground)
			} else {
				ui.Icon(c, brOaIRefreshCw).Size(11.375, 11.375).TextColor(p.Foreground)
			}
		})
		refresh = rb.Clicked()
	})
	return refresh
}

// Let the reset wrap in narrow cards. The bar tracks the allowance left.
func acpQuotaWindow(c *ui.Context, p *theme.Palette, label, figure, reset string, left float64) {
	ui.Column(c).Gap(sgTight).Children(func() {
		r := ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(sgIconX)
		if runtime.GOOS == "windows" {
			r.Wrap()
		}
		r.Children(func() {
			ui.Text(c, label).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…").Shrink(1).MinWidth(0)
			ui.Row(c).Shrink(0).Gap(sgIconX).AlignItems(ui.Center).Children(func() {
				color := p.Foreground
				if runtime.GOOS == "windows" && left <= 0 {
					color = brOaRed500
				}
				ui.Text(c, figure).FontSize(textXs).FontWeight(500).LineHeight(lhXs).TextColor(color)
				if reset != "" {
					now := time.Now()
					full := brOaClT("resetsAt", "resets {{time}}", "time", brOaResetTime(reset, now))
					at := full
					if t, err := time.Parse(time.RFC3339Nano, reset); runtime.GOOS == "windows" && err == nil && t.After(now) {
						at = brOaClT("resetsIn", "resets in {{time}}", "time", snoozeCountdown(t, now))
					}
					txt := ui.Text(c, at).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground)
					if at != full {
						txt.Tooltip(full)
					}
				}
			})
		})
		left = max(0, min(100, left))
		frac := float32(left / 100)
		ui.Row(c).Height(6.5).Radius(999).Background(p.Primary.Alpha(0.2)).Clip().Children(func() {
			ui.Box(c).Height(6.5).Grow(frac).Background(brOaQuotaColor(100 - left))
			ui.Box(c).Height(6.5).Grow(1 - frac)
		})
	})
}

// Codex already has a reader for the sidebar (local records and
// account/rateLimits/read). Use its cache, reset times and refresh control.
func (a *App) codexQuotaBox(c *ui.Context, p *theme.Palette, prov *api.ProvConfig) {
	if runtime.GOOS != "windows" || prov.ID != "codex-acp" || prov.AcpAPIProviderID != "" || !prov.Enabled {
		return
	}
	// The sidebar knows local subscriptions, not API keys or a home
	// overridden by this provider.
	if prov.AcpAuthMethodID != "" && prov.AcpAuthMethodID != "chatgpt" {
		return
	}
	for k, v := range prov.AcpEnv {
		switch strings.ToUpper(k) {
		case "OPENAI_API_KEY", "CODEX_API_KEY", "CODEX_HOME":
			if v != "" {
				return
			}
		}
	}
	f := a.localQuotas()
	if f == nil || f.off {
		return
	}
	brOaBox(c.Key("codex-quota"), p, false, 9.75, func() {
		if acpQuotaHeader(c, p, f.busy) {
			a.quotaFetch(f, true)
		}
		found := false
		for _, q := range f.accounts {
			if q.Provider != "codex" || len(q.Windows) == 0 {
				continue
			}
			found = true
			ui.Column(c.Key("codex-" + q.ID)).Gap(sgCardListGap).Children(func() {
				if q.Label != "" || q.Plan != "" || q.AsOf != "" {
					title := strings.TrimSuffix(quotaName(&q)+" · "+q.Plan, " · ")
					if q.AsOf != "" {
						title += " · " + gwQuotaT("asOf", "as of {{time}}", "time", brOaResetTime(q.AsOf, time.Now()))
					}
					provHintText(c, p, title).Wrap()
				}
				for i, w := range q.Windows {
					if w.Unlimited || w.Text != "" {
						provHintText(c, p, gwQuotaWindowName(w)+" · "+gwQuotaWindowLeft(w)).Wrap()
						continue
					}
					acpQuotaWindow(c.Key(i), p, gwQuotaWindowName(w), gwQuotaWindowLeft(w), w.ResetsAt, 100-w.Used)
				}
			})
		}
		if !found {
			msg := brOaClT("codexQuotaEmpty", "No Codex limits available. Check your Codex sign-in and refresh.")
			if f.busy || f.pending {
				msg = brOaClT("loadingQuota", "Loading quota...")
			}
			provHintText(c, p, msg).Wrap()
		}
	})
}

func (a *App) agyQuotaBox(c *ui.Context, p *theme.Palette, st *provState, prov *api.ProvConfig) {
	if prov == nil || !isAgyACP(prov.AcpCommand) {
		return
	}
	s := st.agyAccountQuota(prov)
	if s.profile != "" && !prov.Enabled {
		return
	}
	// provPatch performs an optimistic edit. Until its PUT has completed the
	// server still knows the previous account under this same ID.
	_, updating := st.updating[prov.ID]
	saving := s.profile != "" && updating
	if !saving && (!s.asked || runtime.GOOS == "windows" && !s.at.IsZero() && time.Since(s.at) > 5*time.Minute) {
		a.agyQuotaFetch(s)
	}
	brOaBox(c.Key("agy-quota"), p, false, 9.75, func() {
		if acpQuotaHeader(c, p, s.loading || saving) && !saving {
			a.agyQuotaFetch(s)
		}
		switch {
		case len(s.windows) > 0:
			ui.Column(c.Key("rows")).Gap(sgCardListGap).Children(func() {
				for i, w := range s.windows {
					figure := brOaClT("left", "{{pct}} left", "pct", brOaPct(w.Remaining))
					acpQuotaWindow(c.Key(fmt.Sprint("q", i)), p, agyQuotaWindowLabel(w), figure, w.ResetsAt, w.Remaining)
				}
			})
		case s.loading || saving:
			r := ui.Row(c.Key("qload")).Padding(sgIconX, 0).Gap(sgIconX).AlignItems(ui.Center)
			r.Children(func() {
				provSpinner(c, r, brOaILoaderCircle, 13, p.MutedForeground)
				ui.Text(c, brOaClT("loadingQuota", "Loading quota...")).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground)
			})
		default:
			msg := brOaClT("agyQuotaFailed", "Couldn't read agy usage.")
			if s.profile != "" {
				msg = brOaClT("agyProfileFailed", "Couldn’t read this account’s quota. Check its agy profile and sign-in, then refresh.")
			}
			ui.Text(c.Key("qfail"), msg).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Padding(sgTextY, 0).Wrap()
		}
	})
}

// ccQuotaState is the Claude Pro/Max quota shown under a Claude Code ACP
// provider: Claude Code signs in with the same account, and the quota
// endpoint reads the CLI's login first (Discord: xiaoyumuxi).
type ccQuotaState struct {
	asked   bool
	loading bool
	quota   *api.BrOaClaudeQuota
}

var claudeCodeACPRe = lazyre.New(`(?i)claude-(?:code|agent)-acp|acp-extension-claude`)

// isClaudeCodeACP is electron/acp-context-window.ts isClaudeCodeAcp.
func isClaudeCodeACP(command string, args []string) bool {
	if command == "claude-code-acp" {
		return true
	}
	return claudeCodeACPRe.MatchString(strings.Join(append([]string{command}, args...), " "))
}

func (a *App) ccQuotaFetch(s *ccQuotaState) {
	if a.client == nil || s.loading {
		return
	}
	s.asked, s.loading = true, true
	client, ctx := a.client, a.ctx
	go func() {
		q, err := client.BrOaClaudeQuotaGet(ctx)
		a.update(func() {
			s.loading = false
			s.quota = nil
			if err == nil && (q.FiveHour != nil || q.SevenDay != nil) {
				s.quota = &q
			}
		})
	}()
}

func (a *App) ccQuotaBox(c *ui.Context, p *theme.Palette, st *provState, prov *api.ProvConfig) {
	if prov == nil || !isClaudeCodeACP(prov.AcpCommand, prov.AcpArgs) {
		return
	}
	s := &st.ccQuota
	if !s.asked {
		a.ccQuotaFetch(s)
	}
	brOaClQuotaBox(c.Key("cc-quota"), p, s.quota, s.loading, func() { a.ccQuotaFetch(s) })
}
