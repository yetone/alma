package app

// Native prompt optimization controls for both the Alma Chat composer and the
// Herdr Agent composer: quiet monochrome Sparkles icon button immediately next
// to the voice/mic button (or send button in Herdr), with opt-in SSE streaming
// progress, an in-flight spinner that cancels on second click (or shortcut),
// bounded multi-level Undo back through every optimization to the true initial
// draft (preserving Alma @reference chips and <skill> chips), per-slot tooltip
// state, bounded slot eviction, and localized error toasts.

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	poMaxUndo          = 10
	poMaxEntries       = 64
	poMaxAttLabels     = 12
	poStreamUpdateMin  = 40 * time.Millisecond
	poStreamSnippetMax = 44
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
	loading  bool
	gen      int
	cancel   context.CancelFunc
	sentRaw  string
	streamed string
	undo     []promptOptUndo

	// Per-slot tooltip state so split panes and side-chats never contend.
	tip         cvTip
	tipShut     bool
	undoTip     cvTip
	undoTipShut bool

	lastUsed uint64
}

type promptOptState struct {
	entries map[string]*promptOptEntry
	seq     uint64
}

func (a *App) poEntry(slot string) *promptOptEntry {
	if a.po.entries == nil {
		a.po.entries = map[string]*promptOptEntry{}
	}
	a.po.seq++
	e := a.po.entries[slot]
	if e == nil {
		e = &promptOptEntry{lastUsed: a.po.seq}
		a.po.entries[slot] = e
		if len(a.po.entries) > poMaxEntries {
			a.poEvict(slot)
		}
		return e
	}
	e.lastUsed = a.po.seq
	return e
}

// poEvict deletes the oldest idle entries (not loading, empty undo stack) while
// len(a.po.entries) exceeds poMaxEntries, so closed threads never leak memory.
func (a *App) poEvict(keep string) {
	for len(a.po.entries) > poMaxEntries {
		victim := ""
		var oldest uint64
		for k, e := range a.po.entries {
			if k == keep || e.loading || len(e.undo) > 0 {
				continue
			}
			if victim == "" || e.lastUsed < oldest {
				victim, oldest = k, e.lastUsed
			}
		}
		if victim == "" {
			return
		}
		delete(a.po.entries, victim)
	}
}

func (a *App) poMaybeEvict(keep string) {
	if len(a.po.entries) > poMaxEntries {
		a.poEvict(keep)
	}
}

// poDeleteSlot cancels any in-flight optimization and removes slot from the map
// (used when a thread/draft is deleted so protected undo entries never linger).
func (a *App) poDeleteSlot(slot string) {
	if a.po.entries == nil {
		return
	}
	a.poCancel(slot, true)
	delete(a.po.entries, slot)
}

// poPushUndo pushes an optimization step onto the bounded undo stack. When the
// stack is already at poMaxUndo, the two oldest steps are folded together so
// e.undo[0] always preserves the true initial draft and its original @ref tokens.
func poPushUndo(e *promptOptEntry, item promptOptUndo) {
	if len(e.undo) > 0 && e.undo[len(e.undo)-1].optimized != item.original {
		e.undo = nil
	}
	if len(e.undo) >= poMaxUndo {
		if len(e.undo) >= 2 {
			e.undo[0].optimized = e.undo[1].optimized
			copy(e.undo[1:], e.undo[2:])
			e.undo = e.undo[:len(e.undo)-1]
		} else {
			e.undo = e.undo[:0]
		}
	}
	e.undo = append(e.undo, item)
}

func poPopUndo(e *promptOptEntry) (promptOptUndo, bool) {
	n := len(e.undo)
	if n == 0 {
		return promptOptUndo{}, false
	}
	top := e.undo[n-1]
	if n == 1 {
		e.undo = nil
	} else {
		e.undo = e.undo[:n-1]
	}
	return top, true
}

func poSyncUndo(e *promptOptEntry, current string) {
	if len(e.undo) > 0 && current != e.undo[len(e.undo)-1].optimized {
		e.undo = nil
	}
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
	becameIdle := false
	if e.loading {
		e.gen++
		e.loading = false
		e.sentRaw = ""
		e.streamed = ""
		if len(e.undo) == 0 {
			becameIdle = true
		}
	}
	if clearUndo {
		e.undo = nil
		becameIdle = true
	}
	if becameIdle {
		a.poMaybeEvict("")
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

// poStreamSnippet formats a compact, single-line trailing preview of streamed
// text for the in-flight status pill (stripping accidental leading fence/tag).
func poStreamSnippet(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "```") {
		if nl := strings.IndexByte(s, '\n'); nl >= 0 {
			s = strings.TrimSpace(s[nl+1:])
		} else {
			return ""
		}
	}
	for _, tag := range []string{"<draft_prompt>", "<optimized_prompt>"} {
		if len(s) >= len(tag) && strings.EqualFold(s[:len(tag)], tag) {
			s = strings.TrimSpace(s[len(tag):])
		}
	}
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return ""
	}
	rs := []rune(s)
	if len(rs) <= poStreamSnippetMax {
		return s
	}
	return "…" + strings.TrimSpace(string(rs[len(rs)-(poStreamSnippetMax-1):]))
}

// poIsWrappedAt reports whether text[start:end] is wrapped in inline backticks
// (`<skill>`) or backslash-escaped (\<skill> / \<skill\>), indicating literal
// code or escaped text rather than a live Alma skill chip.
func poIsWrappedAt(text string, start, end int) bool {
	if start > 0 && text[start-1] == '\\' {
		return true
	}
	if start > 0 && end < len(text) && text[start-1] == '`' && text[end] == '`' {
		return true
	}
	return false
}

// poHasBareSkillToken reports whether text contains a bare (non-backtick,
// non-escaped) <name> chip token.
func poHasBareSkillToken(text, tok string) bool {
	for off := 0; off < len(text); {
		idx := strings.Index(text[off:], tok)
		if idx < 0 {
			return false
		}
		st := off + idx
		en := st + len(tok)
		if !poIsWrappedAt(text, st, en) {
			return true
		}
		off = st + 1
	}
	return false
}

// poExtractSkillTokens returns the ordered, deduplicated enabled <skill> names
// referenced as bare chips in text (ignoring hidden <appshot>/<picked-element>
// blocks and literal code/escaped forms such as `<skill>` or \<skill\>).
func poExtractSkillTokens(text string, enabled map[string]bool) []string {
	if len(enabled) == 0 || !strings.Contains(text, "<") {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	cleaned := cmpHiddenCtx.ReplaceAllString(text, "")
	for _, m := range cmpSkillToken.FindAllStringSubmatchIndex(cleaned, -1) {
		if poIsWrappedAt(cleaned, m[0], m[1]) {
			continue
		}
		name := strings.TrimSpace(cleaned[m[2]:m[3]])
		if name == "" || seen[name] || !enabled[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

// poRestoreSkillTokens ensures every enabled <skill> chip from the original
// draft survives optimization without mutating literal code: if a bare <skill>
// chip is already present it is left untouched; otherwise an accidental
// \<skill\> or `<skill>` escape is unwrapped once, or a dropped chip is
// restored at the front in original order.
func poRestoreSkillTokens(text string, origSkills []string) string {
	if len(origSkills) == 0 {
		return text
	}
	var missing []string
	for _, name := range origSkills {
		tok := "<" + name + ">"
		if poHasBareSkillToken(text, tok) {
			continue
		}
		restored := false
		for _, esc := range []string{`\<` + name + `\>`, `\<` + name + `>`, "`" + tok + "`"} {
			if strings.Contains(text, esc) {
				text = strings.Replace(text, esc, tok, 1)
				restored = true
				break
			}
		}
		if !restored {
			missing = append(missing, tok)
		}
	}
	if len(missing) == 0 {
		return text
	}
	prefix := strings.Join(missing, " ")
	if strings.TrimSpace(text) == "" {
		return prefix
	}
	return prefix + " " + text
}

func poCleanBaseName(name, path string) string {
	v := strings.TrimSpace(name)
	if v == "" {
		v = strings.TrimSpace(path)
	}
	if v == "" {
		return ""
	}
	v = filepath.Base(strings.TrimRight(v, `/\`))
	if v == "." || v == "/" || v == `\` {
		return ""
	}
	return v
}

// poChatAttachments builds compact, non-sensitive attachment labels for chat mode.
func (a *App) poChatAttachments(key string) []string {
	atts := a.cmp.atts[key]
	if len(atts) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(atts), poMaxAttLabels))
	for _, at := range atts {
		if at == nil || at.failed {
			continue
		}
		base := poCleanBaseName(at.name, at.filePath)
		isImg := cmpBitmap(at.mediaType) || strings.HasPrefix(strings.ToLower(at.mediaType), "image/")
		var label string
		switch {
		case isImg && base != "":
			label = "image: " + base
		case isImg:
			label = "image"
		case base != "":
			label = "file: " + base
		}
		if label == "" {
			continue
		}
		out = append(out, label)
		if len(out) >= poMaxAttLabels {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// poChatWorkspace returns a compact non-sensitive workspace label for the chat
// thread when one is already loaded in memory (without triggering network I/O).
func (a *App) poChatWorkspace(key string) string {
	if ux34IsDraftKey(key) {
		if ref := a.ux34RefOf(key); ref != nil {
			return poCleanBaseName("", ref.Cwd)
		}
	}
	id := a.cmpWsSelection(key).id
	if id == "" {
		if base, ok := ux34DraftBase(key); ok && base != "" {
			id = a.cmpWsSelection(base).id
		}
	}
	if id == "" {
		return ""
	}
	if w := a.cmp.ws; w != nil {
		var ws *api.CmpWorkspace
		for i := range w.list {
			if w.list[i].ID == id {
				ws = &w.list[i]
				break
			}
		}
		if ws == nil {
			ws = w.byID[id]
		}
		if ws != nil {
			if name := strings.TrimSpace(ws.Name); name != "" {
				return name
			}
			return poCleanBaseName("", ws.Path)
		}
	}
	if ws := a.sbWorkspace(id); ws != nil {
		if name := strings.TrimSpace(ws.Name); name != "" {
			return name
		}
		return poCleanBaseName("", ws.Path)
	}
	return ""
}

// poHerdrAttachments builds compact, non-sensitive attachment labels for herdr mode.
func poHerdrAttachments(atts []*hdcAtt) []string {
	if len(atts) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(atts), poMaxAttLabels))
	for _, x := range atts {
		if x == nil {
			continue
		}
		base := poCleanBaseName(x.name, x.path)
		var label string
		switch {
		case x.thumb != nil && base != "":
			label = "image: " + base
		case x.thumb != nil:
			label = "image"
		case base != "":
			label = "file: " + base
		}
		if label == "" {
			continue
		}
		out = append(out, label)
		if len(out) >= poMaxAttLabels {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func poHerdrMeta(ps *hdcPaneSt) (workspace, agent string) {
	if ps == nil || ps.sel == nil {
		return "", ""
	}
	pane := ps.sel.Pane
	workspace = strings.TrimSpace(pane.WorkspaceLabel)
	if workspace == "" && strings.TrimSpace(pane.Cwd) != "" {
		workspace = poCleanBaseName("", pane.Cwd)
	}
	if pane.Agent != "" || pane.SessionAgent != "" {
		agent = strings.TrimSpace(pane.AgentName())
	}
	return workspace, agent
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

// poTextKey handles the configurable optimizePrompt shortcut (default Cmd+Alt+P /
// Ctrl+Alt+P) when the Alma Chat composer textarea has focus.
func (a *App) poTextKey(k ui.TextKey, key, model string, busy bool) bool {
	if a.pal.open || !a.palTextKey(k, "optimizePrompt") {
		return false
	}
	slot := "chat:" + key
	e := a.poEntry(slot)
	if !e.loading && !a.featOn(featOptimize) {
		return false
	}
	if e.loading {
		a.poCancel(slot, false)
		a.update(func() {})
		return true
	}
	raw := k.Text()
	if !busy && strings.TrimSpace(raw) != "" && a.client != nil {
		a.draft[key] = raw
		a.poStartChat(key, model, raw)
		a.update(func() {})
	}
	return true
}

// poHerdrTextKey handles the configurable optimizePrompt shortcut when the
// Herdr composer textarea has focus.
func (a *App) poHerdrTextKey(k ui.TextKey, ps *hdcPaneSt, d *hdcDraft) bool {
	if a.pal.open || ps == nil || d == nil || !a.palTextKey(k, "optimizePrompt") {
		return false
	}
	slot := "herdr:" + ps.key
	e := a.poEntry(slot)
	if !e.loading && !a.featOn(featOptimize) {
		return false
	}
	if e.loading {
		a.poCancel(slot, false)
		a.update(func() {})
		return true
	}
	raw := k.Text()
	if !d.sending && strings.TrimSpace(raw) != "" && a.client != nil {
		d.text = raw
		a.poStartHerdr(ps, d)
		a.update(func() {})
	}
	return true
}

func (a *App) poTipWithShortcut(base string) string {
	if k, ok := a.palBinding("optimizePrompt"); ok {
		return base + " (" + kbLabel(k) + ")"
	}
	return base
}

func poRenderStreamPill(c *ui.Context, p *theme.Palette, key, streamed string) {
	preview := poStreamSnippet(streamed)
	if preview == "" {
		return
	}
	ui.Row(c.Key(key)).MaxWidth(160).Shrink(1).MinWidth(0).Height(22).Padding(0, 6.5).Margin(0, 4, 0, 0).
		Radius(radiusSm).Background(p.Muted.Alpha(0.55)).AlignItems(ui.Center).PassThrough().Children(func() {
		ui.Text(c, preview).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
	})
}

// poAction renders the Alma Chat prompt-optimize button (and multi-level Undo
// button after optimization) immediately to the left of the voice/mic button.
func (a *App) poAction(c *ui.Context, p *theme.Palette, key, model string, text *string, busy bool) {
	slot := "chat:" + key
	e := a.poEntry(slot)
	// Clear undo stack once the user manually edits or clears the optimized draft.
	hadUndo := len(e.undo) > 0
	poSyncUndo(e, *text)
	if hadUndo && len(e.undo) == 0 {
		a.poMaybeEvict(slot)
	}

	loading := e.loading
	if !loading && len(e.undo) == 0 && !a.featOn(featOptimize) { // features_shown.go
		return
	}
	canUndo := !loading && len(e.undo) > 0 && !busy
	hasDraft := strings.TrimSpace(*text) != ""
	disabled := !loading && (busy || !hasDraft || a.client == nil)

	if loading {
		poRenderStreamPill(c, p, "po-stream-"+key, e.streamed)
	}

	if canUndo {
		undoLabel := i18n.T("chat.undoOptimizePrompt", "Undo optimization")
		undoTip := undoLabel
		if len(e.undo) > 1 {
			undoTip = undoLabel + " (" + strconv.Itoa(len(e.undo)) + ")"
		}
		ub := cmpAction(c.Key("po-undo-"+key), p, undoLabel, false).Width(29.3)
		if !ub.Hovered() {
			e.undoTipShut = false
		}
		if ub.Pressed() {
			e.undoTipShut = true
		}
		a.poTooltip(c, p, ub, "po-undo-tip-"+key, &e.undoTip, ub.Hovered() && !e.undoTipShut, undoTip)
		ufg := p.MutedForeground
		if ub.Hovered() {
			ufg = p.Foreground
		}
		ufg = fadeColor(ub, poUndoFg{}, ufg, hoverDuration)
		ub.Children(func() {
			ui.Icon(c, luUndo2).Size(13, 13).TextColor(ufg)
		})
		if ub.Clicked() {
			e.undoTipShut = true
			if u, ok := poPopUndo(e); ok {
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
				if len(e.undo) == 0 {
					a.poMaybeEvict(slot)
				}
			}
		}
	}

	label := i18n.T("chat.optimizePrompt", "Optimize prompt")
	tip := a.poTipWithShortcut(label)
	if loading {
		tip = a.poTipWithShortcut(i18n.T("chat.optimizePromptCancel", "Optimizing prompt… Click to cancel"))
	}
	b := cmpAction(c.Key("po-btn-"+key), p, label, disabled).Width(29.3)
	if !b.Hovered() && !disabled {
		e.tipShut = false
	}
	if b.Pressed() {
		e.tipShut = true
	}
	a.poTooltip(c, p, b, "po-tip-"+key, &e.tip, b.Hovered() && !e.tipShut && !disabled, tip)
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
		e.tipShut = true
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
	poSyncUndo(e, raw)
	e.gen++
	gen := e.gen
	ctx, cancel := context.WithCancel(context.Background())
	e.loading = true
	e.cancel = cancel
	e.sentRaw = raw
	e.streamed = ""

	var origTokens []cmpRefToken
	if s := a.cmp.refs; s != nil && len(s.toks[key]) > 0 {
		origTokens = append([]cmpRefToken(nil), s.toks[key]...)
	}
	origSkills := poExtractSkillTokens(raw, a.cmpSkillNames())
	materialized := a.cmpRefMaterialize(key, raw)
	threadID := key
	if base, ok := ux34DraftBase(key); ok {
		threadID = base
	}
	cl := a.client
	req := api.PromptOptimizeRequest{
		Prompt:      materialized,
		Model:       model,
		ThreadID:    threadID,
		Mode:        "chat",
		Attachments: a.poChatAttachments(key),
		Workspace:   a.poChatWorkspace(key),
		Stream:      true,
	}

	go func() {
		var buf strings.Builder
		var lastPost time.Time
		res, err := cl.OptimizePromptStream(ctx, req, func(delta string) {
			buf.WriteString(delta)
			now := time.Now()
			if !lastPost.IsZero() && now.Sub(lastPost) < poStreamUpdateMin {
				return
			}
			lastPost = now
			snap := buf.String()
			a.update(func() {
				cur := a.po.entries[slot]
				if cur != e || cur.gen != gen || !cur.loading {
					return
				}
				cur.streamed = snap
			})
		})
		cancel()
		a.update(func() {
			cur := a.po.entries[slot]
			if cur != e || cur.gen != gen {
				return
			}
			cur.loading = false
			cur.cancel = nil
			cur.sentRaw = ""
			cur.streamed = ""
			if err != nil {
				if errors.Is(err, context.Canceled) {
					a.poMaybeEvict(slot)
					return
				}
				a.poMaybeEvict(slot)
				a.showError(poErrorText(err))
				return
			}
			// Do not clobber text the user manually edited or submitted mid-flight.
			if a.draft[key] != raw {
				a.poMaybeEvict(slot)
				return
			}
			plain, nextTokens := cmpRefUnmaterializeForDraft(res.Prompt, origTokens)
			plain = poRestoreSkillTokens(plain, origSkills)
			if strings.TrimSpace(plain) == "" {
				a.poMaybeEvict(slot)
				return
			}
			poPushUndo(cur, promptOptUndo{
				original:  raw,
				optimized: plain,
				tokens:    origTokens,
			})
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
// (and multi-level Undo button after optimizing) in the right-side action cluster.
func (a *App) hdcPromptOptAction(c *ui.Context, p *theme.Palette, ps *hdcPaneSt, d *hdcDraft) {
	paneKey := ps.key
	slot := "herdr:" + paneKey
	e := a.poEntry(slot)
	hadUndo := len(e.undo) > 0
	poSyncUndo(e, d.text)
	if hadUndo && len(e.undo) == 0 {
		a.poMaybeEvict(slot)
	}

	loading := e.loading
	if !loading && len(e.undo) == 0 && !a.featOn(featOptimize) { // features_shown.go
		return
	}
	canUndo := !loading && len(e.undo) > 0 && !d.sending
	hasDraft := strings.TrimSpace(d.text) != ""
	disabled := !loading && (d.sending || !hasDraft || a.client == nil)

	if loading {
		poRenderStreamPill(c, p, "hdc-po-stream-"+paneKey, e.streamed)
	}

	if canUndo {
		undoLabel := i18n.T("chat.undoOptimizePrompt", "Undo optimization")
		undoTip := undoLabel
		if len(e.undo) > 1 {
			undoTip = undoLabel + " (" + strconv.Itoa(len(e.undo)) + ")"
		}
		ub := ghostIcon{w: 22.75, radius: 11.375, icon: 13, fg: p.MutedForeground}.
			build(c.Key("hdc-po-undo"), p, luUndo2, undoLabel)
		ub.Tooltip(undoTip)
		if ub.Clicked() {
			if u, ok := poPopUndo(e); ok {
				d.text = u.original
				d.caret = utf8.RuneCountInString(u.original)
				if len(e.undo) == 0 {
					a.poMaybeEvict(slot)
				}
			}
		}
	}

	label := i18n.T("chat.optimizePrompt", "Optimize prompt")
	tip := a.poTipWithShortcut(label)
	if loading {
		tip = a.poTipWithShortcut(i18n.T("chat.optimizePromptCancel", "Optimizing prompt… Click to cancel"))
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
			a.poStartHerdr(ps, d)
		}
	}
}

func (a *App) poStartHerdr(ps *hdcPaneSt, d *hdcDraft) {
	if ps == nil || d == nil {
		return
	}
	paneKey := ps.key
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
	poSyncUndo(e, raw)
	e.gen++
	gen := e.gen
	ctx, cancel := context.WithCancel(context.Background())
	e.loading = true
	e.cancel = cancel
	e.sentRaw = raw
	e.streamed = ""

	workspace, agent := poHerdrMeta(ps)
	cl := a.client
	req := api.PromptOptimizeRequest{
		Prompt:      raw,
		Mode:        "herdr",
		Attachments: poHerdrAttachments(d.atts),
		Workspace:   workspace,
		Agent:       agent,
		Stream:      true,
	}

	go func() {
		var buf strings.Builder
		var lastPost time.Time
		res, err := cl.OptimizePromptStream(ctx, req, func(delta string) {
			buf.WriteString(delta)
			now := time.Now()
			if !lastPost.IsZero() && now.Sub(lastPost) < poStreamUpdateMin {
				return
			}
			lastPost = now
			snap := buf.String()
			a.update(func() {
				cur := a.po.entries[slot]
				if cur != e || cur.gen != gen || !cur.loading {
					return
				}
				cur.streamed = snap
			})
		})
		cancel()
		a.update(func() {
			cur := a.po.entries[slot]
			if cur != e || cur.gen != gen {
				return
			}
			cur.loading = false
			cur.cancel = nil
			cur.sentRaw = ""
			cur.streamed = ""
			if err != nil {
				if errors.Is(err, context.Canceled) {
					a.poMaybeEvict(slot)
					return
				}
				a.poMaybeEvict(slot)
				a.showError(poErrorText(err))
				return
			}
			if d.sending || d.text != raw {
				a.poMaybeEvict(slot)
				return
			}
			if strings.TrimSpace(res.Prompt) == "" {
				a.poMaybeEvict(slot)
				return
			}
			poPushUndo(cur, promptOptUndo{
				original:  raw,
				optimized: res.Prompt,
			})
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
