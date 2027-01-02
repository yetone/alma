package app

// The agents' first run for someone who has never heard of herdr: opening
// the agents of a computer without Herdr Core shows a card that lists what
// it takes — Herdr Core, and Claude Code beside it when the computer has no
// coding agent — and one button installs that and nothing else. Until it is
// pressed nothing is downloaded, on this computer or another (postmortem
// 865). The same list then shows each step's progress. A failure says in
// plain words what went wrong, and hands over everything a report needs:
// Try again, Copy details, and Report, which opens a prefilled issue.

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// hdsOnboardState is the setup card's own state, per host.
type hdsOnboardState struct {
	// busy: hosts with a setup request under way (before /ws/herdr says);
	// asked: the coding agents it asked for.
	busy  map[string]bool
	asked map[string][]herdr.AgentKind
	// err: a request that failed before the host's Alma could say why
	// (it couldn't be reached).
	err map[string]string
	// open: the failures whose installer output is unfolded.
	open map[string]bool
	// copied: when Copy details was last pressed, per failure.
	copied map[string]time.Time
	// listAsked: when Settings last asked which agents this computer has
	// (hds_agents_setting.go).
	listAsked time.Time
}

func (o *hdsOnboardState) init() {
	if o.busy == nil {
		o.busy, o.asked = map[string]bool{}, map[string][]herdr.AgentKind{}
		o.err, o.open, o.copied = map[string]string{}, map[string]bool{}, map[string]time.Time{}
	}
}

// hdsAgentTitle is a kind's name as the menus show it.
func hdsAgentTitle(k herdr.AgentKind) string {
	for _, i := range herdr.AgentKinds {
		if i.Kind == k {
			return i.Title
		}
	}
	return string(k)
}

// hdsOnboardRun sends a setup request for the host off the UI thread,
// keeping it busy until the answer.
func (a *App) hdsOnboardRun(hostID string, call func(context.Context) error) {
	o := &a.hds.ob
	o.init()
	if o.busy[hostID] {
		return
	}
	o.busy[hostID] = true
	delete(o.err, hostID)
	go func() {
		err := call(context.Background())
		if err != nil {
			log.Printf("herdr: setting up %s: %v", hostID, err)
		}
		a.update(func() {
			delete(o.busy, hostID)
			delete(o.asked, hostID)
			if err != nil && strings.Contains(err.Error(), "dial") {
				o.err[hostID] = err.Error()
			}
		})
	}()
}

// hdsOnboardAgents is the coding agents a host's setup installs beside
// Herdr Core: Claude Code when Herdr Core isn't installed and the host has
// no coding agent. Empty, never nil: Onboard(nil) leaves the choice to the
// host's Alma, which could install what the card never named.
func hdsOnboardAgents(st herdr.State) []herdr.AgentKind {
	if st.Setup.Phase == herdr.SetupMissing && st.Installed == nil && slices.Contains(st.Installable, "claude") {
		return []herdr.AgentKind{"claude"}
	}
	return []herdr.AgentKind{}
}

// hdsOnboardStart installs what the card lists.
func (a *App) hdsOnboardStart(sel hdsSel) {
	o, store, agents := &a.hds.ob, sel.Store, hdsOnboardAgents(sel.State)
	o.init()
	if !o.busy[sel.Host.ID] {
		o.asked[sel.Host.ID] = agents
	}
	a.hdsOnboardRun(sel.Host.ID, func(ctx context.Context) error { return store.Onboard(ctx, agents) })
}

// hdsOnboardCard stands in for the agents while herdr is offline and the
// host's Alma can set up Herdr Core, or above them while coding agents
// install (or failed to). False when there is nothing to show.
func (a *App) hdsOnboardCard(c *ui.Context, p *theme.Palette, sel hdsSel) bool {
	st := sel.State
	setup := st.Setup
	o := &a.hds.ob
	o.init()
	hostID := sel.Host.ID
	core := !st.HerdrOnline
	switch setup.Phase {
	case herdr.SetupMissing, herdr.SetupStopped, herdr.SetupInstalling, herdr.SetupStarting:
	default:
		core = false
	}
	failedAgent := slices.ContainsFunc(setup.Agents, func(j herdr.AgentInstall) bool { return j.Phase == "failed" })
	if !core && !setup.AgentsBusy() && !failedAgent {
		return false
	}
	busy := o.busy[hostID] || setup.Phase == herdr.SetupInstalling || setup.Phase == herdr.SetupStarting || setup.AgentsBusy()
	coreFailed := core && !busy && (setup.Error != "" || o.err[hostID] != "")
	idle := core && !busy && !coreFailed // waiting for the user's click

	body := func() {
		ui.Column(c.Key("hds-ob-card")).Width(260).MaxWidthPercent(100).Children(func() {
			// Heading: what is going on, in one calm line.
			title, detail := "", ""
			switch {
			case coreFailed || (failedAgent && !busy):
				title = i18n.T("herdr.onboard.failedTitle", "Setup didn't finish")
				detail = i18n.T("herdr.onboard.failedDetail", "Nothing was changed that can't be tried again.")
			case idle && setup.Phase == herdr.SetupStopped:
				title = i18n.T("herdr.empty.offline", "herdr isn't running")
				detail = i18n.T("herdr.onboard.stoppedDetail", "Start it to see and run your coding agents here.")
			case idle:
				title = i18n.T("herdr.onboard.title", "Set up coding agents")
				detail = i18n.T("herdr.onboard.idleDetail", "Agents run in Herdr Core, so they keep going when you close Alma.")
			case core:
				title = i18n.T("herdr.onboard.working", "Setting things up…")
				detail = i18n.T("herdr.onboard.workingDetail", "This takes a minute or two. You can keep using Alma.")
			default:
				title = i18n.T("herdr.onboard.agentsWorking", "Installing coding agents…")
			}
			ui.Text(c, title).FontSize(13).FontWeight(500).LineHeight(1.5).TextColor(p.Foreground).TextAlign(ui.Center)
			if detail != "" {
				ui.Text(c, detail).Margin(3.25, 0, 0, 0).FontSize(textXs).LineHeight(1.625).TextColor(p.MutedForeground).TextAlign(ui.Center)
			}
			// What the button installs, then how each of it goes.
			agents := slices.Clone(setup.Agents)
			if core {
				next, phase := o.asked[hostID], "queued"
				if !busy {
					next, phase = hdsOnboardAgents(st), ""
				}
				for _, k := range next {
					if !slices.ContainsFunc(agents, func(j herdr.AgentInstall) bool { return j.Kind == k }) {
						agents = append(agents, herdr.AgentInstall{Kind: k, Phase: phase})
					}
				}
			}
			if !idle || setup.Phase != herdr.SetupStopped {
				ui.Column(c.Key("hds-ob-steps")).Margin(16.25, 0, 0, 0).Padding(3.25, 0).Radius(9.75).Border(1, p.Border).Children(func() {
					if core || len(agents) > 0 {
						a.hdsOnboardCoreRow(c, p, sel, core, busy)
					}
					for _, j := range agents {
						a.hdsOnboardAgentRow(c, p, sel, j)
					}
				})
			}
			if idle {
				label := i18n.T("herdr.onboard.start", "Install")
				if setup.Phase == herdr.SetupStopped {
					label = i18n.T("herdr.setup.start", "Start herdr")
				}
				ui.Row(c).Justify(ui.Center).Margin(13, 0, 0, 0).Children(func() {
					if g4Btn(c, p, g4B{v: g4Primary, sm: true, label: label}).Clicked() {
						a.hdsOnboardStart(sel)
					}
				})
			}
		})
	}
	if core {
		// Herdr is offline: the card is the whole list.
		ui.Column(c.Key("hds-ob")).Grow(1).Padding(26, 13).AlignItems(ui.Center).Justify(ui.Center).Children(body)
	} else {
		ui.Column(c.Key("hds-ob")).Padding(13, 13, 6.5, 13).AlignItems(ui.Center).Children(body)
	}
	return core
}

// hdsOnboardCoreRow is Herdr Core's step: download, install, start, or
// ready once herdr answers.
func (a *App) hdsOnboardCoreRow(c *ui.Context, p *theme.Palette, sel hdsSel, core, busy bool) {
	st := sel.State
	setup := st.Setup
	o := &a.hds.ob
	hostID := sel.Host.ID
	row := hdsObRow{key: "core", name: "Herdr Core", progress: -1}
	switch {
	case !core:
		row.state = hdsObDone
	case setup.Phase == herdr.SetupInstalling && setup.Step == "download":
		row.state, row.progress = hdsObWork, setup.Progress
		row.status = i18n.T("herdr.onboard.downloading", "Downloading")
	case setup.Phase == herdr.SetupInstalling:
		row.state = hdsObWork
		row.status = i18n.T("herdr.onboard.installing", "Installing")
	case setup.Phase == herdr.SetupStarting:
		row.state = hdsObWork
		row.status = i18n.T("herdr.onboard.starting", "Starting")
	case busy:
		row.state = hdsObWork
		row.status = i18n.T("herdr.onboard.preparing", "Preparing")
	case setup.Error != "" || o.err[hostID] != "":
		row.state = hdsObFailed
		row.err, row.code, row.log = setup.Error, setup.Code, setup.Log
		if row.err == "" {
			row.err, row.code = o.err[hostID], "network"
		}
		row.step = setup.Step
		if setup.Phase == herdr.SetupStopped {
			row.step = "start"
		}
	default:
		row.state = hdsObNext
	}
	a.hdsOnboardRowView(c, p, sel, row, func() { a.hdsOnboardStart(sel) }, nil)
}

func (a *App) hdsOnboardAgentRow(c *ui.Context, p *theme.Palette, sel hdsSel, j herdr.AgentInstall) {
	name := j.Name
	if name == "" {
		name = hdsAgentTitle(j.Kind)
	}
	row := hdsObRow{key: "agent-" + string(j.Kind), name: name, progress: -1}
	switch j.Phase {
	case "":
		row.state = hdsObNext
	case "queued":
		row.state = hdsObWait
	case "installing":
		row.state = hdsObWork
		row.status = i18n.T("herdr.onboard.installing", "Installing")
		if j.Step == "download" {
			row.status, row.progress = i18n.T("herdr.onboard.downloading", "Downloading"), j.Progress
		}
	case "installed":
		row.state = hdsObDone
	default:
		row.state = hdsObFailed
		row.err, row.code, row.log, row.step = j.Error, j.Code, j.Log, "install"
	}
	store, hostID, kind := sel.Store, sel.Host.ID, j.Kind
	a.hdsOnboardRowView(c, p, sel, row, func() {
		a.hdsOnboardRun(hostID+"/"+string(kind), func(ctx context.Context) error { return store.InstallAgent(ctx, kind) })
	}, func() {
		go func() { _ = store.DismissAgentInstall(context.Background(), kind) }()
	})
}

type hdsObState int

const (
	hdsObNext hdsObState = iota // what the button installs
	hdsObWait
	hdsObWork
	hdsObDone
	hdsObFailed
)

type hdsObRow struct {
	key, name string
	state     hdsObState
	// status is the step under way; progress its fraction, -1 unknown.
	status   string
	progress float64
	err      string
	code     string
	log      string
	step     string
}

type hdsObBarKey struct{}

// hdsOnboardRowView draws one step: its mark, name and status, the bar
// while it runs, and a failure's words and actions.
func (a *App) hdsOnboardRowView(c *ui.Context, p *theme.Palette, sel hdsSel, r hdsObRow, retry, dismiss func()) {
	o := &a.hds.ob
	ui.Column(c.Key("hds-ob-row-"+r.key)).Padding(8.125, 11.375).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8.125).Children(func() {
			ic := func(svg *ui.SVG, col ui.Color) ui.Element {
				return ui.Icon(c, svg).Size(13, 13).Shrink(0).TextColor(col)
			}
			switch r.state {
			case hdsObDone:
				ic(hdsICheck, p.Foreground)
			case hdsObWork:
				hdsSpin(ic(hdsILoader2, p.MutedForeground))
			case hdsObFailed:
				ic(hdsIX, p.Destructive)
			default:
				ui.Box(c).Size(13, 13).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					ui.Box(c).Size(5, 5).Radius(2.5).Background(p.MutedForeground.Alpha(0.5))
				})
			}
			fg := p.Foreground
			if r.state == hdsObWait {
				fg = p.MutedForeground
			}
			ui.Text(c, r.name).Grow(1).Shrink(1).FontSize(textSm).LineHeight(1.5).TextColor(fg).NoWrap().Ellipsis("…")
			status := r.status
			if r.state == hdsObWork && r.progress >= 0 {
				status = fmt.Sprintf("%d%%", int(r.progress*100))
			}
			if status != "" {
				ui.Text(c, status).Shrink(0).Font(theme.FontMono).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).NoWrap()
			}
			if r.state == hdsObFailed && dismiss != nil {
				if g4Btn(c, p, g4B{v: g4Ghost, iconOnly: true, icon: hdsIX, iconSize: 11, h: 19.5, tip: i18n.T("common.dismiss", "Dismiss")}).Clicked() {
					dismiss()
				}
			}
		})
		if r.state == hdsObWork {
			hdsOnboardBar(c, p, r.progress)
		}
		if r.state != hdsObFailed {
			return
		}
		head, hint := hdsOnboardFailure(r.code, r.name)
		ui.Column(c).Margin(6.5, 0, 0, 21.125).Children(func() {
			ui.Text(c, head).FontSize(textXs).FontWeight(500).LineHeight(1.625).TextColor(p.Foreground)
			if hint != "" {
				ui.Text(c, hint).FontSize(textXs).LineHeight(1.625).TextColor(p.MutedForeground)
			}
			ui.Row(c).Margin(8.125, 0, 0, 0).Gap(6.5).Wrap().Children(func() {
				if g4Btn(c, p, g4B{v: g4Primary, sm: true, h: 24, label: i18n.T("herdr.onboard.retry", "Try again")}).Clicked() && retry != nil {
					retry()
				}
				since := c.Now().Sub(o.copied[r.key])
				label := i18n.T("herdr.onboard.copy", "Copy details")
				if !o.copied[r.key].IsZero() && since < 2*time.Second {
					label = i18n.T("herdr.onboard.copied", "Copied")
					c.After(2*time.Second - since)
				}
				if g4Btn(c, p, g4B{v: g4Ghost, sm: true, h: 24, label: label}).Clicked() {
					if err := mygo.Clipboard.Write(transfer.TextData(hdsOnboardReport(sel, r))); err != nil {
						log.Printf("herdr: copying the setup report: %v", err)
					}
					o.copied[r.key] = c.Now()
				}
				if g4Btn(c, p, g4B{v: g4Ghost, sm: true, h: 24, label: i18n.T("herdr.onboard.report", "Report")}).Clicked() {
					openExternal(hdsOnboardIssueURL(sel, r))
				}
			})
			// The installer's own words, folded: for whoever helps.
			body := strings.TrimSpace(r.log)
			if body == "" {
				body = r.err
			}
			if body == "" {
				return
			}
			open := o.open[r.key]
			more := ui.Row(c.Key("hds-ob-more-"+r.key)).Margin(8.125, 0, 0, 0).AlignItems(ui.Center).Gap(3.25).Cursor(ui.CursorPointer)
			if more.Clicked() {
				o.open[r.key] = !open
				open = !open
			}
			more.Children(func() {
				foldTurn(c, ui.Icon(c, hdsIChevronDown).Size(11, 11).TextColor(p.MutedForeground), open, -90, 0)
				ui.Text(c, i18n.T("herdr.onboard.details", "Details")).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground)
			})
			foldBody(c, "hds-ob-body-"+r.key, open, foldOpts{}, func(in ui.Element, _ bool) {
				in.Children(func() {
					lines := strings.Split(body, "\n")
					if len(lines) > 40 {
						lines = lines[len(lines)-40:]
					}
					ui.Scroll(c.Key("hds-ob-log-"+r.key)).Margin(6.5, 0, 0, 0).Padding(6.5, 8.125).Radius(6.5).Background(p.Muted).MaxHeight(180).Children(func() {
						ui.Text(c, strings.Join(lines, "\n")).Font(theme.FontMono).FontSize(10).LineHeight(1.5).TextColor(p.MutedForeground).Selectable()
					})
				})
			})
		})
	})
}

// hdsOnboardBar is a step's progress: a hairline track, determinate when
// the download's size is known, else the 1.5s sweep.
func hdsOnboardBar(c *ui.Context, p *theme.Palette, progress float64) {
	track := ui.Box(c).Margin(7.5, 0, 0, 21.125).Height(3.25).Radius(1.625).Clip().Background(p.Secondary)
	track.Children(func() {
		w := track.Bounds().W
		if progress >= 0 {
			bw := fadeValue(track, hdsObBarKey{}, float32(min(1, progress))*w, 300*time.Millisecond)
			ui.Box(c).Width(bw).Height(3.25).Radius(1.625).Background(p.Primary)
			return
		}
		// A third of the track, swept as it paints (no build a frame).
		t := track.PaintLoop("indeterminate", 1500*time.Millisecond, mpCSSEaseInOut)
		ui.Box(c).Absolute().Left(0).Top(0).WidthPercent(100.0 / 3).Height(3.25).Radius(1.625).Background(p.Primary).
			PaintTranslate(func(pt *ui.Painter, r ui.Rect) (float32, float32) { return r.W * (-1 + 5*t(pt)), 0 })
	})
}

// hdsOnboardFailure is a failure's headline and what to do, in plain
// words, by its kind (installer.ts InstallErrorCode).
func hdsOnboardFailure(code, name string) (string, string) {
	switch code {
	case "network":
		return i18n.T("herdr.onboard.err.network", "Couldn't reach the download server"),
			i18n.T("herdr.onboard.err.networkHint", "Check your internet connection or proxy, then try again.")
	case "region":
		return i18n.T("herdr.onboard.err.region", "{{name}} isn't available in your region", "name", name),
			i18n.T("herdr.onboard.err.regionHint", "Its download was refused where you are. A VPN, or another agent, may work.")
	case "checksum":
		return i18n.T("herdr.onboard.err.checksum", "The download was damaged"),
			i18n.T("herdr.onboard.err.checksumHint", "This usually passes. Try again.")
	case "disk":
		return i18n.T("herdr.onboard.err.disk", "Not enough disk space"),
			i18n.T("herdr.onboard.err.diskHint", "Free up some space, then try again.")
	case "permission":
		return i18n.T("herdr.onboard.err.permission", "Alma couldn't write the files"),
			i18n.T("herdr.onboard.err.permissionHint", "A folder in your home isn't writable. Copy details and report it, and we'll help.")
	case "timeout":
		return i18n.T("herdr.onboard.err.timeout", "It took too long"),
			i18n.T("herdr.onboard.err.timeoutHint", "The connection may be slow. Try again.")
	case "unsupported":
		return i18n.T("herdr.onboard.err.unsupported", "This computer isn't supported yet"), ""
	case "needs":
		return i18n.T("herdr.onboard.err.needs", "Something the installer needs is missing"),
			i18n.T("herdr.onboard.err.needsHint", "Open Details to see what, or report it and we'll help.")
	case "admin":
		return i18n.T("herdr.onboard.err.admin", "Herdr Core is running as administrator"),
			i18n.T("herdr.onboard.err.adminHint", "Open a terminal as administrator, run “hc server stop”, then try again.")
	}
	return i18n.T("herdr.onboard.err.failed", "Something went wrong"),
		i18n.T("herdr.onboard.err.failedHint", "Try again, or report it with the details and we'll help.")
}

// hdsOnboardReport is what Copy details copies: enough for someone else to
// see what happened without asking.
func hdsOnboardReport(sel hdsSel, r hdsObRow) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Alma %s · %s/%s", gb1AppVersion(), runtime.GOOS, runtime.GOARCH)
	if sel.Host != nil && sel.Host.Remote {
		fmt.Fprintf(&b, " · on another computer (%s)", sel.Host.Label)
	}
	b.WriteString("\n")
	step := r.step
	if step == "" {
		step = "install"
	}
	fmt.Fprintf(&b, "Setting up: %s (%s)\n", r.name, step)
	code := r.code
	if code == "" {
		code = "failed"
	}
	fmt.Fprintf(&b, "Error [%s]: %s\n", code, r.err)
	if l := strings.TrimSpace(r.log); l != "" {
		b.WriteString("\n--- installer output ---\n")
		b.WriteString(l)
		b.WriteString("\n")
	}
	return b.String()
}

// hdsOnboardIssueURL is a new issue on Alma's tracker, filled in with the
// report (cut to what a URL holds).
func hdsOnboardIssueURL(sel hdsSel, r hdsObRow) string {
	report := hdsOnboardReport(sel, r)
	if len(report) > 5000 {
		head, _, _ := strings.Cut(report, "\n--- installer output ---\n")
		tail := report[len(report)-(5000-len(head)-60):]
		if i := strings.IndexByte(tail, '\n'); i >= 0 {
			tail = tail[i+1:]
		}
		report = head + "\n--- installer output (last lines) ---\n" + tail
	}
	body := "**What happened**\n\nSetting up coding agents in Alma failed.\n\n**Details**\n\n```\n" + report + "```\n"
	q := url.Values{}
	q.Set("title", fmt.Sprintf("Setup failed: %s (%s)", r.name, r.code))
	q.Set("body", body)
	q.Set("labels", "herdr-setup")
	return aboutFeedbackURL + "?" + q.Encode()
}

// hdsNoAgentCard offers a coding agent when herdr runs but the computer
// has none: Claude Code at one click, the others beside it.
func (a *App) hdsNoAgentCard(c *ui.Context, p *theme.Palette, sel hdsSel) bool {
	st := sel.State
	if !st.HerdrOnline || st.Installed != nil || len(st.Installable) == 0 || len(st.Setup.Agents) > 0 {
		return false
	}
	o := &a.hds.ob
	o.init()
	store, hostID := sel.Store, sel.Host.ID
	install := func(k herdr.AgentKind) {
		a.hdsOnboardRun(hostID+"/"+string(k), func(ctx context.Context) error { return store.InstallAgent(ctx, k) })
	}
	first := st.Installable[0]
	ui.Column(c.Key("hds-noagent")).Padding(13, 13, 6.5, 13).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Width(260).MaxWidthPercent(100).Padding(13).Radius(9.75).Border(1, p.Border).AlignItems(ui.Center).Children(func() {
			ui.Text(c, i18n.T("herdr.onboard.noAgent", "No coding agent on this computer yet")).FontSize(textSm).FontWeight(500).LineHeight(1.5).TextColor(p.Foreground).TextAlign(ui.Center)
			ui.Text(c, i18n.T("herdr.onboard.noAgentDetail", "Alma can install one for you.")).Margin(3.25, 0, 0, 0).FontSize(textXs).LineHeight(1.625).TextColor(p.MutedForeground).TextAlign(ui.Center)
			ui.Row(c).Margin(10.5, 0, 0, 0).Children(func() {
				if g4Btn(c, p, g4B{v: g4Primary, sm: true, label: i18n.T("herdr.onboard.installAgent", "Install {{name}}", "name", hdsAgentTitle(first)), disabled: o.busy[hostID+"/"+string(first)]}).Clicked() {
					install(first)
				}
			})
			if len(st.Installable) > 1 {
				ui.Row(c).Margin(6.5, 0, 0, 0).Gap(3.25).Wrap().Justify(ui.Center).Children(func() {
					for _, k := range st.Installable[1:] {
						if g4Btn(c.Key("hds-noagent-"+string(k)), p, g4B{v: g4Ghost, sm: true, h: 22, fs: textXs, label: hdsAgentTitle(k), disabled: o.busy[hostID+"/"+string(k)]}).Clicked() {
							install(k)
						}
					}
				})
			}
		})
	})
	return true
}
