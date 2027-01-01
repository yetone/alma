package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The home screen with no provider: instead of a hint and a button into
// Settings > Providers (where a new user still had to pick a provider,
// paste a key, fetch models and switch some on — about half of new
// installs never sent a message), the card connects a model in one step.
// It offers what this computer already has (Claude Code, Codex, Magpie,
// Ollama) and takes a pasted API key, guessing its provider from the key.
// Either way the provider is created, its models fetched, a few good ones
// switched on and the first made the default, so the composer above works
// at once.

// frQsMaxModels is how many fetched models are switched on.
const frQsMaxModels = 6

// frQsKeyProviders are the providers a pasted key can be for, as chips.
var frQsKeyProviders = []string{"openai", "anthropic", "gemini", "deepseek", "openrouter", "trustedrouter"}

type frQsState struct {
	probed bool
	found  []string // predefined provider ids found on this computer

	key  string
	show bool   // the key unmasked (ux23_reveal.go)
	pick string // the chip chosen for the key; "" follows the guess

	busy string // the provider id being connected
	err  string

	focus bool // Send was pressed with no model: the key field takes the caret

	// The window's focus as of the last frame, to look again when the user
	// comes back from starting Ollama or installing Claude Code.
	drawn, focused bool
	lookedAt       time.Time
}

// frQsLookAgain is the least time between two looks.
const frQsLookAgain = 3 * time.Second

// frQuickSetup is the card, in place of Main.tsx's hasNoProviders hint.
func (a *App) frQuickSetup(c *ui.Context, p *theme.Palette) {
	st := &a.cv.qs
	if !st.probed && a.client != nil {
		st.probed = true
		st.lookedAt = c.Now()
		a.frQsLook()
	}
	focused := c.WindowFocused()
	if st.drawn && focused && !st.focused && c.Now().Sub(st.lookedAt) >= frQsLookAgain {
		st.lookedAt = c.Now()
		a.frQsLook()
	}
	st.drawn, st.focused = true, focused
	ui.Column(c).WidthPercent(100).MaxWidth(494).MinWidth(0).Margin(26, 0, 0, 0).Gap(9.75).Children(func() {
		ui.Text(c, i18n.T("main.quickSetup.title", "Connect a model to start chatting")).
			FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground).AlignSelf(ui.Center)
		for _, id := range st.found {
			a.frQsFoundRow(c, p, st, id)
		}
		a.frQsKeyRow(c, p, st)
		if st.err != "" {
			ui.Text(c, st.err).FontSize(textXs).LineHeight(lhXs).TextColor(p.Destructive)
		}
		ui.Row(c).AlignSelf(ui.Center).Gap(6.5).AlignItems(ui.Center).Children(func() {
			// Where the chosen provider's keys are made, as in Settings.
			if link, ok := provAPIKeyLinks[st.target()]; ok {
				if frQsFootLink(c.Key("qs-get-key"), p, provT("settings.providersUi.getKey"), siExternalLink) {
					c.OpenURL(link[0])
				}
			}
			if frQsFootLink(c.Key("qs-more"), p, i18n.T("main.quickSetup.moreProviders", "More providers"), nil) {
				st.err = ""
				a.showSettings("providers", "")
			}
		})
	})
}

// frQsFootLink is one of the quiet links under the card.
func frQsFootLink(c *ui.Context, p *theme.Palette, label string, icon *ui.SVG) bool {
	b := ui.ButtonBase(c).Padding(3.25, 6.5).Gap(sgStep4).Radius(6).AlignItems(ui.Center).Label(label)
	fg := p.MutedForeground
	if b.Hovered() {
		fg = p.Foreground
	}
	b.Children(func() {
		ui.Text(c, label).FontSize(textXs).LineHeight(lhXs).TextColor(fg)
		if icon != nil {
			ui.Icon(c, icon).Size(9.75, 9.75).TextColor(fg)
		}
	})
	return b.Clicked()
}

// target is the provider the key is for: the chip picked, else the guess.
func (st *frQsState) target() string {
	if st.pick != "" {
		return st.pick
	}
	return frQsGuess(st.key)
}

// frQuickSetupEnable is the card when providers exist but no model is
// enabled: the same guidance, pointing at Settings → Providers.
func (a *App) frQuickSetupEnable(c *ui.Context, p *theme.Palette) {
	ui.Column(c).WidthPercent(100).MaxWidth(494).MinWidth(0).Margin(26, 0, 0, 0).Gap(9.75).Children(func() {
		ui.Text(c, i18n.T("main.quickSetup.noEnabledTitle", "No models are enabled")).
			FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground).AlignSelf(ui.Center)
		ui.Text(c, i18n.T("main.quickSetup.noEnabledBody", "Enable at least one model in Settings to start chatting.")).
			FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).AlignSelf(ui.Center).TextAlign(ui.Center)
		enable := sButton(c.Key("qs-enable"), p, btnPrimary, i18n.T("main.quickSetup.enableModels", "Enable models in Settings"), false).AlignSelf(ui.Center)
		if st := &a.cv.qs; st.focus {
			st.focus = false
			enable.Focus()
		}
		if enable.Clicked() {
			a.showSettings("providers", "")
		}
	})
}

// frQsFoundRow is one provider found on this computer: logo, name, Use.
func (a *App) frQsFoundRow(c *ui.Context, p *theme.Palette, st *frQsState, id string) {
	d := provPredefByID(id)
	if d == nil {
		return
	}
	ui.Row(c.Key("qs-found-"+id)).Height(44).Padding(0, 6.5, 0, 13).Gap(9.75).AlignItems(ui.Center).
		Radius(swCardRadius).Border(1, p.Border).Children(func() {
		frQsLogo(c, p, d, 16)
		ui.Text(c, d.name).Grow(1).TextAlign(ui.Start).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground)
		if st.busy == id {
			ui.Spinner(c).FontSize(textSm).TextColor(p.MutedForeground).Margin(0, 9.75)
			return
		}
		if sButton(c.Key("qs-use-"+id), p, btnOutlineSm, i18n.T("main.quickSetup.use", "Use"), st.busy != "").Clicked() && st.busy == "" {
			a.frQsConnect(d, "")
		}
	})
}

// frQsKeyRow is the API key field, Connect, and the provider chips under
// it (the guessed one selected).
func (a *App) frQsKeyRow(c *ui.Context, p *theme.Palette, st *frQsState) {
	target := st.target()
	key := strings.TrimSpace(st.key)
	ready := key != "" && target != "" && st.busy == ""
	connect := func() {
		if d := provPredefByID(target); ready && d != nil {
			a.frQsConnect(d, key)
		}
	}
	ui.Row(c).Gap(6.5).AlignItems(ui.Center).Children(func() {
		in := ux23Mask(provInput(c.Key("qs-key"), p, &st.key, i18n.T("main.quickSetup.keyPlaceholder", "Paste an API key")), st.show).Grow(1).MinWidth(0)
		if st.focus {
			st.focus = false
			in.Focus()
		}
		if in.Changed() {
			st.err = ""
		}
		if in.Submitted() {
			connect()
		}
		if st.key != "" {
			ux23Reveal(c, p, &st.show, swControlH)
		}
		if st.busy != "" && st.busy == target && key != "" {
			ui.Spinner(c).FontSize(textSm).TextColor(p.MutedForeground).Margin(0, 9.75)
			return
		}
		if sButton(c.Key("qs-connect"), p, btnPrimary, i18n.T("main.quickSetup.connect", "Connect"), !ready).Clicked() {
			connect()
		}
	})
	ui.Row(c).Gap(4.875).Wrap().Children(func() {
		for _, id := range frQsKeyProviders {
			d := provPredefByID(id)
			if d == nil {
				continue
			}
			on := id == target
			b := ui.ButtonBase(c.Key("qs-chip-"+id)).Height(24).Padding(0, 8.125).Gap(4.875).Radius(999).AlignItems(ui.Center).Label(d.name)
			fg := p.MutedForeground
			switch {
			case on:
				b.Background(p.Muted).Border(1, p.Foreground.Alpha(0.25))
				fg = p.Foreground
			case b.Hovered():
				b.Background(rowHover(p)).Border(1, ui.Transparent)
				fg = p.Foreground
			default:
				b.Border(1, ui.Transparent)
			}
			b.Transition(colorFade(hoverDuration))
			if b.Clicked() {
				st.pick = id
				st.err = ""
			}
			b.Children(func() {
				frQsLogo(c, p, d, 12)
				ui.Text(c, d.name).FontSize(textXs).LineHeight(lhXs).TextColor(fg)
			})
		}
	})
}

// frQsLogo is a provider's logo for the card: Claude Code and Codex by
// their makers' marks rather than ACP's terminal.
func frQsLogo(c *ui.Context, p *theme.Palette, d *provDef, size float32) {
	color := p.Foreground.Alpha(0.6)
	switch d.id {
	case "claude-code-acp":
		if s := provBrand("Claude"); s != nil {
			ui.Icon(c, s).Size(size, size).Shrink(0).TextColor(color)
			return
		}
	case "codex-acp":
		if s := provBrand("OpenAI"); s != nil {
			ui.Icon(c, s).Size(size, size).Shrink(0).TextColor(color)
			return
		}
	}
	icon := ""
	if provPresetIcons[d.id] != nil {
		icon = d.id
	}
	provLogo(c, p, d.typ, icon, size, color)
}

// frQsConnect creates the provider, fetches its models, switches the
// best few on and makes the first the default. A provider whose models
// can't be fetched (a wrong key, an agent that won't start) is removed
// again, so a failed try leaves nothing half set up.
func (a *App) frQsConnect(d *provDef, apiKey string) { a.frQsConnectThen(d, apiKey, nil) }

// frQsConnectThen is frQsConnect that then calls done, on the UI thread,
// with why it failed ("" when it didn't).
func (a *App) frQsConnectThen(d *provDef, apiKey string, done func(failed string)) {
	cl := a.client
	if cl == nil {
		return
	}
	st := &a.cv.qs
	st.busy, st.err = d.id, ""
	body := provPredefBody(d, apiKey)
	go func() {
		refused := false
		fail := func(msg string) {
			a.update(func() {
				st.busy = ""
				a.cv.provDirty = true
				why := i18n.T("main.quickSetup.failed", "Couldn't connect: {{error}}", "error", msg)
				if refused {
					why = i18n.T("main.quickSetup.keyRefused", "{{provider}} didn't accept this key. Check that it's complete and still active.", "provider", d.name)
				}
				if done != nil {
					done(why)
					return
				}
				st.err = why
			})
		}
		var pr *api.ProvConfig
		var err error
		undo := func(ctx context.Context) { _ = cl.ProvDelete(ctx, pr.ID) }
		if old := frQsKeyless(a.ctx, cl, d.id); old != nil && apiKey != "" {
			// Switched on in Settings, its key never pasted: the key goes
			// into that one, and a failed try takes the key back out.
			was := map[string]any{"apiKey": "", "enabled": old.Enabled}
			pr, err = cl.ProvUpdate(a.ctx, old.ID, map[string]any{"apiKey": apiKey, "enabled": true})
			undo = func(ctx context.Context) { _, _ = cl.ProvUpdate(ctx, old.ID, was) }
		} else {
			pr, err = cl.ProvCreate(a.ctx, body)
		}
		if err != nil {
			fail(err.Error())
			return
		}
		r, err := cl.ProvFetchModels(a.ctx, pr.ID)
		var ids []string
		var avail []map[string]any
		if err == nil {
			if r.Models != nil {
				for _, m := range r.Models {
					// One that embeds is for memory; a chat can't use it.
					if caps, _ := m["capabilities"].(map[string]any); !provBool(caps["embedding"]) {
						ids = append(ids, provMID(m))
					}
					avail = append(avail, map[string]any{"id": provMID(m), "name": provMName(m), "isManual": false})
				}
			} else {
				for _, item := range r.Data {
					id, name := a2ModelIDName(item)
					ids = append(ids, id)
					avail = append(avail, map[string]any{"id": id, "name": name, "isManual": false})
				}
			}
		}
		chosen := frQsPickModels(d.id, ids)
		if err == nil && len(chosen) == 0 {
			err = errNoModels
		}
		// A pasted key is tried for real: the server answers a refused
		// key's model fetch with its built-in list (Anthropic's fallback),
		// so a list alone does not prove the key works.
		if err == nil && apiKey != "" {
			var tr *api.ProvTestResult
			if tr, err = cl.ProvTest(a.ctx, pr.ID, chosen[0]); err == nil && !tr.Success {
				err = frQsErr(tr.Error)
				if tr.Error == "" {
					err = frQsErr("the key was refused")
				}
			}
		}
		if err == nil {
			_, err = cl.ProvUpdateModels(a.ctx, pr.ID, chosen, avail)
		}
		if err != nil {
			undo(context.WithoutCancel(a.ctx))
			msg := err.Error()
			refused = apiKey != "" && frQsKeyRefused(err)
			if err == errNoModels {
				msg = i18n.T("main.quickSetup.noModels", "No models were found for this provider.")
			}
			fail(msg)
			return
		}
		model := pr.ID + ":" + chosen[0]
		a.update(func() {
			st.busy, st.key, st.pick = "", "", ""
			if a.defaultModel == "" {
				a.defaultModel = model
				chat := map[string]any{}
				if cur, ok := a.settingsTree["chat"].(map[string]any); ok {
					for k, v := range cur {
						chat[k] = v
					}
				}
				chat["defaultModel"] = model
				if a.settingsTree != nil {
					a.settingsTree["chat"] = chat
				}
				go func() { _ = cl.UpdateSettings(a.ctx, map[string]any{"chat": chat}) }()
			}
			a.provModelsChanged()
			if done != nil {
				done("")
			}
		})
	}()
}

type frQsErr string

func (e frQsErr) Error() string { return string(e) }

const errNoModels = frQsErr("no models")

// frQsUsable is whether a provider can be asked for models: any but one of
// the card's own (frQsKeyProviders), switched on in Settings and left
// without its key. Counted as set up, it put "No models are enabled" in
// the place of the card that asks for the key.
func frQsUsable(p api.Provider) bool {
	if p.APIKey != "" || !slices.Contains(frQsKeyProviders, p.ID) {
		return true
	}
	d := provPredefByID(p.ID)
	return d == nil || (p.BaseURL != "" && p.BaseURL != d.baseURL) // a gateway of the user's own may need none
}

// frQsKeyless is the provider id as it stands without a key, or nil.
func frQsKeyless(ctx context.Context, cl *api.Client, id string) *api.Provider {
	ps, err := cl.Providers(ctx)
	if err != nil {
		return nil
	}
	for i := range ps {
		if ps[i].ID == id && !frQsUsable(ps[i]) {
			return &ps[i]
		}
	}
	return nil
}

// frQsRefusals are the words of the providers' own "wrong key" answers.
var frQsRefusals = []string{
	"unauthorized", "invalid api key", "invalid_api_key", "incorrect api key", "api key not valid", "api_key_invalid",
	"invalid x-api-key", "authentication_error", "authentication fails", "no auth credentials", "user not found",
}

// frQsKeyRefused is whether a failed try means the provider turned the key
// down, rather than a network that is down or a region it does not serve
// (a 403), whose own words say more.
func frQsKeyRefused(err error) bool {
	s := err.Error()
	var pe *api.ProvError
	if errors.As(err, &pe) {
		if pe.Status == http.StatusUnauthorized {
			return true
		}
		s += " " + pe.Details
	}
	s = strings.ToLower(s)
	return slices.ContainsFunc(frQsRefusals, func(w string) bool { return strings.Contains(s, w) })
}

// frQsGuess is the provider an API key looks like it is for, or "".
func frQsGuess(key string) string {
	k := strings.TrimSpace(key)
	switch {
	case strings.HasPrefix(k, "sk-ant-"):
		return "anthropic"
	case strings.HasPrefix(k, "sk-or-"):
		return "openrouter"
	case strings.HasPrefix(k, "sk-tr-"):
		return "trustedrouter"
	case strings.HasPrefix(k, "AIza"):
		return "gemini"
	case strings.HasPrefix(k, "sk-proj-"), strings.HasPrefix(k, "sk-svcacct-"), strings.HasPrefix(k, "sk-admin-"):
		return "openai"
	case strings.HasPrefix(k, "sk-"):
		// DeepSeek's keys are sk- and 32 hex digits; OpenAI's legacy keys
		// are longer and mixed-case.
		if rest := k[3:]; len(rest) == 32 && strings.Trim(strings.ToLower(rest), "0123456789abcdef") == "" {
			return "deepseek"
		}
		return "openai"
	}
	return ""
}

// frQsPrefer ranks a provider's model ids: the first pattern a model id
// contains is its rank, and within a rank the later version (the
// larger id) comes first.
var frQsPrefer = map[string][]string{
	"anthropic":       {"sonnet", "opus", "haiku"},
	"claude-code-acp": {"sonnet", "opus", "haiku", "default"},
	"openai":          {"gpt-5", "gpt-4.1", "gpt-4o", "o4", "o3"},
	"codex-acp":       {"gpt-5", "codex"},
	"gemini":          {"gemini-3", "gemini-2.5-pro", "gemini-2.5-flash", "gemini-2"},
	"openrouter":      {"anthropic/claude-sonnet", "openai/gpt-5", "google/gemini-2.5-pro", "deepseek/"},
	"trustedrouter":   {"anthropic/claude-sonnet", "openai/gpt-5", "google/gemini-2.5-pro", "deepseek/"},
}

// frQsSkip are model kinds a chat never uses.
var frQsSkip = []string{"embed", "tts", "whisper", "dall-e", "image", "audio", "moderation", "realtime", "transcribe", "search", "rerank", "vision-preview"}

// frQsPickModels is the models to switch on: those matching the
// provider's preferences first, then the rest in the provider's order,
// at most frQsMaxModels.
func frQsPickModels(provider string, ids []string) []string {
	prefer := frQsPrefer[provider]
	type ranked struct {
		id   string
		rank int
		pos  int
	}
	var rs []ranked
	seen := map[string]bool{}
	for i, id := range ids {
		low := strings.ToLower(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		skip := false
		for _, s := range frQsSkip {
			if strings.Contains(low, s) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		rank := len(prefer)
		for j, pat := range prefer {
			if strings.Contains(low, pat) {
				rank = j
				break
			}
		}
		rs = append(rs, ranked{id, rank, i})
	}
	sort.SliceStable(rs, func(i, j int) bool {
		if rs[i].rank != rs[j].rank {
			return rs[i].rank < rs[j].rank
		}
		if rs[i].rank < len(prefer) {
			return rs[i].id > rs[j].id
		}
		return rs[i].pos < rs[j].pos
	})
	var out []string
	for _, r := range rs {
		if len(out) == frQsMaxModels {
			break
		}
		out = append(out, r.id)
	}
	return out
}

// frQsProbe finds what this computer can already talk to, in the order
// the card shows it. A variable for the tests: what the test host has
// installed is not theirs to show.
var frQsProbe = frQsProbeHere

// frQsLook asks for it, off the UI thread. A server on another computer
// can't start this one's agents.
func (a *App) frQsLook() {
	if a.client == nil || a.client.Remote {
		return
	}
	probe := frQsProbe
	go func() {
		found := probe()
		a.update(func() {
			// Not the row being connected from under its spinner.
			st := &a.cv.qs
			if slices.Contains(st.found, st.busy) && !slices.Contains(found, st.busy) {
				return
			}
			st.found = found
		})
	}()
}

func frQsProbeHere() []string {
	var out []string
	home, _ := os.UserHomeDir()
	if frQsHasBin("claude", home, ".local/bin/claude", ".claude/local/claude") {
		out = append(out, "claude-code-acp")
	}
	if fi, err := os.Stat(filepath.Join(home, ".codex", "auth.json")); err == nil && !fi.IsDir() {
		out = append(out, "codex-acp")
	}
	if frQsGet(magpieGatewayBaseURL+"/models", nil) {
		out = append(out, "magpie")
	}
	if frQsGet("http://127.0.0.1:11434/api/tags", func(b []byte) bool {
		var r struct {
			Models []json.RawMessage `json:"models"`
		}
		return json.Unmarshal(b, &r) == nil && len(r.Models) > 0
	}) {
		out = append(out, "ollama")
	}
	return out
}

// frQsHasBin is whether a command is on PATH or at one of the places its
// installer puts it (a Finder-launched app has a short PATH).
func frQsHasBin(name, home string, homeRel ...string) bool {
	if _, err := exec.LookPath(name); err == nil {
		return true
	}
	var paths []string
	for _, r := range homeRel {
		paths = append(paths, filepath.Join(home, r))
	}
	if runtime.GOOS != "windows" {
		paths = append(paths, "/opt/homebrew/bin/"+name, "/usr/local/bin/"+name)
	} else {
		paths = append(paths, filepath.Join(home, "AppData", "Roaming", "npm", name+".cmd"))
	}
	for _, p := range paths {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return true
		}
	}
	return false
}

// frQsGet is whether a quick GET answers 200 (and ok accepts the body).
func frQsGet(url string, ok func([]byte) bool) bool {
	cl := &http.Client{Timeout: 800 * time.Millisecond}
	resp, err := cl.Get(url)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	if ok == nil {
		return true
	}
	var b []byte
	buf := make([]byte, 32<<10)
	for len(b) < 1<<20 {
		n, err := resp.Body.Read(buf)
		b = append(b, buf[:n]...)
		if err != nil {
			break
		}
	}
	return ok(b)
}
