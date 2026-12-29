package app

// Settings → General → Coding agents: the coding agents this computer has,
// each with a check, and the ones Alma can install, each with Install
// (X: @heyiwei5). It is herdr's own detection and install
// (/api/herdr/agents, /api/herdr/agents/install), so what shows as
// installed here is what a new tab can start, and an install shows its
// progress here and in the agents' setup card alike. An Alma that knows
// their versions says them too, and updates them (hds_agent_updates.go).

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// hdsAgentsAnchor is the row's anchor, for search and the New Tab menu.
const hdsAgentsAnchor = "settings-general-coding-agents"

// hdsAgentsLine is one agent in the list.
type hdsAgentsLine struct {
	kind      herdr.AgentKind
	title     string
	installed bool
	// job is this run's install or update of it, if any.
	job *herdr.AgentInstall

	// version is the installed one, "" when unknown; latest is the one it
	// can be updated to.
	version, latest string
	// daemon 是 Codex 共享 app-server daemon 的状态，只有 Codex 行会带。
	daemon *api.AgentDaemon
}

// hdsAgentsLines is st's agents for the list, in menu order: the installed
// ones and the ones Alma can install. nil when the host can't tell (not
// read yet, or an older Alma).
func hdsAgentsLines(st herdr.State) []hdsAgentsLine {
	if st.Installed == nil && st.Installable == nil {
		return nil
	}
	var out []hdsAgentsLine
	for _, k := range herdr.AgentKinds {
		l := hdsAgentsLine{kind: k.Kind, title: k.Title, installed: slices.Contains(st.Installed, k.Kind)}
		for i := range st.Setup.Agents {
			if st.Setup.Agents[i].Kind == k.Kind {
				j := st.Setup.Agents[i]
				l.job = &j
			}
		}
		if l.job != nil && l.job.Phase == "installed" {
			l.installed = true // before the next look at the computer says so
		}
		if l.installed && l.job != nil && l.job.Phase == "failed" {
			l.job = nil // installed some other way since
		}
		if !l.installed && l.job == nil && !slices.Contains(st.Installable, k.Kind) {
			continue
		}
		out = append(out, l)
	}
	return out
}

// hdsAgentsMissing is whether Alma can install an agent st doesn't have.
func hdsAgentsMissing(st herdr.State) bool {
	for _, l := range hdsAgentsLines(st) {
		if !l.installed {
			return true
		}
	}
	return false
}

// hdsAgentsSetting draws the Coding agents row for this computer; nothing
// when its Alma can't tell which agents it has.
func (a *App) hdsAgentsSetting(c *ui.Context, p *theme.Palette) {
	o := &a.hds.ob
	o.init()
	var store *herdr.Store
	if !a.rcRemote() {
		if a.hds.reg == nil {
			return
		}
		if store, _ = a.hdsWatch(herdr.LocalHostID); store == nil {
			return
		}
		// Looked at afresh each time Settings shows it: one installed in a
		// terminal since shows without restarting Alma.
		if now := time.Now(); now.Sub(o.listAsked) > 30*time.Second {
			o.listAsked = now
			store.RefreshAgents()
		}
	}
	a.hdsVersionsAsk(store != nil && store.State().Setup.AgentsBusy())
	lines := hdsVersionLines(a.hds.versions.list)
	install := func(k herdr.AgentKind) { a.hdsAgentsUpdate(string(k)) }
	if len(lines) == 0 {
		if store == nil {
			return
		}
		lines = hdsAgentsLines(store.State())
		install = func(k herdr.AgentKind) {
			a.hdsOnboardRun(herdr.LocalHostID+"/"+string(k), func(ctx context.Context) error { return store.InstallAgent(ctx, k) })
		}
	}
	if len(lines) == 0 {
		return
	}
	busy := func(k herdr.AgentKind) bool { return o.busy[herdr.LocalHostID+"/"+string(k)] }
	daemonUpdate := func(force bool) { a.hdsCodexDaemonUpdate(force) }
	daemonAsk := func() { a.hds.versions.daemonAsk = true }
	row := sRowSpec{
		title: i18n.T("settings.general.codingAgents", "Coding agents"),
		below: func() { hdsAgentsList(c, p, lines, busy, install, daemonAsk) },
	}
	if old := hdsAgentsOutdated(lines); len(old) > 1 {
		row.control = func() {
			if sButton(c.Key("update-agents"), p, btnOutlineSm, i18n.T("settings.general.updateAgents", "Update all"), false).Clicked() {
				a.hdsAgentsUpdate(old...)
			}
		}
	}
	a2Mark(c, p, hdsAgentsAnchor, sRowOf(c.Key("coding-agents"), p, row))

	var codexDaemon *api.AgentDaemon
	for _, l := range lines {
		if l.kind == "codex" {
			codexDaemon = l.daemon
			break
		}
	}
	v := &a.hds.versions
	if codexDaemon != nil && ((codexDaemon.Outdated && codexDaemon.CanUpdate) || codexDaemon.CanRetry) {
		title := i18n.T("settings.general.codexDaemonUpdateTitle", "Update Codex daemon?")
		desc := i18n.T("settings.general.codexDaemonUpdateWarningNoSessions", "Restarting the shared daemon may interrupt active Codex work in other Codex clients. Continue?")
		if codexDaemon.Sessions > 0 {
			desc = i18n.T("settings.general.codexDaemonUpdateWarning", "Restarting the shared daemon will interrupt {{count}} open Codex sessions and may also interrupt other Codex clients. Continue?", "count", fmt.Sprint(codexDaemon.Sessions))
		}
		g3AlertDialog(c, p, "codex-daemon-update", &v.daemonPres, v.daemonAsk, func() { v.daemonAsk = false }, title, desc, func() {
			if g3AlertButton(c.Key("cancel"), p, false, i18n.T("common.cancel", "Cancel")).Clicked() {
				v.daemonAsk = false
			}
			if g3AlertButton(c.Key("confirm"), p, true, i18n.T("settings.general.codexDaemonUpdateAnyway", "Update anyway")).Clicked() {
				v.daemonAsk = false
				daemonUpdate(true)
			}
		})
	} else {
		v.daemonAsk = false
	}
}

// hdsAgentsOutdated is the kinds that can be updated and aren't being.
func hdsAgentsOutdated(lines []hdsAgentsLine) []string {
	var out []string
	for _, l := range lines {
		if codexDaemonBusy(l) {
			continue
		}
		if l.latest != "" && (l.job == nil || !hdsJobBusy(l.job)) {
			out = append(out, string(l.kind))
		}
	}
	return out
}

func hdsJobBusy(j *herdr.AgentInstall) bool { return j.Busy() || j.Phase == "updating" }

func codexDaemonBusy(l hdsAgentsLine) bool {
	return l.kind == "codex" && l.daemon != nil && l.daemon.Busy()
}

// hdsAgentsList 按顺序绘制编码智能体：名称、版本、更新状态与操作按钮；Codex 行下方额外显示共享 daemon 状态与更新入口。
func hdsAgentsList(c *ui.Context, p *theme.Palette, lines []hdsAgentsLine, busy func(herdr.AgentKind) bool, install func(herdr.AgentKind), daemonAsk func()) {
	if daemonAsk == nil {
		daemonAsk = func() {}
	}
	ui.Column(c.Key("hds-agents")).Children(func() {
		for _, l := range lines {
			l := l
			working := busy(l.kind) || (l.job != nil && hdsJobBusy(l.job))
			failed := !working && l.job != nil && l.job.Phase == "failed"
			ui.Row(c.Key("hds-agent-" + string(l.kind))).MinHeight(30).AlignItems(ui.Center).Gap(8.125).Children(func() {
				hdsAgentMark(c, p, string(l.kind), false, !l.installed)
				fg := p.Foreground
				if !l.installed {
					fg = p.MutedForeground
				}
				ui.Text(c, l.title).Grow(1).Shrink(1).MinWidth(0).FontSize(textSm).LineHeight(lhSm).TextColor(fg).TextAlign(ui.Start).MaxLines(1).Ellipsis("…")
				quiet := func(s string) {
					ui.Text(c, s).Shrink(0).Font(theme.FontMono).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).NoWrap()
				}
				word := func(s string) {
					ui.Text(c, s).Shrink(0).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).NoWrap()
				}
				switch {
				case working:
					if j := l.job; j != nil && j.Step == "download" && j.Progress >= 0 {
						quiet(fmt.Sprintf("%d%%", int(j.Progress*100)))
					} else {
						word(hdsJobStatus(l.job))
					}
					hdsSpin(ui.Icon(c, hdsILoader2).Size(13, 13).Shrink(0).TextColor(p.MutedForeground))
				case failed:
					head, _ := hdsOnboardFailure(l.job.Code, l.title)
					t := ui.Text(c, head).Shrink(1).MinWidth(0).FontSize(textXs).LineHeight(lhXs).TextColor(p.Destructive).MaxLines(1).Ellipsis("…")
					if l.job.Error != "" {
						t.Tooltip(l.job.Error)
					}
					if sButton(c.Key("retry-"+string(l.kind)), p, btnOutlineSm, i18n.T("herdr.onboard.retry", "Try again"), false).Shrink(0).Clicked() {
						install(l.kind)
					}
				case l.latest != "" && codexDaemonBusy(l):
					quiet(hdsVersionText(l))
				case l.latest != "":
					quiet(hdsVersionText(l))
					if sButton(c.Key("update-"+string(l.kind)), p, btnOutlineSm, i18n.T("settings.general.updateAgent", "Update"), false).Shrink(0).Clicked() {
						install(l.kind)
					}
				case l.installed:
					if l.version != "" {
						quiet(l.version)
					}
					ui.Icon(c, hdsICheck).Size(13, 13).Shrink(0).TextColor(p.MutedForeground)
				default:
					if sButton(c.Key("install-"+string(l.kind)), p, btnOutlineSm, i18n.T("settings.general.installAgent", "Install"), false).Shrink(0).Clicked() {
						install(l.kind)
					}
				}
			})
			if l.kind == "codex" && l.daemon != nil {
				hdsCodexDaemonRow(c, p, l, daemonAsk)
			}
		}
	})
}

// hdsCodexDaemonRow 在 Codex 行下方显示共享 daemon 的版本、状态和同步按钮。
func hdsCodexDaemonRow(c *ui.Context, p *theme.Palette, l hdsAgentsLine, ask func()) {
	d := l.daemon
	if d == nil {
		return
	}
	quiet := func(s string) {
		ui.Text(c, s).Shrink(0).Font(theme.FontMono).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).NoWrap()
	}
	word := func(s string) {
		ui.Text(c, s).Shrink(0).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).NoWrap()
	}
	label := func() string {
		if d.Version != "" {
			return i18n.T("settings.general.codexDaemonVersion", "Daemon {{version}}", "version", d.Version)
		}
		return i18n.T("settings.general.codexDaemon", "Codex daemon")
	}
	versionText := func() string {
		if d.Version != "" && d.CliVersion != "" && d.Version != d.CliVersion {
			return i18n.T("settings.general.codexDaemonVersion", "Daemon {{version}}", "version", d.Version+" → "+d.CliVersion)
		}
		return label()
	}
	trigger := func() {
		ask()
	}
	ui.Row(c.Key("hds-codex-daemon")).MinHeight(24).AlignItems(ui.Center).Gap(8.125).Children(func() {
		ui.Box(c).Width(18).Shrink(0)
		switch {
		case d.Code == "probe":
			quiet(i18n.T("settings.general.codexDaemon", "Codex daemon"))
			status := ui.Text(c, i18n.T("settings.general.codexDaemonVersionUnknown", "Couldn't read daemon version")).Shrink(0).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).NoWrap()
			if d.Error != "" {
				status.Tooltip(d.Error)
			}
		case d.Busy():
			quiet(label())
			status := i18n.T("settings.general.agentQueued", "Waiting")
			if d.Phase == "updating" {
				status = i18n.T("settings.general.agentUpdating", "Updating")
			}
			word(status)
			hdsSpin(ui.Icon(c, hdsILoader2).Size(13, 13).Shrink(0).TextColor(p.MutedForeground))
		case d.Phase == "failed":
			quiet(label())
			t := ui.Text(c, i18n.T("settings.general.codexDaemonUpdateFailed", "Daemon update failed")).Shrink(1).MinWidth(0).FontSize(textXs).LineHeight(lhXs).TextColor(p.Destructive).MaxLines(1).Ellipsis("…")
			if d.Error != "" {
				t.Tooltip(d.Error)
			}
			if d.CanUpdate || d.CanRetry {
				if sButton(c.Key("retry-codex-daemon"), p, btnOutlineSm, i18n.T("herdr.onboard.retry", "Try again"), false).Shrink(0).Clicked() {
					trigger()
				}
			} else if d.Outdated || l.latest != "" {
				word(i18n.T("settings.general.updateCodexFirst", "Update Codex first"))
			}
		case d.Outdated && d.CanUpdate:
			quiet(versionText())
			if sButton(c.Key("update-codex-daemon"), p, btnOutlineSm, i18n.T("settings.general.updateCodexDaemon", "Update daemon"), false).Shrink(0).Clicked() {
				trigger()
			}
		case d.Outdated && !d.CanUpdate:
			quiet(versionText())
			word(i18n.T("settings.general.updateCodexFirst", "Update Codex first"))
		case !d.Running:
			word(i18n.T("settings.general.codexDaemonNotRunning", "Daemon not running"))
		case d.Version == "":
			quiet(i18n.T("settings.general.codexDaemon", "Codex daemon"))
			word(i18n.T("settings.general.codexDaemonVersionUnknown", "Couldn't read daemon version"))
		case d.CliVersion == "":
			quiet(label())
			word(i18n.T("settings.general.codexVersionUnknown", "Couldn't read Codex version"))
		default:
			quiet(label())
			ui.Icon(c, hdsICheck).Size(13, 13).Shrink(0).TextColor(p.MutedForeground)
		}
	})
}
