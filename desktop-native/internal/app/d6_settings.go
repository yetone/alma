package app

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// PersonalAgentSettings.tsx: what background runs (routines, dispatched
// work, routed messages) may do, the daily budget, and one place to see
// every background run and every request waiting for the user's OK. The
// settings live in the personal agent's own state (/api/personal), not in
// AppSettings, so every control saves at once.

func init() { settingsPages["personal"] = (*App).d6Settings }

// d6Dedupe is both useSWR calls' dedupingInterval.
const d6Dedupe = 2 * time.Second

type d6State struct {
	ov      *api.D6PersonalOverview
	ovErr   bool
	ovIn    bool
	ovAt    time.Time
	ovStale bool // personal_state_changed: mutate() ignores the dedupe

	runs     *api.D6Runs
	runsIn   bool
	runsAt   time.Time
	runsStal bool

	budgetDraft  string
	budgetSynced string // the dailyBudgetUsd the draft last took (useEffect dep)
	budgetSeen   bool
	budgetFocus  bool
	budgetBind   int // FocusBind: 1 while the field has focus; 0 blurs it (Enter)

	// The notification name filters' drafts (n2_personal_notif.go).
	nameFields map[string]*n2NameDraft
	// openChats: the apps whose chat list is open in notification routing.
	openChats map[string]bool

	deciding string // the approval id being decided

	// How SOUL.md grows by itself (d6_growth.go); nil on a server without it.
	growth   *api.SoulGrowth
	growthIn bool
	growthAt time.Time

	// The runs list's filter (Discord DM: Been): quiet hides the runs that
	// had nothing to report; runQ matches title, summary, error and kind.
	runQuiet bool
	runQ     string
}

// d6RunsFetch is how many runs the page asks for: more than it shows, so
// hiding the quiet ones still leaves a page of runs.
const (
	d6RunsFetch = 200
	d6RunsShown = 60
)

// d6QuietRun is a run that ended with nothing to say (personalAgent.ts
// finishes such a run "done" with "Nothing to report").
func d6QuietRun(r *api.D6BackgroundRun) bool {
	if r.Status != "done" || r.Error != "" {
		return false
	}
	t := strings.TrimSpace(r.Summary)
	return t == "" || strings.EqualFold(t, "Nothing to report")
}

// d6FilterRuns is the runs the filter lets through, newest first as they
// came, at most d6RunsShown.
func d6FilterRuns(runs []api.D6BackgroundRun, quiet bool, q string) []api.D6BackgroundRun {
	q = strings.ToLower(strings.TrimSpace(q))
	out := make([]api.D6BackgroundRun, 0, min(len(runs), d6RunsShown))
	for i := range runs {
		r := &runs[i]
		if quiet && d6QuietRun(r) {
			continue
		}
		if q != "" {
			hay := strings.ToLower(r.Title + "\n" + r.Summary + "\n" + r.Error + "\n" + r.Kind + "\n" + d6KindLabel(r.Kind) + "\n" + d6StatusLabel(r.Status))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, *r)
		if len(out) == d6RunsShown {
			break
		}
	}
	return out
}

// d6Fetch is the two useSWR hooks: revalidate on mount (past the dedupe),
// and at once after a personal_state_changed.
func (a *App) d6Fetch(st *d6State, mounted bool) {
	client := a.client
	if client == nil {
		return
	}
	now := time.Now()
	if !st.ovIn && (st.ovAt.IsZero() || st.ovStale || mounted && now.Sub(st.ovAt) >= d6Dedupe) {
		st.ovIn, st.ovAt, st.ovStale = true, now, false
		go func() {
			d, err := client.PersonalOverview(a.ctx)
			a.update(func() {
				st.ovIn = false
				if err != nil {
					st.ovErr = st.ov == nil
					return
				}
				st.ov, st.ovErr = d, false
			})
		}()
	}
	if !st.runsIn && (st.runsAt.IsZero() || st.runsStal || mounted && now.Sub(st.runsAt) >= d6Dedupe) {
		st.runsIn, st.runsAt, st.runsStal = true, now, false
		go func() {
			d, err := client.PersonalRuns(a.ctx, d6RunsFetch)
			a.update(func() {
				st.runsIn = false
				if err == nil {
					st.runs = d
				}
			})
		}()
	}
}

// d6OnEvent: the server broadcasts personal_state_changed whenever a run,
// an approval or the settings change, from any client.
func (a *App) d6OnEvent(ev api.Event) {
	if ev.Type != "personal_state_changed" {
		return
	}
	a.sb.pers.stale = true     // the sidebar's card: a new main thread (sidebar_personal.go)
	a.sb.pers.pastStale = true // and the ones before it (d6_persona.go)
	a.tdInvalidate()           // Today (td_today.go)
	if st, ok := a.sw.pages["personal"].(*d6State); ok {
		st.ovStale, st.runsStal = true, true
	}
}

// d6Save is save(patch): the answer replaces the overview.
func (a *App) d6Save(st *d6State, patch map[string]any) {
	client := a.client
	if client == nil {
		return
	}
	go func() {
		d, err := client.UpdatePersonalSettings(a.ctx, patch)
		if err == nil {
			a.update(func() { st.ov, st.ovErr = d, false })
		}
	}()
}

// d6Decide is decide(a, decision) on the settings page.
func (a *App) d6Decide(st *d6State, id, decision string) {
	client := a.client
	if client == nil {
		return
	}
	st.deciding = id
	go func() {
		_, _ = client.PersonalDecide(a.ctx, id, decision)
		a.update(func() {
			st.deciding = ""
			st.ovStale, st.runsStal = true, true
		})
	}()
}

// d6OpenThread is settingsWindow.navigateToThread: settings closes, the
// main window comes forward and enters the thread.
func (a *App) d6OpenThread(id string) {
	if id == "" {
		return
	}
	a.closeSettings()
	a.navigate(id)
	a.menusShowWindow()
}

// d6Money is money(v).
func d6Money(v float64) string {
	if v > 0 && v < 0.01 {
		return "$" + strconv.FormatFloat(v, 'f', 3, 64)
	}
	return "$" + strconv.FormatFloat(v, 'f', 2, 64)
}

// d6When is when(iso): the time today, else "Nov 3".
func d6When(iso string) string {
	t, err := time.Parse(time.RFC3339Nano, iso)
	if err != nil {
		return iso
	}
	t = t.Local()
	ny, nm, nd := time.Now().Date()
	if y, m, d := t.Date(); y == ny && m == nm && d == nd {
		return fxSysTimeHM2(t)
	}
	return fxSysShortDay(t, false)
}

func d6BudgetString(v *float64) string {
	if v == nil {
		return ""
	}
	return g3FormatNum(*v)
}

// d6Amber is text-amber-600 dark:text-amber-400.
func d6Amber(p *theme.Palette) ui.Color {
	if p.Dark {
		return ui.Hex("#d3bb93")
	}
	return ui.Hex("#b28a71")
}

// d6SmButton is Button size="sm" in any variant: h-8 (26), px-3.
func d6SmButton(c *ui.Context, p *theme.Palette, v btnVariant, label string, disabled bool) ui.Element {
	return mgBtn(c, p, btnOpt{V: v, Sm: true, Label: label, Disabled: disabled})
}

func d6CategoryLabel(cat string) (string, string) {
	T := i18n.T
	switch cat {
	case "web":
		return T("settings.personal.cat.web", "Search and read the web"), T("settings.personal.cat.webHint", "Web search, fetching pages")
	case "browser":
		return T("settings.personal.cat.browser", "Use the browser"), T("settings.personal.cat.browserHint", "Clicking and typing on pages")
	case "files":
		return T("settings.personal.cat.files", "Change files and run commands"), T("settings.personal.cat.filesHint", "Writing files, shell commands")
	case "send":
		return T("settings.personal.cat.send", "Send messages as you"), T("settings.personal.cat.sendHint", "Email, chat, posts")
	case "spend":
		return T("settings.personal.cat.spend", "Buy, pay or book"), T("settings.personal.cat.spendHint", "Orders, payments, reservations")
	}
	return cat, ""
}

func d6KindLabel(kind string) string {
	switch kind {
	case "routine":
		return i18n.T("settings.personal.kind.routine", "Routine")
	case "dispatch":
		return i18n.T("settings.personal.kind.dispatch", "Dispatched")
	case "inbound":
		return i18n.T("settings.personal.kind.inbound", "Message")
	}
	return kind
}

func d6StatusLabel(status string) string {
	switch status {
	case "running":
		return i18n.T("settings.personal.status.running", "Running")
	case "waiting":
		return i18n.T("settings.personal.status.waiting", "Waiting for you")
	case "done":
		return i18n.T("settings.personal.status.done", "Done")
	case "failed":
		return i18n.T("settings.personal.status.failed", "Failed")
	case "skipped":
		return i18n.T("settings.personal.status.skipped", "Skipped")
	}
	return status
}

func d6StatusColor(p *theme.Palette, status string) ui.Color {
	switch status {
	case "running":
		return p.Foreground
	case "waiting":
		return d6Amber(p)
	case "failed":
		return p.Destructive
	}
	return p.MutedForeground
}

// small text helpers: text-sm, text-xs muted, h3 text-sm font-medium.
func d6Sm(c *ui.Context, p *theme.Palette, s string) ui.Element {
	return ui.Text(c, s).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground)
}

func d6Xs(c *ui.Context, p *theme.Palette, s string) ui.Element {
	return ui.Text(c, s).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground)
}

func d6H3(c *ui.Context, p *theme.Palette, s string) ui.Element {
	return ui.Text(c, s).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground)
}

// d6Divided is divide-y divide-border: rows after the first get a top
// border. What is above it sets the space over it (a card's sgStackY).
func d6Divided(c *ui.Context, p *theme.Palette, n int, row func(i int, first bool)) {
	ui.Column(c).Children(func() {
		for i := 0; i < n; i++ {
			row(i, i == 0)
		}
	})
}

func (a *App) d6Settings(c *ui.Context, p *theme.Palette) {
	T := i18n.T
	st := pageState[d6State](&a.sw, "personal")
	page := ui.Column(c.Key("d6-page")).Gap(sgCardGap)
	mounted := g3Mounted(page)
	a.d6Fetch(st, mounted)
	a.persPastFetch(mounted)

	if st.ovErr {
		page.Children(func() {
			sCard(c.Key("d6-unavailable"), p, func() {
				ui.Text(c, T("settings.personal.unavailable", "The personal agent is not available. Restart Alma and try again.")).
					FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground)
			})
		})
		return
	}
	ov := st.ov
	if ov == nil {
		return
	}
	set := ov.Settings
	// useEffect([settings.dailyBudgetUsd]): the draft follows the saved value.
	if b := d6BudgetString(set.DailyBudgetUsd); !st.budgetSeen || b != st.budgetSynced {
		st.budgetDraft, st.budgetSynced, st.budgetSeen = b, b, true
	}
	var approvals []api.D6Approval
	var runs []api.D6BackgroundRun
	if st.runs != nil {
		approvals, runs = st.runs.Approvals, st.runs.Runs
	}

	page.Children(func() {
		// Heading, intro and the main conversation.
		sCard(c.Key("d6-main"), p, func() {
			ui.Column(c).Gap(sgTextY).Children(func() {
				sH3(c, p, T("settings.personal.heading", "Personal agent"), 0)
				ui.Text(c, T("settings.personal.intro", "Routines, work dispatched from your main conversation and routed messages run in the background. They report back to your main conversation and follow these rules.")).
					FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground)
			})
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(sgRowGapX).Children(func() {
				ui.Text(c, T("settings.personal.main", "Main chat")).FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground).Shrink(0)
				if ov.ThreadID != nil && *ov.ThreadID != "" {
					ui.Row(c).AlignItems(ui.Center).Gap(sgInlineX).Shrink(0).Children(func() {
						busy := a.sb.pers.busy
						if d6SmButton(c.Key("d6-new-main"), p, btnOutline, T("settings.personal.newMain", "New chat"), busy).Shrink(0).Clicked() && !busy {
							a.persNewMain(true) // d6_persona.go
						}
						if d6SmButton(c.Key("d6-open-main"), p, btnOutline, T("settings.personal.openMain", "Open"), false).Shrink(0).Clicked() {
							a.d6OpenThread(*ov.ThreadID)
						}
					})
				} else {
					ui.Text(c, T("settings.personal.noMain", "Not set yet. Open Alma on your phone, or start one from the Personal home.")).
						FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground).Shrink(1).MinWidth(0)
					busy := a.sb.pers.busy
					if d6SmButton(c.Key("d6-new-main"), p, btnOutline, T("settings.personal.newMain", "New chat"), busy).Shrink(0).Clicked() && !busy {
						a.persNewMain(true)
					}
				}
			})
			a.d6PastList(c, p) // d6_persona.go
		})

		a.d6PersonaCard(c, p, st, mounted) // d6_persona.go

		// Waiting for your OK.
		if len(approvals) > 0 {
			sCard(c.Key("d6-approvals"), p, func() {
				d6H3(c, p, T("settings.personal.waiting", "Waiting for your OK"))
				d6Divided(c, p, len(approvals), func(i int, first bool) {
					ap := approvals[i]
					row := ui.Row(c.Key("d6-ap-"+ap.ID)).AlignItems(ui.Center).Gap(sgInlineX).Padding(sgListItemPad, 0)
					if !first {
						row.BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
					}
					row.Children(func() {
						ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
							d6Sm(c, p, ap.Action).MaxLines(1).Ellipsis("…")
							cat, _ := d6CategoryLabel(ap.Category)
							d6Xs(c, p, cat+" · "+d6When(ap.CreatedAt))
						})
						busy := st.deciding == ap.ID
						if d6SmButton(c.Key("deny"), p, btnOutline, T("settings.personal.deny", "Decline"), busy).Shrink(0).Clicked() && !busy {
							a.d6Decide(st, ap.ID, "deny")
						}
						if d6SmButton(c.Key("approve"), p, btnPrimary, T("settings.personal.approve", "Approve"), busy).Shrink(0).Clicked() && !busy {
							a.d6Decide(st, ap.ID, "approve")
						}
					})
				})
			})
		}

		// What background runs may do.
		sCard(c.Key("d6-rules"), p, func() {
			// h3 and p are both Card children: the card's gap-6 sits between them.
			ui.Column(c).Gap(sgTextY).Children(func() {
				d6H3(c, p, T("settings.personal.rules", "What background runs may do"))
				d6Xs(c, p, T("settings.personal.rulesHint", "“Ask first” holds the step and asks you in the main conversation and on your phone. The run resumes when you approve."))
			})
			modes := []selOpt{
				{"allow", T("settings.personal.mode.allow", "Allow")},
				{"ask", T("settings.personal.mode.ask", "Ask first")},
				{"never", T("settings.personal.mode.never", "Never")},
			}
			d6Divided(c, p, len(api.D6Categories), func(i int, first bool) {
				cat := api.D6Categories[i]
				row := ui.Row(c.Key("d6-rule-"+cat)).AlignItems(ui.Center).Gap(sgRowGapX).Padding(sgListItemPad, 0)
				if !first {
					row.BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
				}
				row.Children(func() {
					label, hint := d6CategoryLabel(cat)
					ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
						d6Sm(c, p, label)
						d6Xs(c, p, hint)
					})
					ui.Column(c).Width(104).Shrink(0).Children(func() {
						if v, ok := a.sw.sSelect(c, p, "d6-rule-"+cat, set.Permissions[cat], modes); ok && v != set.Permissions[cat] {
							perms := map[string]any{}
							for k, m := range set.Permissions {
								perms[k] = m
							}
							perms[cat] = v
							a.d6Save(st, map[string]any{"permissions": perms})
						}
					})
				})
			})
		})

		// Daily budget.
		sCard(c.Key("d6-budget"), p, func() {
			d6H3(c, p, T("settings.personal.budget", "Daily budget"))
			ui.Column(c).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(sgRowGapX).Children(func() {
					ui.Row(c).Grow(1).Basis(0).MinWidth(0).Wrap().Children(func() {
						ui.Text(c, T("settings.personal.spentToday", "Spent today: {{spent}}", "spent", d6Money(ov.Today.SpentUsd))).
							FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground)
						if ov.Today.Over {
							ui.Text(c, T("settings.personal.overBudget", "Background runs are paused until tomorrow.")).
								FontSize(textSm).LineHeight(lhSm).TextColor(p.Destructive).Margin(0, 0, 0, sgIconX)
						}
					})
					ui.Row(c).AlignItems(ui.Center).Gap(sgIconX).Shrink(0).Children(func() {
						ui.Text(c, "$").FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground)
						in := g3ShellInput(c.Key("d6-budget-in"), p, &st.budgetDraft, T("settings.personal.noLimit", "No limit")).Width(78).FocusBind(&st.budgetBind, 1)
						focused := in.Focused()
						if in.Submitted() {
							st.budgetBind = 0 // onKeyDown Enter: blur(); the save rides onBlur below
						}
						if st.budgetFocus && !focused {
							a.d6CommitBudget(st, set.DailyBudgetUsd)
						}
						st.budgetFocus = focused
					})
				})
			})
			// A Card child of its own, the card's sgStackY under the row.
			d6Xs(c, p, T("settings.personal.budgetHint", "Model costs of background runs only. Leave empty for no limit."))
		})

		// Toggles.
		sCard(c.Key("d6-toggles"), p, func() {
			ui.Column(c).Gap(sgStackY).Children(func() {
				if d6SwitchRow(c.Key("d6-proactive"), p, T("settings.personal.proactive", "Text you first"),
					T("settings.personal.proactiveHint", "A few times a day Alma looks around and texts you when something is worth saying."), set.Proactive) {
					a.d6Save(st, map[string]any{"proactive": !set.Proactive})
				}
				if d6SwitchRow(c.Key("d6-report"), p, T("settings.personal.report", "Report results to the main conversation"),
					T("settings.personal.reportHint", "A short conclusion with a link to the run."), set.ReportResults) {
					a.d6Save(st, map[string]any{"reportResults": !set.ReportResults})
				}
				if d6SwitchRow(c.Key("d6-email"), p, T("settings.personal.routeEmail", "Route new email through the main conversation"),
					T("settings.personal.routeEmailHint", "It decides whether to tell you, and hands real work to a thread."), set.Routing.Email) {
					a.d6Save(st, map[string]any{"routing": map[string]any{"email": !set.Routing.Email, "autoHandle": set.Routing.AutoHandle}})
				}
				a.n2PersonalRouting(c, p, st, ov) // n2_personal_notif.go (3c5d82f4)
				if d6SwitchRow(c.Key("d6-auto"), p, T("settings.personal.autoHandle", "Let routed messages start work"),
					T("settings.personal.autoHandleHint", "When off, messages are only noted; nothing runs until you ask."), set.Routing.AutoHandle) {
					a.d6Save(st, map[string]any{"routing": map[string]any{"email": set.Routing.Email, "autoHandle": !set.Routing.AutoHandle}})
				}
			})
		})

		// Background runs.
		sCard(c.Key("d6-runs"), p, func() {
			d6H3(c, p, T("settings.personal.runs", "Background runs"))
			if len(runs) == 0 {
				ui.Text(c, T("settings.personal.noRuns", "Nothing has run in the background yet.")).
					FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground)
				return
			}
			// All, or only the runs that said something; and a search.
			ui.Row(c).Wrap().Gap(sgChipGap).AlignItems(ui.Center).Children(func() {
				if plChip(c.Key("d6-runs-all"), p, T("settings.personal.runsAll", "All"), !st.runQuiet) {
					st.runQuiet = false
				}
				if plChip(c.Key("d6-runs-said"), p, T("settings.personal.runsHideQuiet", "Hide “Nothing to report”"), st.runQuiet) {
					st.runQuiet = true
				}
				ui.Box(c).Grow(1)
				g4Input(c.Key("d6-runs-q"), p, &st.runQ, T("settings.personal.runsSearch", "Search runs")).Width(200).Shrink(1).MinWidth(120)
			})
			shown := d6FilterRuns(runs, st.runQuiet, st.runQ)
			if len(shown) == 0 {
				ui.Text(c, T("settings.personal.runsNoMatch", "No runs match.")).
					FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground)
				return
			}
			cols := d6RunCols(c, shown)
			d6Divided(c, p, len(shown), func(i int, first bool) {
				a.d6RunRow(c.Key("d6-run-"+shown[i].ID), p, &shown[i], first, cols)
			})
		})
	})
}

// d6CommitBudget is commitBudget: empty is no limit; a bad or negative
// number puts the saved value back.
func (a *App) d6CommitBudget(st *d6State, saved *float64) {
	raw := strings.TrimSpace(st.budgetDraft)
	var value *float64
	if raw != "" {
		n, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
			st.budgetDraft = d6BudgetString(saved)
			return
		}
		value = &n
	}
	same := value == nil && saved == nil || value != nil && saved != nil && *value == *saved
	if same {
		return
	}
	if value == nil {
		a.d6Save(st, map[string]any{"dailyBudgetUsd": nil})
	} else {
		a.d6Save(st, map[string]any{"dailyBudgetUsd": *value})
	}
}

// d6SwitchRow is label.flex.items-center.gap-4: the text over its hint,
// then the Switch; clicking the text toggles too. It reports a toggle.
func d6SwitchRow(c *ui.Context, p *theme.Palette, label, hint string, on bool) bool {
	toggled := false
	ui.Row(c).AlignItems(ui.Center).Gap(sgRowGapX).Children(func() {
		t := ui.ButtonBase(c.Key("label")).Grow(1).Basis(0).MinWidth(0).Label(label).Children(func() {
			ui.Column(c).Grow(1).Children(func() {
				d6Sm(c, p, label)
				d6Xs(c, p, hint)
			})
		})
		toggled = t.Clicked()
		if sSwitch(c.Key("switch"), p, label, on) {
			toggled = true
		}
	})
	return toggled
}

// d6RunRow is one background run: a button (disabled without a thread)
// that opens the run's thread.
// d6RunMeta is the width of the runs list's right-hand columns: the
// kind, and the time with the cost under it. Every row takes the widest
// of the list, so the kinds, the dots and the times line up from row to
// row instead of each row's text hanging off the right edge.
type d6RunMeta struct{ kind, when float32 }

func d6RunCols(c *ui.Context, runs []api.D6BackgroundRun) d6RunMeta {
	var m d6RunMeta
	w := func(s string) float32 {
		x, _ := c.MeasureText(0, ui.Span{Text: s, Size: textXs, Features: "tnum"})
		return float32(math.Ceil(float64(x)))
	}
	for i := range runs {
		m.kind = max(m.kind, w(d6KindLabel(runs[i].Kind)))
		m.when = max(m.when, w(d6When(runs[i].StartedAt)))
		if runs[i].CostUsd > 0 {
			m.when = max(m.when, w(d6Money(runs[i].CostUsd)))
		}
	}
	return m
}

func (a *App) d6RunRow(c *ui.Context, p *theme.Palette, r *api.D6BackgroundRun, first bool, cols d6RunMeta) {
	disabled := r.ThreadID == ""
	b := ui.ButtonBase(c).AlignItems(ui.Start).Gap(sgRowGapX).Padding(sgListItemPad, 0).Radius(radiusMd).Label(r.Title)
	if !first {
		b.BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
	}
	bg := ui.Transparent
	if b.Hovered() && !disabled {
		bg = p.Muted.Alpha(0.5)
	}
	b.Background(bg).Transition(colorFade(hoverDuration))
	// disabled:hover:bg-transparent only: a run without a thread keeps
	// full strength, so the row ignores clicks instead of using Disabled.
	b.Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Row(c).AlignItems(ui.Baseline).Gap(sgBadgeX).Children(func() {
				d6Sm(c, p, r.Title).MaxLines(1).Ellipsis("…").Shrink(1).MinWidth(0)
				ui.Text(c, d6StatusLabel(r.Status)).FontSize(textXs).LineHeight(lhXs).TextColor(d6StatusColor(p, r.Status)).Shrink(0)
			})
			detail := r.Error
			if detail == "" {
				detail = r.Summary
			}
			if detail != "" {
				d6Xs(c, p, detail).MaxLines(2).Ellipsis("…").Margin(sgTextY, 0, 0, 0)
			}
		})
		ui.Row(c).Shrink(0).AlignItems(ui.Start).Children(func() {
			d6Xs(c, p, d6KindLabel(r.Kind)).Width(cols.kind).MaxLines(1)
			d6Xs(c, p, " · ").Shrink(0)
			ui.Column(c).Width(cols.when).AlignItems(ui.End).Children(func() {
				d6Xs(c, p, d6When(r.StartedAt)).FontFeatures("tnum").TextAlign(ui.End).MaxLines(1)
				if r.CostUsd > 0 {
					d6Xs(c, p, d6Money(r.CostUsd)).FontFeatures("tnum").TextAlign(ui.End).MaxLines(1)
				}
			})
		})
	})
	if b.Clicked() && !disabled {
		a.d6OpenThread(r.ThreadID)
	}
}
