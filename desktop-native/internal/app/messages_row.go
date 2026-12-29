package app

// The message row as ChatMessageCard renders it: the parts grouped into
// activity segments and text, the end-resource cards, the toolbar row
// (Worked for, the hover actions, the send time), and the rows that are not
// messages at all: the day divider and the compaction divider.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// msgUIState is the message rows' view state, keyed by message, segment
// or tool call so that it survives the list recycling rows.
type msgUIState struct {
	segs     map[string]*msgSegState
	rows     map[string]bool // a rail row's detail is open, by tool call
	compact  map[string]bool // a compaction divider's summary is open
	collapse map[string]*msgCollapseState
	derived  map[string]*msgDerived
	sig      []byte            // msgDerive's, written over each time
	failed   map[string]string // a row that panicked: the error boundary

	cullAtEnd bool // the chat list building this row was at its end (msg_toolcull.go)

	foldSnap      []string  // turnfold.go: the collapse regions just folded or opened at once, by key prefix
	foldSnapUntil time.Time // and until when they snap

	editThread, editID string // the user message the composer is editing

	mdDollar    bool   // chat.singleDollarTextMath, as the Options were built
	mdClassic   bool   // ui.replyStyle classic, as the Options were built
	mdStrong    string // ui.strongColor, as the Options were built (msg_strong_color.go)
	mdCodeFont  string // ui.codeFontFamily, as the Options were built (settings_ui_apply.go)
	mdDark      bool
	mdReady     bool
	think       markdown.Options // the thinking body: text-sm, muted
	code        markdown.Options // a bare highlighted block (tool args/results)
	summary     markdown.Options // the compaction summary: prose-xs
	prose       markdown.Options // the assistant's text: .alma-prose
	proseDollar markdown.Options // prose with $...$ math, for models that write it
	thinkDollar markdown.Options // thinking with $...$ math

	media    msgMedia // images: fetched pictures and the lightbox
	trace    msgTraceUI
	rollback msgRollbackUI
	full     msgFullUI // msg_huge.go
}

func (a *App) msgState() *msgUIState {
	s := &a.msgUI
	if s.segs == nil {
		s.segs = map[string]*msgSegState{}
		s.rows = map[string]bool{}
		s.compact = map[string]bool{}
		s.collapse = map[string]*msgCollapseState{}
		s.derived = map[string]*msgDerived{}
		s.failed = map[string]string{}
	}
	return s
}

// chatDollarMath reports whether the user asked every reply to parse $...$.
// Unset stays off: Gemini and Antigravity still get $...$ from the model.
func (a *App) chatDollarMath() bool {
	return truthy(a.settingAt("chat.singleDollarTextMath"))
}

// chatMarkdownExtensions is the shared chat Markdown syntax. Single-dollar
// math is added here only when the setting is on; otherwise each reply
// picks it from the model that wrote it.
func (a *App) chatMarkdownExtensions() parser.Extensions {
	if a.chatDollarMath() {
		return parser.Default | parser.ExtDollarMath
	}
	return parser.Default
}

// replyModelID extracts the bare model identifier from a "providerId:modelId"
// or "plugin:pluginId:providerLocalId:modelId" string, unwrapping dsh JSON
// array IDs (["upstream","model"]), trailing Cursor [params] suffixes, and
// leading gateway/vendor slash prefixes.
func replyModelID(model string) string {
	s := strings.TrimSpace(model)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(s), "plugin:") {
		parts := strings.SplitN(s, ":", 4)
		if len(parts) < 4 {
			return ""
		}
		s = strings.TrimSpace(parts[3])
	} else if i := strings.IndexByte(s, ':'); i >= 0 {
		s = strings.TrimSpace(s[i+1:])
	}
	if strings.HasPrefix(s, "[") {
		var arr []string
		if json.Unmarshal([]byte(s), &arr) != nil || len(arr) == 0 {
			return ""
		}
		s = strings.TrimSpace(arr[len(arr)-1])
	}
	if !strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		if i := strings.IndexByte(s, '['); i > 0 {
			s = strings.TrimSpace(s[:i])
		}
	}
	if i := strings.LastIndexByte(s, '/'); i >= 0 {
		s = strings.TrimSpace(s[i+1:])
	}
	return s
}

// modelUsesSingleDollarMath reports models that write inline math as $...$
// rather than \(...\), matching on the actual model ID rather than the
// provider or proxy prefix.
func modelUsesSingleDollarMath(model string) bool {
	s := strings.ToLower(replyModelID(model))
	if s == "" {
		return false
	}
	for _, nonGemini := range []string{"claude", "sonnet", "opus", "haiku", "gpt", "codex", "grok"} {
		if strings.Contains(s, nonGemini) {
			return false
		}
	}
	return strings.Contains(s, "gemini") ||
		s == "orchestrator" ||
		strings.HasPrefix(s, "orchestrator ") ||
		strings.HasPrefix(s, "orchestrator-") ||
		strings.HasPrefix(s, "orchestrator(")
}

// threadStoredModel returns threadID's persisted Model even when that model
// is currently disabled or its provider has been removed.
func (a *App) threadStoredModel(threadID string) string {
	if threadID == "" {
		return ""
	}
	if ts := a.states[threadID]; ts != nil && ts.data != nil && strings.TrimSpace(ts.data.Model) != "" {
		return ts.data.Model
	}
	if t := a.threadByID(threadID); t != nil && strings.TrimSpace(t.Model) != "" {
		return t.Model
	}
	return ""
}

// msgReplyModel is the model that wrote m: the reply's own metadata when
// it has it, else the thread's stored model, else the usable fallback.
func (a *App) msgReplyModel(m *api.Message) string {
	if m != nil {
		var id string
		if msgMeta(m, "model", &id) && id != "" {
			return id
		}
		if msgMeta(m, "fallbackModel", &id) && id != "" {
			return id
		}
		if m.ThreadID != "" {
			if model := a.threadStoredModel(m.ThreadID); model != "" {
				return model
			}
			if model := a.pickModelFor(m.ThreadID); model != "" {
				return model
			}
		}
	}
	if model := a.threadStoredModel(a.current); model != "" {
		return model
	}
	return a.pickModel()
}

// msgWantsDollarMath is whether this reply should parse $...$ as math.
func (a *App) msgWantsDollarMath(m *api.Message) bool {
	return a.chatDollarMath() || modelUsesSingleDollarMath(a.msgReplyModel(m))
}

func (a *App) msgProseOpts(p *theme.Palette, m *api.Message) *markdown.Options {
	s := a.msgMarkdown(p)
	if a.msgWantsDollarMath(m) {
		return &s.proseDollar
	}
	return &s.prose
}

func (a *App) msgThinkOpts(p *theme.Palette, m *api.Message) *markdown.Options {
	s := a.msgMarkdown(p)
	if a.msgWantsDollarMath(m) {
		return &s.thinkDollar
	}
	return &s.think
}

// msgMarkdown derives the row's other Markdown looks from a.md.
func (a *App) msgMarkdown(p *theme.Palette) *msgUIState {
	s := a.msgState()
	a.applyMarkdownTheme(p)
	dollar := a.chatDollarMath()
	defer func() { // lt_live.go: live translation, of the thinking too (Discord: jujuxia)
		s.prose.Around, s.think.Around = a.ltAround(&s.prose, p), a.ltAround(&s.think, p)
		s.proseDollar.Around, s.thinkDollar.Around = a.ltAround(&s.proseDollar, p), a.ltAround(&s.thinkDollar, p)
	}()
	classic := a.msgClassicProse()
	strong, _ := a.polSetting("ui", "strongColor").(string)
	codeFont := a.uiCodeFont()
	if s.mdReady && s.mdDark == p.Dark && s.mdDollar == dollar && s.mdClassic == classic && s.mdStrong == strong && s.mdCodeFont == codeFont {
		return s
	}
	s.mdReady, s.mdDark, s.mdDollar, s.mdClassic, s.mdStrong, s.mdCodeFont = true, p.Dark, dollar, classic, strong, codeFont
	derive := func(o *markdown.Options, size, lh float32, fg ui.Color) {
		msgCopyOptions(o, &a.md)
		th := *a.md.Theme
		th.FontSize = size
		th.LineHeight = lh / size
		th.CodeSize = (size * .9) / size
		th.Text, th.Strong, th.Marker = fg, fg, fg
		o.Theme = &th
	}
	derive(&s.think, textSm, 18.2, p.MutedForeground)
	s.think.Theme.BlockSpacing = 3.25 / textSm // [&_p]:my-1
	// The summary's prose classes have no plugin behind them: preflight
	// text, 13px at 1.5, headings as plain text, no margins.
	derive(&s.summary, textBody, 19.5, p.Foreground)
	const none = 1e-4 // a zero takes the theme default
	s.summary.Theme.BlockSpacing, s.summary.Theme.StrongWeight = none, 700
	for i := range s.summary.Theme.Headings {
		s.summary.Theme.Headings[i] = markdown.HeadingStyle{Size: 1, Weight: 400, Color: p.Foreground, Top: none, Bottom: none}
	}
	msgCopyOptions(&s.prose, &a.md)
	pth := *a.md.Theme
	msgProseTheme(&pth, p)
	if classic {
		msgClassicTheme(&pth, a.md.Theme, p)
	}
	if col, ok := msgStrongColor(strong); ok {
		pth.Strong = col
	}
	s.prose.Theme = &pth
	s.prose.Block = a.msgImageBlock(p)
	s.prose.Overlay = a.msgTableOverlay(p)
	// chat.singleDollarTextMath: $x$ is math too (remark-math's
	// singleDollarTextMath), in the reply and its thinking.
	ext := a.chatMarkdownExtensions()
	s.prose.Extensions = ext
	s.think.Extensions = ext
	msgCopyOptions(&s.code, &a.md)
	s.code.CodeBlock = func(c *ui.Context, b *markdown.CodeBlockView) {
		// pre p-4: Body pads em(0.25) on top.
		ui.Column(c).Padding(13-3.25, 0, 0, 0).Children(func() { b.Body(c) })
	}
	a.msgMdExtras(p, s)         // messages_md_ext.go
	a.msgSelectionOptions(p, s) // messages_chrome_ext.go
	a.srcMdOptions(p, s)        // src_cite.go
	a.mxMdOptions(p, s)         // mx_links.go
	a.tsMdOptions(p, s)         // ts_fileref.go
	a.w5MdOptions(p, s)         // w5_media.go
	msgCopyChatOptions(&s.proseDollar, &s.prose)
	s.proseDollar.Extensions = s.prose.Extensions | parser.ExtDollarMath
	msgCopyChatOptions(&s.thinkDollar, &s.think)
	s.thinkDollar.Extensions = s.think.Extensions | parser.ExtDollarMath
	return s
}

// msgCopyChatOptions copies a chat Markdown look, including the extras
// msgCopyOptions leaves behind (emoji, cites, file links, translation).
func msgCopyChatOptions(dst, src *markdown.Options) {
	msgCopyOptions(dst, src)
	dst.HardBreaks = src.HardBreaks
	dst.LinkIcon, dst.LinkLabel = src.LinkIcon, src.LinkLabel
	dst.LinkObject, dst.LinkElement = src.LinkObject, src.LinkElement
	dst.CodeLink, dst.CodeLinkRev = src.CodeLink, src.CodeLinkRev
	dst.InlineImage, dst.ImageElement = src.InlineImage, src.ImageElement
	dst.InlineEmoji = src.InlineEmoji
	dst.Around, dst.Replace = src.Around, src.Replace
	dst.Appear = src.Appear
	dst.Highlight, dst.Highlighted, dst.HighlightCurrent = src.Highlight, src.Highlighted, src.HighlightCurrent
	dst.Visible = src.Visible
	dst.Revision = src.Revision
}

// msgCopyOptions copies the settings of src into dst, leaving dst's image
// cache its own (Options holds a sync.Map, which must not be copied).
func msgCopyOptions(dst, src *markdown.Options) {
	dst.Theme, dst.Extensions, dst.OnLink = src.Theme, src.Extensions, src.OnLink
	dst.OnLinkClick = src.OnLinkClick
	dst.LoadImage, dst.CodeBlock, dst.Code, dst.WrapCode = src.LoadImage, src.CodeBlock, src.Code, src.WrapCode
	dst.Math, dst.InlineMath, dst.HTML, dst.Block, dst.Overlay = src.Math, src.InlineMath, src.HTML, src.Block, src.Overlay
	dst.Reveal, dst.ShareSelection = src.Reveal, src.ShareSelection
}

var msgMetaMapCache = struct {
	sync.RWMutex
	m map[string]map[string]json.RawMessage
}{m: map[string]map[string]json.RawMessage{}}

// msgMetaRaw returns the raw JSON value for key from m.Metadata.Extra, else
// from m.Message.Metadata (parsed once and cached by JSON text to avoid
// repeated reflection/unmarshaling on every frame; Discord: Shovelry).
func msgMetaRaw(m *api.Message, key string) (json.RawMessage, bool) {
	if raw, ok := m.Metadata.Extra[key]; ok {
		return raw, true
	}
	b := m.Message.Metadata
	if len(b) == 0 {
		return nil, false
	}
	msgMetaMapCache.RLock()
	mm, hit := msgMetaMapCache.m[string(b)]
	msgMetaMapCache.RUnlock()
	if !hit {
		if json.Unmarshal(b, &mm) != nil {
			mm = nil
		}
		msgMetaMapCache.Lock()
		if len(msgMetaMapCache.m) >= 4096 {
			clear(msgMetaMapCache.m)
		}
		msgMetaMapCache.m[string(b)] = mm
		msgMetaMapCache.Unlock()
	}
	if mm == nil {
		return nil, false
	}
	raw, ok := mm[key]
	return raw, ok
}

// msgMeta reads a metadata field: the row's, then the UIMessage's.
func msgMeta(m *api.Message, key string, v any) bool {
	raw, ok := msgMetaRaw(m, key)
	if !ok {
		return false
	}
	switch dst := v.(type) {
	case *bool:
		t := bytes.TrimSpace(raw)
		if bytes.Equal(t, []byte("true")) {
			*dst = true
			return true
		}
		if bytes.Equal(t, []byte("false")) {
			*dst = false
			return true
		}
	case *string:
		t := bytes.TrimSpace(raw)
		if len(t) >= 2 && t[0] == '"' && t[len(t)-1] == '"' && bytes.IndexByte(t[1:len(t)-1], '\\') < 0 {
			*dst = string(t[1 : len(t)-1])
			return true
		}
	}
	return json.Unmarshal(raw, v) == nil
}

func msgMetaBool(m *api.Message, key string) bool {
	raw, ok := msgMetaRaw(m, key)
	if !ok {
		return false
	}
	return bytes.Equal(bytes.TrimSpace(raw), []byte("true"))
}

// msgPlural is i18next's count suffix: English has _one, Chinese and
// Japanese only _other.
func msgPlural(key, one, other string, n int) string {
	l := i18n.Language()
	if n == 1 && !strings.HasPrefix(l, "zh") && !strings.HasPrefix(l, "ja") {
		return i18n.T(key+"_one", one, "count", n)
	}
	return i18n.T(key+"_other", other, "count", n)
}

// msgSentAt is messageSendTime: the row's creation time.
func msgSentAt(m *api.Message) (time.Time, bool) {
	at := m.CreatedAt
	if at == "" {
		at = m.Timestamp
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return time.Time{}, false
	}
	return t.Local(), true
}

// msgRow renders message i of ts as ChatMessageCard does, with the day
// divider above it when its day differs from the previous message's. It
// reports false for nothing: every row is ours.
func (a *App) msgRow(c *ui.Context, p *theme.Palette, ts *threadState, msgs []api.Message, i int, streaming, hovered bool) {
	m := &msgs[i]
	s := a.msgState()
	defer a.x1TxOwn(m.ID)() // x1_translate.go: data-message-id
	// The error boundary: a row that panics renders its error, and the
	// list keeps going (ChatMessageErrorBoundary).
	if e, ok := s.failed[m.ID]; ok {
		a.a1MsgErrorBox(c, p, m, e, func() { delete(s.failed, m.ID) }) // a1_main.go
		return
	}
	defer func() {
		if r := recover(); r != nil {
			log.Printf("message %s: %v", m.ID, r)
			s.failed[m.ID] = fmt.Sprint(r)
		}
	}()
	a.msgDayDivider(c, p, msgs, i)
	// n2: a personalNudge user row (54a6d1fc) is the agent reminding Alma to keep a promise, hidden like a summary.
	if msgMetaBool(m, "isCompactionSummary") || m.Role() == "user" && msgMetaBool(m, "personalNudge") || n4IsSilentReply(m, streaming) || y1IsHiddenDuplicateReply(m) { // n4: 11764307 + a turn answered "（无输出）"; y1: b1a227cd
		return
	}
	if msgMetaBool(m, "isCompactionIndicator") {
		if !cpInlined(msgs, i) { // cp_inline.go: a mid-turn one draws inside its reply
			a.msgCompaction(c, p, m)
		}
		return
	}
	if recoveryInjected(m) { // recovery_chip.go: never the injected text
		if recoveryChipShown(msgs, i) {
			a.msgRecovery(c, p, m)
		}
		return
	}
	a.w4TeamAuthor(c, p, m)            // w4_team.go: a teammate's post says who
	a.n3aReplyQuote(c, p, ts, msgs, m) // n3a_reply.go: 95ca25c0 the quote a reply carries
	if m.Role() == "user" {
		a.msgUser(c, p, ts, msgs, i, hovered)
		return
	}
	a.botAuthorBadge(c, p, m, streaming, i == len(msgs)-1) // bots_chat.go: custom bot identity badge
	if end := ryChainEnd(msgs, i); end > i { // ry_retrychain.go: the attempts a retry resumed, as one reply
		a.msgAssistant(c, p, ts, ryMerged(msgs, i, end), cpInlineFor(msgs, i), streaming, hovered)
		return
	}
	a.msgAssistant(c, p, ts, m, cpInlineFor(msgs, i), streaming, hovered)
}

// msgDayDivider is MessageTimeBoundary: a date between messages sent on
// different days, `my-3 flex items-center gap-3 text-[10px]
// text-muted-foreground/70` with h-px bg-border/50 rules either side.
func (a *App) msgDayDivider(c *ui.Context, p *theme.Palette, msgs []api.Message, i int) {
	if i == 0 {
		return
	}
	cur, ok1 := msgSentAt(&msgs[i])
	prev, ok2 := msgSentAt(&msgs[i-1])
	if !ok1 || !ok2 {
		return
	}
	y1, m1, d1 := cur.Date()
	y2, m2, d2 := prev.Date()
	if y1 == y2 && m1 == m2 && d1 == d2 {
		return
	}
	label := msgLongDate(cur)
	ui.Row(c).Margin(9.75, 0).Gap(9.75).AlignItems(ui.Center).Children(func() {
		rule := p.Border.Alpha(.5)
		ui.Column(c).Grow(1).Height(1).Background(rule)
		ui.Text(c, label).FontSize(10).LineHeight(1.4).TextColor(p.MutedForeground.Alpha(.7)).Unselectable()
		ui.Column(c).Grow(1).Height(1).Background(rule)
	})
}

// msgLongDate is toLocaleDateString(locale, {dateStyle: 'long'}).
func msgLongDate(t time.Time) string {
	l := i18n.Language()
	switch {
	case strings.HasPrefix(l, "zh"), strings.HasPrefix(l, "ja"):
		return fmt.Sprintf("%d年%d月%d日", t.Year(), int(t.Month()), t.Day())
	case strings.HasPrefix(l, "ko"):
		return sxFormatDay(t, true, false)
	}
	return t.Format("January 2, 2006")
}

// msgCompaction is CompactionDivider: a centered pill that opens the
// summary below it.
func (a *App) msgCompaction(c *ui.Context, p *theme.Palette, m *api.Message) {
	s := a.msgMarkdown(p)
	var count, orig, comp int
	var summary string
	msgMeta(m, "compactedMessageCount", &count)
	msgMeta(m, "originalTokens", &orig)
	msgMeta(m, "compactedTokens", &comp)
	msgMeta(m, "compactionSummary", &summary)
	open := s.compact[m.ID]
	ui.Column(c.Key("msg-cmp-" + m.ID)).Padding(13).AlignItems(ui.Center).Children(func() {
		b := ui.ButtonBase(c).Height(28).Padding(0, 13).Gap(9.75).AlignItems(ui.Center).Radius(999).
			Border(1, p.Border.Alpha(.5)).Label(i18n.T("chat.autoCompact.indicatorTitle", "Context Compacted"))
		bg := p.Muted.Alpha(.5)
		if b.Hovered() {
			bg = p.Muted // hover:bg-muted
		}
		b.Background(bg).Transition(colorFade(hoverDuration))
		if b.Clicked() && summary != "" {
			s.compact[m.ID] = !open
		}
		b.Children(func() {
			t := func(str string, fg ui.Color) {
				ui.Text(c, str).FontSize(textXs).LineHeight(lhXs).TextColor(fg).Unselectable()
			}
			ui.Row(c).Gap(4.875).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, msgIcFoldVertical).Size(9.75, 9.75).TextColor(p.Primary)
				t(i18n.T("chat.autoCompact.indicatorTitle", "Context Compacted"), p.MutedForeground)
			})
			if count > 0 && msgMetaBool(m, "compactionTruncated") {
				// The summary model failed and the older messages were dropped: say so (X: @Xezn_w).
				t("•", p.Border)
				t(i18n.T("chat.autoCompact.indicatorTruncated", "{{count}} earlier messages removed without a summary", "count", count), p.Destructive)
			} else if count > 0 {
				t("•", p.Border)
				t(i18n.T("chat.autoCompact.indicatorMessages", "{{count}} messages summarized", "count", count), p.MutedForeground)
			}
			if saved := orig - comp; saved > 0 {
				t("•", p.Border)
				t(i18n.T("chat.autoCompact.indicatorTokens", "saved ~{{saved}} tokens", "saved", msgThousands(saved)), p.MutedForeground)
			}
			if summary != "" {
				ic := ui.Icon(c, msgIcChevronDown).Size(9.75, 9.75).TextColor(p.MutedForeground)
				ic.Rotate(180 * ic.AnimateWith("rot", boolf(open), hoverDuration, twDefault))
			}
		})
		if summary != "" {
			// w-full: the collapse spans the row, the box centered in it.
			ui.Column(c).AlignSelf(ui.Stretch).Children(func() {
				a.msgCollapse(c, "compact:"+m.ID, open, func() {
					ui.Row(c).Justify(ui.Center).Children(func() {
						// mt-2 w-full max-w-2xl rounded-lg border-border/50 bg-muted/20 px-4 py-3 max-h-80
						ui.Column(c).Margin(6.5, 0, 0, 0).WidthPercent(100).MaxWidth(546).MaxHeight(260).Radius(8.125).
							Border(1, p.Border.Alpha(.5)).Background(p.Muted.Alpha(.2)).Padding(9.75, 13).Children(func() {
							ui.Scroll(c).Children(func() { markdown.View(c, summary, &s.summary) })
						})
					})
				})
			})
		}
	})
}

func msgThousands(n int) string {
	s := fmt.Sprint(n)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// msgAssistant is the assistant message: MessageContent (px-4, the parts
// space-y-2), the end resources, then the toolbar row.
// cp is a compaction inside this reply (cp_inline.go), drawn where it kept
// the reply from.
func (a *App) msgAssistant(c *ui.Context, p *theme.Palette, ts *threadState, m *api.Message, cp *api.Message, streaming, hovered bool) {
	defer a.msgPassFor(m)() // msg_pass.go
	d := a.msgDerive(m, streaming)
	mdOpts := a.msgProseOpts(p, m)
	a.w5Floor(m, streaming, ui.Column(c)).Children(func() { // w5_floor.go: useLiveHeightFloor's box
		a.w5FloorContent(c, ts, m, streaming, ui.Column(c).Padding(0, 13, 0, 13).Gap(6.5)).Children(func() { // w5_floor.go: its content
			if v, ok := m.Voice(); ok { // vc_voice.go: the reply read aloud, above its text
				ui.Row(c.Key("vc")).Padding(3.25, 0).Children(func() { a.vcCapsule(c, p, m, v, false) })
			}
			seam, cut := cp != nil, 0
			if seam {
				cut = cpCut(m)
			}
			// Worked for closes the work: before the answer that ends the
			// turn, or under the reply when it ends on a tool.
			wfAt := msgWorkedAt(d, streaming, !streaming && d.workedFor != "" && a.mzBgAgentsCount(m) > 0)
			for gi := range d.groups {
				g := &d.groups[gi]
				last := gi == len(d.groups)-1
				if seam && g.start >= cut {
					a.msgCompaction(c, p, cp)
					seam = false
				}
				if gi == wfAt {
					msgWorkedDivider(c, p, d.workedFor)
				}
				switch g.kind {
				case msgGroupActivity:
					a.msgActivity(c, p, m, g, streaming && last, streaming)
					a.mzSegImages(c, p, ts, m, g) // mz_tools.go
				case msgGroupText:
					pt := &m.Message.Parts[g.start]
					groupKey := "msg-txt-" + strconv.Itoa(g.start)
					if shown, cut := msgCapText(pt.Text); cut { // msg_huge.go: its start, the rest as a file
						ui.Column(c.Key(groupKey+"-huge")).Padding(6.5, 0).Children(func() {
							func() {
								defer a.findMD(mdOpts, m.ID, "t"+strconv.Itoa(g.start))() // ux12_find.go
								markdown.View(c, shown, mdOpts)
							}()
							a.msgHugeNote(c, p, p.MutedForeground, m.ID+"-"+strconv.Itoa(g.start), shown, pt.Text, a.msgWantsDollarMath(m))
						})
						break
					}
					if streaming && last && m.Role() == "assistant" && cvXmasPartial(pt.Text) {
						break // the marker still being written
					}
					if pieces := cvChristmasSplit(pt.Text); len(pieces) > 1 && m.Role() == "assistant" {
						// chatview_christmas.go: the marker is the stocking, never text
						// (ChatMessageCard's renderTextWithChristmasControl).
						ui.Column(c.Key(groupKey+"-xmas")).Padding(6.5, 0).Children(func() {
							for i, piece := range pieces {
								if strings.TrimSpace(piece) != "" {
									key := "t" + strconv.Itoa(g.start) + "-" + strconv.Itoa(i)
									func() {
										defer a.findMD(mdOpts, m.ID, key)()
										if streaming && last && pt.State != "done" {
											markdown.Stream(c.Key(key), piece, mdOpts)
										} else {
											markdown.View(c.Key(key), piece, mdOpts)
										}
									}()
								}
								if i < len(pieces)-1 {
									a.cvChristmasControl(c, m.ID+"-"+strconv.Itoa(g.start)+"-"+strconv.Itoa(i))
								}
							}
						})
						break
					}
					if a.msgTextPart(c, p, ts, m, g.start, streaming && last) {
						break
					}
					prose := ui.Column(c.Key(groupKey)).Padding(6.5, 0)
					a.w5ProseW(c, prose.LayoutBounds()) // w5_media.go: images within text fit it
					prose.Children(func() {
						defer a.findMD(mdOpts, m.ID, "t"+strconv.Itoa(g.start))() // ux12_find.go
						defer a.ctMarkMD(c, p, mdOpts, m.ID)()                    // ct_cite.go: a cite's jump marks its passage
						if streaming && last && pt.State != "done" {
							markdown.Stream(c, a.srcCiteText(c, m, g.start, pt.Text), mdOpts)
						} else {
							markdown.View(c, a.srcCiteText(c, m, g.start, pt.Text), mdOpts)
						}
					})
				case msgGroupTool:
					// Task / ask_user_question / GenerativeUI stand alone:
					// the full tool card.
					a.msgToolCard(c, p, m, &m.Message.Parts[g.start])
					if streaming && last {
						m1StreamCursor(c, p) // m1_streamcursor.go: .with-streaming-cursor::after
					}
				case msgGroupFile:
					a.msgFilePart(c, p, ts, m, g.start)
				case w5GroupReasoning:
					a.w5Reasoning(c, p, ts, m, g, streaming) // w5_reasoning.go
				}
			}
			if seam {
				a.msgCompaction(c, p, cp)
			}
			a.msgAssistantAfter(c, p, ts, m, streaming)
			a.srcMessageSources(c, p, m, streaming) // src_sources.go
			if !streaming && len(d.resources) > 0 {
				a.w5Resources(c, p, m.ID, d) // w5_resources.go
			}
			// n3a_herdrcards.go: 43f548c6
			a.n3aHerdrCards(c, p, m)
			a.d6NoticeActions(c, p, m, streaming) // d6_notice.go: personal-agent approval
			a.d6RoutineChip(c, p, m, streaming)   // d6_notice.go: a routine's reply opens its run
			if wfAt == len(d.groups) {
				msgWorkedDivider(c, p, d.workedFor)
			}
		})
		a.n3aReactionChips(c, p, m, false) // n3a_reactions.go: 9954ba5b
		msgInterrupted(c, p, ts, m, streaming)
		if !streaming {
			a.msgFooter(c, p, ts, m, d, hovered)
		}
	})
}

// msgFooter is the toolbar row: `mt-3 px-2 flex items-center gap-3`, the
// background agents still running, the compact inline usage summary (when
// chat.showTokenUsage is enabled), then the hover actions. Worked for is
// the divider above (msgWorkedDivider).
func (a *App) msgFooter(c *ui.Context, p *theme.Palette, ts *threadState, m *api.Message, d *msgDerived, hovered bool) {
	row := ui.Row(c).Margin(9.75, 0, 0, 0).Padding(0, 6.5).GapX(9.75).GapY(2).Wrap().AlignItems(ui.Center).MinHeight(iconBtn)
	row.Children(func() {
		a.mzBgAgents(c, p, m) // mz_tools.go: in place of Worked for
		a.msgInlineUsage(c, p, ts, m)
		a.msgHoverActions(c, p, ts, m, d, hovered)
	})
}

// msgWorkedAt is where a finished turn's Worked for goes: the index of the
// group it comes before (the closing answer, when work came before it),
// len(groups) for the end of the reply, or -1 for none.
func msgWorkedAt(d *msgDerived, streaming, bgAgents bool) int {
	if streaming || bgAgents || d.workedFor == "" {
		return -1
	}
	n := len(d.groups)
	if n > 1 && d.groups[n-1].kind == msgGroupText {
		return n - 1
	}
	return n
}

// msgWorkedDivider is the turn's completion divider: a hairline, Worked
// for in muted small text, a hairline.
func msgWorkedDivider(c *ui.Context, p *theme.Palette, dur string) {
	ui.Row(c.Key("msg-worked")).Margin(9.75, 0).Gap(9.75).AlignItems(ui.Center).Children(func() {
		rule := p.Border.Alpha(.6)
		ui.Column(c).Grow(1).Height(1).Background(rule)
		ui.Text(c, i18n.T("chat.workedFor", "Worked for {{duration}}", "duration", dur)).
			FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Shrink(0).Unselectable()
		ui.Column(c).Grow(1).Height(1).Background(rule)
	})
}

// msgHoverActions is assistantActions without its own margin: copy, read
// aloud, regenerate, more, the version pager and the time, fading in on
// row hover.
func (a *App) msgHoverActions(c *ui.Context, p *theme.Palette, ts *threadState, m *api.Message, d *msgDerived, hovered bool) {
	btn := ghostIcon{w: iconBtn, radius: radiusXl, icon: 9.8, fg: p.MutedForeground, hoverBg: p.Muted.Alpha(.5)}
	row := ui.Row(c).Height(iconBtn).Gap(3.25).AlignItems(ui.Center)
	toolbarFade(row, hovered || a.msgMenu == m.ID || a.mxMemOpen(m) || a.n3aPickerOpen(m.ID))
	row.Children(func() {
		a.msgMemoryButton(c, p, m, btn) // messages_chrome_ext.go; first, as in Electron
		// n3a_reactions.go
		a.n3aReactButton(c, p, m, btn)
		a.ux24ReplyButton(c, p, ts, m, btn) // ux24_reply.go
		a.w4CopyButton(c, p, btn, m)        // w4_text.go: completion text; hidden when empty
		a.msgReadAloud(c, p, btn, m)
		a.ltButton(c, p, btn) // lt_live.go: Original → Bilingual → Translation
		rb := btn
		rb.disabled = a.pickModel() == ""
		if rb.build(c, p, luRotateCcw, a1RegenLabel(rb.disabled)).Clicked() && !rb.disabled {
			a.regenerate(ts.id, m.ID)
		}
		more := btn.build(c, p, luEllipsis, i18n.T("chat.messageMenu.more", "More"))
		if more.Clicked() {
			a.msgMenu = m.ID
		}
		a.messageMenu(c, p, ts, m, more)
		a.versionNav(c, p, ts, m)
		at := m.CreatedAt
		if at == "" {
			at = m.Timestamp
		}
		if s := clockTime(at); s != "" {
			ui.MarkBlock(ui.Text(c, s).FontSize(11).LineHeight(1.4).TextColor(p.MutedForeground).MarginStart(3.25).Tooltip(fxSentAtFull(at)), true) // fx_locale.go; z6: a <span>, no capture candidate
		}
	})
}

// ---- end resources ----

type msgResource struct {
	path, title, desc string
	typ, target       string // w5: the explicit resource's type and target
	derived           bool   // w5: from a Write/Edit part (a path toAbsolutePath joins)
	edited            bool   // derived: an Edit changed it, not only a Write
}

// msgResourceKinds is fileResourceKind.ts's EXTENSION_TABLE, in order.
var msgResourceKinds = []struct {
	key  string
	exts string
}{
	{"typescript", " ts "}, {"react", " tsx jsx "}, {"javascript", " js mjs cjs "}, {"python", " py "},
	{"java", " java "}, {"rust", " rs "}, {"php", " php "}, {"css", " css scss less sass "},
	{"cplusplus", " cpp cxx cc c hpp hh h "}, {"code", " rb go kt swift m mm cs sql "},
	{"json", " json jsonc "}, {"document", " md mdx markdown mkd mdown txt rtf "}, {"html", " html htm "},
	{"yaml", " yaml yml "}, {"toml", " toml "}, {"document", " xml "},
	{"spreadsheet", " csv tsv xls xlsm xlsx "}, {"artifactDocument", " doc docx "}, {"notebook", " ipynb "},
	{"presentation", " ppt pptx "}, {"shell", " sh bash zsh fish ps1 "}, {"terminal", " dockerfile "},
	{"document", " env dotenv gitignore lock "},
	{"image", " png jpg jpeg gif webp bmp svg ico avif tiff tif "},
	{"build", " build bazel bzl ninja gradle mk makefile "},
	{"hashes", " sha sha1 sha256 md5 checksum sum "}, {"pdf", " pdf "},
	{"folder", " zip gz tgz tar 7z rar bz2 xz "},
}

var msgSpecialBasenames = map[string]string{
	"skill.md": "skill", "dockerfile": "terminal", "makefile": "build", "package.json": "json",
	"package-lock.json": "json", "tsconfig.json": "json", "jsconfig.json": "json",
	".gitignore": "document", ".gitattributes": "document", ".env": "document",
}

func msgBasename(path string) string {
	t := strings.TrimRight(path, "/\\")
	if i := strings.LastIndexAny(t, "/\\"); i >= 0 {
		return t[i+1:]
	}
	return t
}

func msgExt(path string) string {
	n := strings.ToLower(msgBasename(path))
	i := strings.LastIndexByte(n, '.')
	if i <= 0 || i == len(n)-1 {
		return ""
	}
	return n[i+1:]
}

func msgFileKind(path string) string {
	if k, ok := msgSpecialBasenames[strings.ToLower(msgBasename(path))]; ok {
		return k
	}
	if e := msgExt(path); e != "" {
		for _, r := range msgResourceKinds {
			if strings.Contains(r.exts, " "+e+" ") {
				return r.key
			}
		}
	}
	return "file"
}

var msgFileIcons = map[string]*ui.SVG{}

func msgFileIcon(kind string) *ui.SVG {
	if ic, ok := msgFileIcons[kind]; ok {
		return ic
	}
	src, ok := msgFileIconSVG[kind]
	if !ok {
		src = msgFileIconSVG["file"]
	}
	ic := ui.MustParseSVG([]byte(src))
	msgFileIcons[kind] = ic
	return ic
}

// msgLocation is classifyResourceLocation, without a workspace: temp or
// global by path.
func msgLocation(path string) string {
	n := strings.ReplaceAll(path, "\\", "/")
	low := strings.ToLower(n)
	for _, pre := range []string{"/tmp/", "/var/tmp/", "/var/folders/", "/private/var/folders/"} {
		if strings.HasPrefix(n, pre) {
			return "temp"
		}
	}
	if strings.Contains(low, "/appdata/local/temp/") || strings.Contains(low, "/temp/") {
		return "temp"
	}
	for _, s := range []string{"/.claude/", "/.alma/", "/.config/", "/Library/Application Support/"} {
		if strings.Contains(n, s) {
			return "global"
		}
	}
	if strings.Contains(low, "/appdata/roaming/") {
		return "global"
	}
	return ""
}

// msgResourceCard is EndResourceCard's FileResourceCard.
func (a *App) msgResourceCard(c *ui.Context, p *theme.Palette, r msgResource) {
	kind := msgFileKind(r.path)
	title := r.title
	if title == "" {
		title = msgBasename(r.path)
	}
	sub := r.desc
	ext := strings.ToUpper(msgExt(r.path))
	if sub == "" && ext != "" {
		switch kind {
		case "artifactDocument", "document", "pdf":
			sub = i18n.T("chat.endResource.documentFileType", "Document · {{extension}}", "extension", ext)
		case "spreadsheet":
			sub = i18n.T("chat.endResource.spreadsheetFileType", "Spreadsheet · {{extension}}", "extension", ext)
		case "presentation":
			sub = i18n.T("chat.endResource.presentationFileType", "Slides · {{extension}}", "extension", ext)
		case "image":
			sub = i18n.T("chat.endResource.imageFileType", "Image · {{extension}}", "extension", ext)
		case "folder":
			sub = i18n.T("chat.endResource.archiveFileType", "Archive · {{extension}}", "extension", ext)
		}
	}
	if sub == "" {
		if i := strings.LastIndexAny(r.path, "/\\"); i > 0 {
			sub = r.path[:i]
		}
	}
	open := func() {
		if webFileUI {
			a.webDownloadPath(a.rcSide(), r.path)
			return
		}
		if mygo.App.IsReady() {
			_ = a.rcOpenPath(r.path) // rc_files.go
		}
	}
	b := ui.ButtonBase(c).Padding(6.5, 8.125).Gap(8.125).AlignItems(ui.Center).Radius(8.125).
		Border(1, p.Border).Shadow(0, 1, 2, 0, ui.Hex("#000000").Alpha(.05)).
		Label(i18n.T("chat.endResource.openResource", "Open {{filename}}", "filename", title)).Tooltip(r.path)
	hov := b.Hovered()
	bg := p.Card.Alpha(.5)
	if hov {
		bg = p.Muted.Alpha(.5)
	}
	b.Background(bg).Transition(colorFade(hoverDuration))
	if b.Clicked() {
		open()
	}
	b.ContextMenu(func(mn *ui.Menu) {
		if webFileUI {
			if mn.Item(webDownloadLabel()).Chosen() {
				open()
			}
		} else {
			if mn.Item(i18n.T("chat.endResource.openInApp", "Open in default app")).Chosen() {
				open()
			}
			reveal := i18n.T("chat.endResource.revealInFolder", "Show in Finder")
			if runtime.GOOS != "darwin" {
				reveal = i18n.T("chat.endResource.revealInExplorer", "Show in File Explorer")
			}
			if mn.Item(reveal).Chosen() && mygo.App.IsReady() {
				a.rcReveal(r.path)
			}
		}
		mn.Separator()
		if mn.Item(i18n.T("chat.endResource.copyPath", "Copy path")).Chosen() {
			c.WriteClipboard(r.path)
		}
	})
	b.Children(func() {
		ui.Row(c).Size(26, 26).Shrink(0).Radius(radiusMd).Background(p.Muted).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			ui.Image(c, msgFileIcon(kind)).Size(18, 18)
		})
		ui.Column(c).Grow(1).Shrink(1).Children(func() {
			ui.Row(c).Gap(4.875).AlignItems(ui.Center).Children(func() {
				ui.Text(c, title).FontSize(13).LineHeight(1.25).FontWeight(500).TextColor(p.Foreground).MaxLines(1).Ellipsis("…").Shrink(1)
				if loc := msgLocation(r.path); loc != "" {
					a.msgLocationBadge(c, p, loc)
				}
			})
			if sub != "" {
				ui.Text(c, sub).FontSize(11).LineHeight(1.25).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…").Margin(1.625, 0, 0, 0)
			}
		})
		fg := p.MutedForeground.Alpha(.4)
		if hov {
			fg = p.MutedForeground
		}
		ui.Icon(c, msgIcArrowUpRight).Size(13, 13).Shrink(0).TextColor(fadeColor(b, "arrow", fg, hoverDuration))
	})
}

func (a *App) msgLocationBadge(c *ui.Context, p *theme.Palette, loc string) {
	dot, key, fb := ui.Hex("#cba887"), "chat.endResource.locationTemp", "Temp"
	switch loc {
	case "project":
		dot, key, fb = ui.Hex("#7089b0"), "chat.endResource.locationProject", "Project"
	case "global":
		dot, key, fb = ui.Hex("#857ba9"), "chat.endResource.locationGlobal", "Global"
	}
	// A quiet tag beside the name: no outline, one size up from a
	// footnote so it reads at a glance, the dot carrying the colour.
	ui.Row(c).Shrink(0).Gap(4.0625).AlignItems(ui.Center).Radius(999).
		Background(p.Foreground.Alpha(.055)).Padding(2.4375, 6.5, 2.4375, 5.6875).Children(func() {
		ui.Column(c).Size(5.6875, 5.6875).Shrink(0).Radius(999).Background(dot)
		ui.Text(c, i18n.T(key, fb)).FontSize(10).LineHeight(1.2).FontWeight(500).TextColor(p.MutedForeground)
	})
}
