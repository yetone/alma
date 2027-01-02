package app

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A new chat's model and thinking pickers: before its first message starts
// the agent, the composer's tool row offers the models the agent's computer
// lists (GET /api/herdr/models) and the thinking levels the picked one
// takes, and the first send starts the agent on them (--model, --effort…,
// as the host says each agent takes them). A host that doesn't say, or an
// agent with no such flag, shows neither; once the agent runs, the running
// chat's pickers take over, the same ones (hds_picker.go).

// hdsLaunch is the pickers' state on a new chat page.
type hdsLaunch struct {
	hdsPicker
	agent      herdr.AgentKind
	host       string
	cwd        string
	account    string
	backend    *herdr.ChatBackend
	opts       herdr.AgentLaunch
	asked      bool
	loaded     bool
	refreshing bool
	rechecking bool
	fetchGen   int
	restored   bool
	touched    bool
	// model and effort: "" is the agent's own default.
	model, effort string
}

func hdsLaunchCacheKey(host, agent, cwd, account string) string {
	key := host + "\x00" + agent + "\x00" + cwd
	if account != "" {
		key += "\x00" + account
	}
	return key
}

func (a *App) hdsLaunchCached(host, agent, cwd, account string) (herdr.AgentLaunch, bool) {
	if a.hds.launchCache == nil {
		return herdr.AgentLaunch{}, false
	}
	if opts, ok := a.hds.launchCache[hdsLaunchCacheKey(host, agent, cwd, account)]; ok {
		return opts, true
	}
	if cwd != "" {
		if opts, ok := a.hds.launchCache[hdsLaunchCacheKey(host, agent, "", account)]; ok {
			return opts, true
		}
	}
	return herdr.AgentLaunch{}, false
}

func (a *App) hdsLaunchPut(host, agent, cwd, account string, opts herdr.AgentLaunch) {
	if opts.Loading || opts.Problem != nil {
		return
	}
	if a.hds.launchCache == nil {
		a.hds.launchCache = map[string]herdr.AgentLaunch{}
	}
	// Never overwrite or mask a populated catalog with an empty one on transient CLI failure.
	kExact := hdsLaunchCacheKey(host, agent, cwd, account)
	kBase := hdsLaunchCacheKey(host, agent, "", account)
	if len(opts.Models) == 0 && opts.CanPick() {
		if prev, ok := a.hds.launchCache[kExact]; ok && len(prev.Models) > 0 {
			return
		}
		if cwd != "" {
			if prev, ok := a.hds.launchCache[kBase]; ok && len(prev.Models) > 0 {
				return
			}
		}
	}
	a.hds.launchCache[kExact] = opts
	if cwd != "" {
		if len(opts.Models) > 0 || !opts.CanPick() {
			a.hds.launchCache[kBase] = opts
		}
	}
}

// hdsLaunchOf is cr's pickers, asking the host what the agent takes once. In
// a workspace on another machine that machine's own Alma is asked: what the
// host lists are its own models, and the agent there may know none of them.
// Without one to ask there are none, and the agent starts on its own.
func (a *App) hdsLaunchOf(cr *hdsCreating, b *herdr.ChatBackend) *hdsLaunch {
	if !herdr.AgentHasChat(string(cr.agent)) {
		return nil
	}
	host := cr.host
	if cr.ws.Machine != "" {
		far := a.hdsFarNew(cr) // hd_far_new.go
		if far == nil {
			return cr.launch
		}
		host, b = far.HostID, a.hdg().chatOf(far)
	}
	account := ""
	if cr.agent == "codex" {
		if !cr.accountRestored && len(cr.accounts()) > 0 {
			cr.restoreAccount()
		}
		account = cr.accountID()
	}
	if cr.launch == nil || cr.launch.account != account || cr.launch.host != host {
		l := &hdsLaunch{agent: cr.agent, host: host, cwd: cr.cwd, account: account, backend: b}
		if cached, ok := a.hdsLaunchCached(host, string(cr.agent), cr.cwd, account); ok {
			opts := cached
			if l.agent == "agy" {
				opts = herdr.AgyLaunchModels(opts)
			}
			l.opts, l.loaded = opts, true
			l.restore()
		}
		cr.launch = l
	}
	l := cr.launch
	l.host = host
	l.cwd = cr.cwd
	if b != nil {
		l.backend = b
	}
	if !l.asked && b != nil {
		l.asked = true
		gen := l.fetchGen
		agent, cwd := string(cr.agent), cr.cwd
		go func() {
			ctx, cancel := context.WithTimeout(a.ctxOrBg(), 30*time.Second)
			opts, ok := b.AgentLaunchOfFast(ctx, agent, cwd, account)
			cancel()
			a.update(func() {
				if l.fetchGen != gen {
					return
				}
				if !ok {
					if !l.loaded {
						l.asked = false // asked again on a later frame, after a pause
						time.AfterFunc(hdsLaunchRetryDelay, func() { a.update(func() {}) })
					}
					return
				}
				a.hdsLaunchApply(l, agent, cwd, account, opts, false)
			})
			for n := 0; ok && opts.Loading && n < hdsLaunchAsks; n++ {
				ctx2, cancel2 := context.WithTimeout(a.ctxOrBg(), 30*time.Second)
				full, ok2 := b.AgentLaunchOf(ctx2, agent, cwd, account)
				cancel2()
				if ok2 {
					a.update(func() {
						if l.fetchGen != gen {
							return
						}
						a.hdsLaunchApply(l, agent, cwd, account, full, false)
					})
				}
				opts, ok = full, ok2
			}
		}()
	}
	return l
}

func (a *App) hdsLaunchApply(l *hdsLaunch, agent, cwd, account string, opts herdr.AgentLaunch, showError bool) {
	a.hdsLaunchPut(l.host, agent, cwd, account, opts)
	norm := opts
	if l.agent == "agy" {
		norm = herdr.AgyLaunchModels(norm)
	}
	// Keep an already-loaded full model list instead of downgrading to a loading preview.
	if norm.Loading && l.loaded && !l.opts.Loading && len(l.opts.Models) > 0 {
		return
	}
	// Preserve an already-populated catalog when a refresh hits a transient CLI failure (HTTP 200 with empty models/problem).
	if !norm.Loading && len(norm.Models) == 0 && (norm.Problem != nil || norm.CanPick()) && l.loaded && len(l.opts.Models) > 0 {
		if showError {
			if why := hdsLaunchProblem(norm); why != "" {
				a.showError(why)
			} else {
				a.showError(i18n.T("herdr.launch.problem.failed", "{{command}} failed", "command", agent))
			}
		}
		return
	}
	l.opts, l.loaded = norm, true
	if !l.touched {
		// Re-evaluate saved preferences once the full catalog arrives.
		if !norm.Loading {
			l.model, l.effort, l.restored = "", "", false
		}
		l.restore()
	} else if l.effort != "" && !slices.Contains(l.opts.EffortsFor(l.model), l.effort) {
		l.effort = ""
	}
}

func sameLaunchModelIDs(a, b []herdr.AgentModelOption) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID ||
			a[i].Label != b[i].Label ||
			a[i].HasEfforts != b[i].HasEfforts ||
			a[i].DefaultEffort != b[i].DefaultEffort ||
			!slices.Equal(a[i].Efforts, b[i].Efforts) {
			return false
		}
	}
	return true
}

// hdsLaunchRecheck performs a lightweight non-refresh check when opening the
// model picker on agy so switching accounts picks up the new account's cached
// catalog immediately (~ms) without forcing a slow CLI refresh.
func (a *App) hdsLaunchRecheck(l *hdsLaunch) {
	if l == nil || l.backend == nil || l.refreshing || l.rechecking {
		return
	}
	l.rechecking = true
	gen := l.fetchGen
	b, agent, cwd, account := l.backend, string(l.agent), l.cwd, l.account
	go func() {
		defer a.update(func() {
			if l.fetchGen == gen {
				l.rechecking = false
			}
		})
		ctx, cancel := context.WithTimeout(a.ctxOrBg(), 15*time.Second)
		opts, ok := b.AgentLaunchOfFast(ctx, agent, cwd, account)
		cancel()
		if !ok {
			return
		}
		a.update(func() {
			if l.fetchGen != gen {
				return
			}
			a.hdsLaunchApply(l, agent, cwd, account, opts, false)
		})
		if ok && opts.Loading {
			a.update(func() {
				if l.fetchGen == gen {
					l.refreshing = true
				}
			})
			defer a.update(func() {
				if l.fetchGen == gen {
					l.refreshing = false
				}
			})
		}
		for n := 0; ok && opts.Loading && n < hdsLaunchAsks; n++ {
			ctx2, cancel2 := context.WithTimeout(a.ctxOrBg(), 30*time.Second)
			full, ok2 := b.AgentLaunchOf(ctx2, agent, cwd, account)
			cancel2()
			if ok2 {
				a.update(func() {
					if l.fetchGen != gen {
						return
					}
					a.hdsLaunchApply(l, agent, cwd, account, full, false)
				})
			}
			opts, ok = full, ok2
		}
	}()
}

// hdsLaunchRefresh asks GET /api/herdr/models?refresh=1 for a new chat's
// picker, bypassing the server cache and updating options in-place. For agy
// with a populated list, it first checks fast=1 so switching to an already-
// cached account updates in milliseconds without running `agy models` again;
// if the catalog is unchanged or still loading, it runs refresh=1 as usual.
func (a *App) hdsLaunchRefresh(l *hdsLaunch) {
	if l == nil || l.backend == nil || l.refreshing {
		return
	}
	l.refreshing = true
	l.rechecking = false
	l.fetchGen++
	gen := l.fetchGen
	b, agent, cwd, account := l.backend, string(l.agent), l.cwd, l.account
	var prevModels []herdr.AgentModelOption
	if agent == "agy" && len(l.opts.Models) > 0 && !l.opts.Loading {
		prevModels = append([]herdr.AgentModelOption(nil), l.opts.Models...)
	}
	go func() {
		if len(prevModels) > 0 {
			fctx, fcancel := context.WithTimeout(a.ctxOrBg(), 10*time.Second)
			fastOpts, fok := b.AgentLaunchOfFast(fctx, agent, cwd, account)
			fcancel()
			if fok && !fastOpts.Loading && len(fastOpts.Models) > 0 {
				normFast := herdr.AgyLaunchModels(fastOpts)
				if !sameLaunchModelIDs(prevModels, normFast.Models) {
					a.update(func() {
						if l.fetchGen != gen {
							return
						}
						l.refreshing = false
						a.hdsLaunchApply(l, agent, cwd, account, fastOpts, true)
					})
					return
				}
			}
		}
		ctx, cancel := context.WithTimeout(a.ctxOrBg(), hdsRefreshTimeout)
		opts, ok := b.AgentLaunchOfRefresh(ctx, agent, cwd, account)
		cancel()
		a.update(func() {
			if l.fetchGen != gen {
				return
			}
			l.refreshing = false
			if !ok {
				a.showError(i18n.T("herdr.launch.problem.failed", "{{command}} failed", "command", agent))
				if !l.loaded || (l.opts.Loading && len(l.opts.Models) == 0) {
					l.asked = false
					time.AfterFunc(hdsLaunchRetryDelay, func() { a.update(func() {}) })
				}
				return
			}
			a.hdsLaunchApply(l, agent, cwd, account, opts, true)
			if opts.Loading && len(l.opts.Models) == 0 {
				l.asked = false
				time.AfterFunc(hdsLaunchRetryDelay, func() { a.update(func() {}) })
			}
		})
	}()
}

// restore puts back the agent's last pick: a model only while the host
// still lists it, a level only while that model takes it.
func (l *hdsLaunch) restore() {
	if l.restored || !l.opts.CanPick() {
		return
	}
	l.restored = true
	var pref hdsLaunchPref
	if !artPrefGet(hdsLaunchPrefKey(l.agent), &pref) {
		return
	}
	if pref.Model != "" {
		if l.opts.Model(pref.Model) != nil {
			l.model = pref.Model
		} else if l.agent == "agy" {
			if base, lv := herdr.AgySplitModel(pref.Model); base != "" && l.opts.Model(base) != nil {
				l.model = base
				if pref.Effort == "" && lv != "" {
					pref.Effort = lv
				}
			}
		}
	}
	if pref.Effort != "" && slices.Contains(l.opts.EffortsFor(l.model), pref.Effort) {
		l.effort = pref.Effort
	}
}

// remember keeps the pick for the agent's next new chat.
func (l *hdsLaunch) remember() {
	var pref hdsLaunchPref
	artPrefGet(hdsLaunchPrefKey(l.agent), &pref)
	pref.Model, pref.Effort = l.model, l.effort
	hdsPushRecent(&pref, l.model)
	artPrefSet(hdsLaunchPrefKey(l.agent), pref)
}

// Args is what the first send starts the agent with.
func (l *hdsLaunch) Args() []string {
	if l == nil || !l.loaded {
		return nil
	}
	return l.opts.Args(l.model, l.effort)
}

func (l *hdsLaunch) setModel(id string) {
	l.touched = true
	l.model = id
	if l.effort != "" && !slices.Contains(l.opts.EffortsFor(id), l.effort) {
		l.effort = ""
	}
	l.remember()
}

func (l *hdsLaunch) setEffort(e string) {
	l.touched = true
	l.effort = e
	l.remember()
}

// hdsLaunchPickers are the model and level chips of a new chat's tool row,
// and their popovers (hds_picker.go); nothing while the host hasn't said.
// An agent with no launch flags (e.g. OpenCode) still shows its configured
// model and thinking level as quiet read-only chips when known.
// hdsLaunchAsks is how often a list that is still loading is asked for: an
// answer waits up to 25 s, and an agent in a distro that has to start first
// may need longer.
const hdsLaunchAsks = 3

// hdsRefreshTimeout covers the server's explicit refresh wait (50s, past the
// 45s CLI deadline) while staying inside ChatBackend.HTTP's 60s timeout.
const hdsRefreshTimeout = 55 * time.Second

// hdsLaunchRetryDelay is how long an unloaded launch picker waits before
// retrying a failed initial fetch or failed refresh from a loading state.
var hdsLaunchRetryDelay = 5 * time.Second

// hdsLaunchProblem is why there is no model to pick, "" for none.
func hdsLaunchProblem(l herdr.AgentLaunch) string {
	p := l.Problem
	if p == nil {
		return ""
	}
	switch p.Code {
	case "missing":
		name, _, _ := strings.Cut(p.Command, " ")
		return i18n.T("herdr.launch.problem.missing", "{{name}} isn't installed there", "name", name)
	case "timeout":
		return i18n.T("herdr.launch.problem.timeout", "{{command}} took too long", "command", p.Command)
	case "empty":
		return i18n.T("herdr.launch.problem.empty", "{{command}} listed no models", "command", p.Command)
	}
	if p.Detail == "" {
		return i18n.T("herdr.launch.problem.failed", "{{command}} failed", "command", p.Command)
	}
	return i18n.T("herdr.launch.problem.failedWith", "{{command}} failed: {{detail}}", "command", p.Command, "detail", p.Detail)
}

func (a *App) hdsLaunchPickers(c *ui.Context, p *theme.Palette, l *hdsLaunch, busy bool) {
	if l == nil || !l.loaded {
		return
	}
	if !l.opts.CanPick() {
		if l.opts.CurrentModel == "" && l.opts.CurrentEffort == "" {
			return
		}
		ui.Row(c.Key("hds-launch-info")).AlignItems(ui.Center).Gap(6.5).MinWidth(0).Shrink(1).Children(func() {
			if l.opts.CurrentModel != "" {
				ui.Text(c.Key("model"), l.opts.ModelName(l.opts.CurrentModel)).FontSize(textXs).LineHeight(lhXs).
					TextColor(p.MutedForeground).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1).MaxWidth(180)
			}
			if l.opts.CurrentEffort != "" {
				ui.Row(c.Key("effort")).AlignItems(ui.Center).Gap(4.875).Shrink(0).Children(func() {
					hdsEffortMeter(c, p, hdsEffortBars(l.opts.Efforts, l.opts.CurrentEffort), p.MutedForeground)
					ui.Text(c, hdsEffortName(l.opts.CurrentEffort)).FontSize(textXs).LineHeight(lhXs).
						TextColor(p.MutedForeground).SingleLine()
				})
			}
		})
		return
	}
	var onRefresh, onOpen func()
	if l.backend != nil {
		onRefresh = func() { a.hdsLaunchRefresh(l) }
		if l.agent == "agy" {
			onOpen = func() { a.hdsLaunchRecheck(l) }
		}
	}
	a.hdsPickers(c, p, &l.hdsPicker, hdsPickerView{
		agent: l.agent, opts: l.opts, launch: true,
		model: l.model, effort: l.effort, checked: l.model,
		levels: l.opts.EffortsFor(l.model), busy: busy,
		modelTitle: i18n.T("herdr.launch.modelTitle", "Model to start on"),
		fallback:   i18n.T("herdr.launch.defaultModel", "Default model"),
		setModel:   l.setModel, setEffort: l.setEffort,
		refreshing: l.refreshing, onRefresh: onRefresh, onOpen: onOpen,
	})
}
