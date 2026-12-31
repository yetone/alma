package app

// Native prompt optimization controls for both the Alma Chat composer and the
// Herdr Agent composer: quiet monochrome Sparkles icon button immediately next
// to the voice/mic button (or send button in Herdr), with an in-flight spinner
// that cancels on second click, 1-click Undo back to the exact pre-optimization
// draft (including Alma @reference chips), and localized error toasts.

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

type poFg struct{}
type poUndoFg struct{}
type poSpin struct{}

type promptOptUndo struct {
	original  string
	optimized string
	tokens    []cmpRefToken
}

type promptOptEntry struct {
	loading bool
	gen     int
	cancel  context.CancelFunc
	sentRaw string
	undo    *promptOptUndo
}

type promptOptState struct {
	entries     map[string]*promptOptEntry
	tip         cvTip
	tipShut     bool
	undoTip     cvTip
	undoTipShut bool
}

func (a *App) poEntry(slot string) *promptOptEntry {
	if a.po.entries == nil {
		a.po.entries = map[string]*promptOptEntry{}
	}
	e := a.po.entries[slot]
	if e == nil {
		e = &promptOptEntry{}
		a.po.entries[slot] = e
	}
	return e
}

// poCancel stops any in-flight optimization for slot and clears its undo state
// when clearUndo is true (e.g. after sending).
func (a *App) poCancel(slot string, clearUndo bool) {
	if a.po.entries == nil {
		return
	}
	e := a.po.entries[slot]
	if e == nil {
		return
	}
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
	if e.loading {
		e.gen++
		e.loading = false
		e.sentRaw = ""
	}
	if clearUndo {
		e.undo = nil
	}
}

func poErrorText(err error) string {
	base := i18n.T("chat.optimizePromptFailed", "Failed to optimize prompt")
	if err == nil {
		return base
	}
	var apiErr *api.Error
	if errors.As(err, &apiErr) && strings.TrimSpace(apiErr.Message) != "" {
		return strings.TrimSpace(apiErr.Message)
	}
	if msg := strings.TrimSpace(err.Error()); msg != "" {
		return base + ": " + msg
	}
	return base
}

func poDraftChangedText() string {
	return i18n.T("chat.optimizePromptDiscarded", "Draft changed — optimization discarded")
}

// cmpRefUnmaterializeForDraft turns inline @[label](alma://...) references in an
// optimized prompt back into clean @label composer chips while preserving token
// metadata from the pre-optimization draft.
func cmpRefUnmaterializeForDraft(text string, orig []cmpRefToken) (string, []cmpRefToken) {
	byURI := make(map[string]cmpRefToken, len(orig))
	for _, t := range orig {
		if t.uri != "" {
			byURI[t.uri] = t
		}
	}

	var out strings.Builder
	var next []cmpRefToken
	usedURI := map[string]cmpRefToken{}
	usedLabel := map[string]string{} // label -> uri

	for i := 0; i < len(text); {
		if text[i] == '@' {
			if m := cmpRefInline.FindStringSubmatchIndex(text[i:]); m != nil {
				label := text[i+m[2] : i+m[3]]
				uri := text[i+m[4] : i+m[5]]
				kind := cmpRefURIKind(uri)
				if prev, ok := byURI[uri]; ok {
					if prev.label != "" {
						label = prev.label
					}
					if prev.kind != "" {
						kind = prev.kind
					}
				}
				if kind != "" && label != "" {
					if existingURI, taken := usedLabel[label]; !taken || existingURI == uri {
						tok := cmpRefToken{label: label, uri: uri, kind: kind}
						if _, seen := usedURI[uri]; !seen {
							usedURI[uri] = tok
							usedLabel[label] = uri
							next = append(next, tok)
						}
						out.WriteByte('@')
						out.WriteString(label)
						i += m[1]
						continue
					}
				}
			}
		}
		out.WriteByte(text[i])
		i++
	}

	plain := out.String()
	// Also keep any original @label tokens that the model kept in short @label form.
	for _, t := range orig {
		if t.uri == "" || t.label == "" {
			continue
		}
		if _, seen := usedURI[t.uri]; seen {
			continue
		}
		if strings.Contains(plain, "@"+t.label) {
			if existingURI, taken := usedLabel[t.label]; !taken || existingURI == t.uri {
				usedURI[t.uri] = t
				usedLabel[t.label] = t.uri
				next = append(next, t)
			}
		}
	}
	return plain, next
}

// poAction renders the Alma Chat prompt-optimize button (and 1-click Undo button
// right after an optimization) immediately to the left of the voice/mic button.
// Streaming a reply does not disable optimization: users can optimize a steer or
// queued follow-up draft while a turn runs; only submitting (creating a new
// thread or side chat) disables it.
func (a *App) poAction(c *ui.Context, p *theme.Palette, key, model string, text *string, submitting bool) {
	slot := "chat:" + key
	e := a.poEntry(slot)
	// Clear undo state once the user manually edits or clears the optimized draft.
	if e.undo != nil && *text != e.undo.optimized {
		e.undo = nil
	}

	loading := e.loading
	if !loading && e.undo == nil && !a.featOn(featOptimize) { // features_shown.go
		return
	}
	canUndo := !loading && e.undo != nil && !submitting
	hasDraft := strings.TrimSpace(*text) != ""
	disabled := !loading && (submitting || !hasDraft || a.client == nil)

	if canUndo {
		undoLabel := i18n.T("chat.undoOptimizePrompt", "Undo optimization")
		ub := cmpAction(c.Key("po-undo-"+key), p, undoLabel, false).Width(29.3)
		if !ub.Hovered() {
			a.po.undoTipShut = false
		}
		if ub.Pressed() {
			a.po.undoTipShut = true
		}
		a.poTooltip(c, p, ub, "po-undo-tip-"+key, &a.po.undoTip, ub.Hovered() && !a.po.undoTipShut, undoLabel)
		ufg := p.MutedForeground
		if ub.Hovered() {
			ufg = p.Foreground
		}
		ufg = fadeColor(ub, poUndoFg{}, ufg, hoverDuration)
		ub.Children(func() {
			ui.Icon(c, luUndo2).Size(13, 13).TextColor(ufg)
		})
		if ub.Clicked() {
			a.po.undoTipShut = true
			u := e.undo
			e.undo = nil
			*text = u.original
			a.draft[key] = u.original
			if s := a.cmpRefS(); s != nil {
				if len(u.tokens) > 0 {
					s.toks[key] = append([]cmpRefToken(nil), u.tokens...)
				} else {
					delete(s.toks, key)
				}
			}
			a.cmp.caret, a.cmp.caretKey = utf8.RuneCountInString(u.original), key
			a.n1NewChatDraftSave(key, u.original)
		}
	}

	label := i18n.T("chat.optimizePrompt", "Optimize prompt")
	tip := label
	if loading {
		tip = i18n.T("chat.optimizePromptCancel", "Optimizing prompt… Click to cancel")
	}
	b := cmpAction(c.Key("po-btn-"+key), p, label, disabled).Width(29.3)
	if !b.Hovered() && !disabled {
		a.po.tipShut = false
	}
	if b.Pressed() {
		a.po.tipShut = true
	}
	a.poTooltip(c, p, b, "po-tip-"+key, &a.po.tip, b.Hovered() && !a.po.tipShut && !disabled, tip)
	hovered := b.Hovered() && !disabled
	fg := p.MutedForeground
	if loading || hovered {
		fg = p.Foreground
	}
	fg = fadeColor(b, poFg{}, fg, hoverDuration)
	b.Children(func() {
		if loading {
			ic := ui.Icon(c, cmpLoader2).Size(13, 13).TextColor(fg)
			ic.Spinning(poSpin{}, time.Second)
		} else {
			ui.Icon(c, cmpSparkles).Size(13, 13).TextColor(fg)
		}
	})
	if b.Clicked() && !disabled {
		a.po.tipShut = true
		if loading {
			a.poCancel(slot, false)
		} else {
			a.poStartChat(key, model, *text)
		}
	}
}

func (a *App) poStartChat(key, model, raw string) {
	if a.client == nil || strings.TrimSpace(raw) == "" {
		return
	}
	slot := "chat:" + key
	e := a.poEntry(slot)
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
	e.gen++
	gen := e.gen
	ctx, cancel := context.WithCancel(context.Background())
	e.loading = true
	e.cancel = cancel
	e.sentRaw = raw
	e.undo = nil

	var origTokens []cmpRefToken
	if s := a.cmp.refs; s != nil && len(s.toks[key]) > 0 {
		origTokens = append([]cmpRefToken(nil), s.toks[key]...)
	}
	materialized := a.cmpRefMaterialize(key, raw)
	cl := a.client
	req := api.PromptOptimizeRequest{
		Prompt:   materialized,
		Model:    model,
		ThreadID: key,
		Mode:     "chat",
	}

	go func() {
		res, err := cl.OptimizePrompt(ctx, req)
		cancel()
		a.update(func() {
			cur := a.poEntry(slot)
			if cur.gen != gen {
				return
			}
			cur.loading = false
			cur.cancel = nil
			cur.sentRaw = ""
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				a.showError(poErrorText(err))
				return
			}
			if (key == "" && a.cmp.submitting) || (ux34IsDraftKey(key) && ux34Busy[key]) {
				return
			}
			plain, nextTokens := cmpRefUnmaterializeForDraft(res.Prompt, origTokens)
			if strings.TrimSpace(plain) == "" {
				return
			}
			// Do not clobber text the user manually edited mid-flight.
			if a.draft[key] != raw {
				a.showToast(poDraftChangedText())
				return
			}
			cur.undo = &promptOptUndo{
				original:  raw,
				optimized: plain,
				tokens:    origTokens,
			}
			a.draft[key] = plain
			if s := a.cmpRefS(); s != nil {
				if len(nextTokens) > 0 {
					s.toks[key] = nextTokens
				} else {
					delete(s.toks, key)
				}
			}
			a.cmp.caret, a.cmp.caretKey = utf8.RuneCountInString(plain), key
			a.n1NewChatDraftSave(key, plain)
		})
	}()
}

// hdcPromptOptAction renders the Herdr Agent composer's prompt-optimize button
// (and 1-click Undo button right after optimizing) in the right-side action cluster.
func (a *App) hdcPromptOptAction(c *ui.Context, p *theme.Palette, paneKey string, d *hdcDraft) {
	slot := "herdr:" + paneKey
	e := a.poEntry(slot)
	if e.undo != nil && d.text != e.undo.optimized {
		e.undo = nil
	}

	loading := e.loading
	if !loading && e.undo == nil && !a.featOn(featOptimize) { // features_shown.go
		return
	}
	canUndo := !loading && e.undo != nil && !d.sending
	hasDraft := strings.TrimSpace(d.text) != ""
	disabled := !loading && (d.sending || !hasDraft || a.client == nil)

	if canUndo {
		undoLabel := i18n.T("chat.undoOptimizePrompt", "Undo optimization")
		ub := ghostIcon{w: 22.75, radius: 11.375, icon: 13, fg: p.MutedForeground}.
			build(c.Key("hdc-po-undo"), p, luUndo2, undoLabel)
		ub.Tooltip(undoLabel)
		if ub.Clicked() {
			u := e.undo
			e.undo = nil
			d.text = u.original
			d.caret = utf8.RuneCountInString(u.original)
		}
	}

	label := i18n.T("chat.optimizePrompt", "Optimize prompt")
	tip := label
	if loading {
		tip = i18n.T("chat.optimizePromptCancel", "Optimizing prompt… Click to cancel")
	}
	b := ui.ButtonBase(c.Key("hdc-po-btn")).Size(22.75, 22.75).Radius(11.375).
		Justify(ui.Center).AlignItems(ui.Center).Label(label).Disabled(disabled)
	if !disabled {
		b.Tooltip(tip)
	}
	if b.Hovered() && !disabled {
		b.Background(p.Foreground.Alpha(.08))
	}
	b.Transition(colorFade(150 * time.Millisecond))
	fg := p.MutedForeground
	if loading || (b.Hovered() && !disabled) {
		fg = p.Foreground
	}
	b.Children(func() {
		if loading {
			hdcSpin(c, 12, fg)
		} else {
			ui.Icon(c, cmpSparkles).Size(13, 13).TextColor(fg)
		}
	})
	if b.Clicked() && !disabled {
		if loading {
			a.poCancel(slot, false)
		} else {
			a.poStartHerdr(paneKey, d)
		}
	}
}

func (a *App) poStartHerdr(paneKey string, d *hdcDraft) {
	raw := d.text
	if a.client == nil || strings.TrimSpace(raw) == "" {
		return
	}
	slot := "herdr:" + paneKey
	e := a.poEntry(slot)
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
	e.gen++
	gen := e.gen
	ctx, cancel := context.WithCancel(context.Background())
	e.loading = true
	e.cancel = cancel
	e.sentRaw = raw
	e.undo = nil

	cl := a.client
	req := api.PromptOptimizeRequest{
		Prompt: raw,
		Mode:   "herdr",
	}

	go func() {
		res, err := cl.OptimizePrompt(ctx, req)
		cancel()
		a.update(func() {
			cur := a.poEntry(slot)
			if cur.gen != gen {
				return
			}
			cur.loading = false
			cur.cancel = nil
			cur.sentRaw = ""
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				a.showError(poErrorText(err))
				return
			}
			if d.sending {
				return
			}
			if strings.TrimSpace(res.Prompt) == "" {
				return
			}
			// Do not clobber text the user manually edited mid-flight.
			if d.text != raw {
				a.showToast(poDraftChangedText())
				return
			}
			cur.undo = &promptOptUndo{
				original:  raw,
				optimized: res.Prompt,
			}
			d.text = res.Prompt
			d.caret = utf8.RuneCountInString(res.Prompt)
		})
	}()
}

// poTooltip matches spTooltip's floating popover tooltip above the button.
func (a *App) poTooltip(c *ui.Context, p *theme.Palette, anchor ui.Element, key string, t *cvTip, hovered bool, text string) {
	t.hover(c, hovered, cvTipDelay)
	if !t.pres.shown(t.open) {
		return
	}
	ui.Overlay(c, func() {
		tip := tipShadow(ui.Row(c.Key(key)).Padding(4.875, 9.75).Radius(radiusMd).Background(p.Popover).Border(1, p.Border).AlignItems(ui.Center), p).PassThrough().
			AttachTo(anchor, ui.AnchorTop, ui.AnchorBottom).Margin(0, 0, 6, 0)
		t.pres.radix(tip, t.open, 0, slide, 0.5, 1)
		tip.Children(func() {
			ui.Text(c, text).FontSize(textXs).LineHeight(lhXs).TextColor(p.PopoverForeground).NoWrap()
		})
	})
}
