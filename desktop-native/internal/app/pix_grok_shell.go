package app

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	pixHiddenBotsUIKey     = "hiddenBots"
	pixBotAccentUIKey      = "botAccentMode"
	pixSpellCheckUIKey     = "spellCheck"
	pixRoutineTZUIKey      = "routineTimezone"
	pixAutoReviewUIKey     = "autoReview"
	pixVoiceDictUIKey      = "voiceDictation"
	pixImportMemoryPrompt  = "请整理你目前记住的关于我的关键偏好、工作背景、常用工具、沟通风格与长期规则，用简洁清晰的中文分条列出，便于我迁移到另一位 AI 助手中。"
)

var (
	pixIMonitor    = lucideStroke(`<rect width="20" height="14" x="2" y="3" rx="2"></rect><line x1="8" x2="16" y1="21" y2="21"></line><line x1="12" x2="12" y1="17" y2="21"></line>`, "1.6")
	pixILock       = lucideStroke(`<rect width="18" height="11" x="3" y="11" rx="2" ry="2"></rect><path d="M7 11V7a5 5 0 0 1 10 0v4"></path>`, "1.6")
	pixICreditCard = lucideStroke(`<rect width="20" height="14" x="2" y="5" rx="2"></rect><line x1="2" x2="22" y1="10" y2="10"></line>`, "1.6")
	pixIRefreshCw  = lucideStroke(`<path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"></path><path d="M21 3v5h-5"></path><path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16"></path><path d="M8 16H3v5"></path>`, "1.6")
	pixIEyeOff     = lucideStroke(`<path d="M10.733 5.076a10.744 10.744 0 0 1 11.205 6.575 1 1 0 0 1 0 .696 10.747 10.747 0 0 1-1.444 2.49"></path><path d="M14.084 14.158a3 3 0 0 1-4.242-4.242"></path><path d="M17.479 17.499a10.75 10.75 0 0 1-15.417-5.151 1 1 0 0 1 0-.696 10.75 10.75 0 0 1 4.446-5.143"></path><path d="m2 2 20 20"></path>`, "1.6")
	pixIEye        = lucideStroke(`<path d="M2.062 12.348a1 1 0 0 1 0-.696 10.75 10.75 0 0 1 19.876 0 1 1 0 0 1 0 .696 10.75 10.75 0 0 1-19.876 0"></path><circle cx="12" cy="12" r="3"></circle>`, "1.6")
	pixIClose      = lucideStroke(`<path d="M18 6 6 18"></path><path d="m6 6 12 12"></path>`, "1.8")
	pixIPlus       = lucideStroke(`<path d="M5 12h14"></path><path d="M12 5v14"></path>`, "1.8")
	pixISparkles   = lucideStroke(`<path d="M9.937 15.5A2 2 0 0 0 8.5 14.063l-6.135-1.582a.5.5 0 0 1 0-.962L8.5 9.936A2 2 0 0 0 9.937 8.5l1.582-6.135a.5.5 0 0 1 .963 0L14.063 8.5A2 2 0 0 0 15.5 9.937l6.135 1.581a.5.5 0 0 1 0 .964L15.5 14.063a2 2 0 0 0-1.437 1.437l-1.582 6.135a.5.5 0 0 1-.963 0z"></path>`, "1.6")
)

type pixAutoReviewRule struct {
	ID     string `json:"id"`
	Text   string `json:"text"`
	Action string `json:"action"` // "ask" | "allow"
}

type pixUIState struct {
	accountMenuOpen bool
	newMenuOpen     bool
	appsOpen        bool
	botDetailsID    string
	botDetailsTab   string // "profile" | "routines" | "memory"
	newBotOpen      bool
	newBotName      string
	newBotAvatar    string
	newBotCat       string
	newBotHarness   string
	newBotModel     string
	newBotSoul      string
	newBotBusy      bool
	newBotErr       string
	hiddenExpanded  bool
	importOpen      bool
	importPaste     string
	importCopied    bool
	autoRevAddOpen  bool
	autoRevDraft    string
	connActionMsg   string
	connActionErr   bool
	vnc             pixVNCState
	devices         pixDevicesState
	auth            pixAuthState
}

func (a *App) pixSaveUIKey(key string, val any) {
	r := a.rcRoot()
	if r == nil {
		return
	}
	if r.settingsTree == nil {
		r.settingsTree = map[string]any{}
	}
	u, _ := r.settingsTree["ui"].(map[string]any)
	if u == nil {
		u = map[string]any{}
	}
	u[key] = val
	r.settingsTree["ui"] = u
	r.sbSaveUI(map[string]any{key: val})
	a.sbTouch()
}

func (a *App) pixUIMap() map[string]any {
	r := a.rcRoot()
	if r == nil || r.settingsTree == nil {
		return nil
	}
	u, _ := r.settingsTree["ui"].(map[string]any)
	return u
}

// ---- Hidden bots ----

func (a *App) pixHiddenBotIDs() []string {
	u := a.pixUIMap()
	if u == nil {
		return nil
	}
	raw, ok := u[pixHiddenBotsUIKey]
	if !ok || raw == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	switch list := raw.(type) {
	case []string:
		for _, id := range list {
			add(id)
		}
	case []any:
		for _, item := range list {
			if id, ok := item.(string); ok {
				add(id)
			}
		}
	}
	return out
}

func (a *App) pixBotHidden(id string) bool {
	if id == "" {
		return false
	}
	if b := a.botByID(id); b != nil && b.IsDefault {
		return false
	}
	return slices.Contains(a.pixHiddenBotIDs(), id)
}

func (a *App) pixSetBotHidden(id string, hidden bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	if hidden {
		if b := a.botByID(id); b != nil && b.IsDefault {
			return
		}
		if a.sbBotPinned(id) {
			a.sbBotSetPinned(id, false)
		}
	}
	cur := a.pixHiddenBotIDs()
	next := make([]string, 0, len(cur)+1)
	for _, existing := range cur {
		if existing == id {
			continue
		}
		next = append(next, existing)
	}
	if hidden {
		next = append(next, id)
	}
	a.pixSaveUIKey(pixHiddenBotsUIKey, next)
}

func (a *App) pixHiddenBotsListed() []api.BotProfile {
	ids := a.pixHiddenBotIDs()
	if len(ids) == 0 {
		return nil
	}
	hiddenSet := make(map[string]bool, len(ids))
	for _, id := range ids {
		hiddenSet[id] = true
	}
	var out []api.BotProfile
	for _, b := range a.sbBotsListed() {
		if !b.IsDefault && hiddenSet[b.ID] {
			out = append(out, b)
		}
	}
	return out
}

// ---- Accent, spellcheck, timezone ----

func (a *App) pixBotAccentMode() string {
	if u := a.pixUIMap(); u != nil {
		if v, ok := u[pixBotAccentUIKey].(string); ok && (v == "black" || v == "bot") {
			return v
		}
	}
	return "bot"
}

func (a *App) pixSetBotAccentMode(mode string) {
	if mode != "black" {
		mode = "bot"
	}
	a.pixSaveUIKey(pixBotAccentUIKey, mode)
}

func (a *App) pixSpellCheckOn() bool {
	if u := a.pixUIMap(); u != nil {
		if v, ok := u[pixSpellCheckUIKey].(bool); ok {
			return v
		}
	}
	return true
}

func (a *App) pixSetSpellCheck(on bool) {
	a.pixSaveUIKey(pixSpellCheckUIKey, on)
}

func (a *App) pixVoiceDictationOn() bool {
	if u := a.pixUIMap(); u != nil {
		if v, ok := u[pixVoiceDictUIKey].(bool); ok {
			return v
		}
	}
	return false
}

func (a *App) pixSetVoiceDictation(on bool) {
	a.pixSaveUIKey(pixVoiceDictUIKey, on)
}

func (a *App) pixRoutineTimezone() string {
	if u := a.pixUIMap(); u != nil {
		if v, ok := u[pixRoutineTZUIKey].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return "Asia/Shanghai"
}

func (a *App) pixSetRoutineTimezone(tz string) {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		tz = "Asia/Shanghai"
	}
	a.pixSaveUIKey(pixRoutineTZUIKey, tz)
}

// ---- Auto-review rules ----

func pixDefaultAutoReviewRules() []pixAutoReviewRule {
	return []pixAutoReviewRule{
		{ID: "ar-ext-msg", Text: "发送外部邮件或 IM 消息", Action: "ask"},
		{ID: "ar-billing", Text: "购物、付款或变更账单信息", Action: "ask"},
		{ID: "ar-delete", Text: "删除文件或对外分享文件", Action: "ask"},
	}
}

func (a *App) pixAutoReview() (bool, []pixAutoReviewRule) {
	u := a.pixUIMap()
	if u == nil {
		return true, pixDefaultAutoReviewRules()
	}
	raw, ok := u[pixAutoReviewUIKey].(map[string]any)
	if !ok || raw == nil {
		return true, pixDefaultAutoReviewRules()
	}
	enabled := true
	if v, ok := raw["enabled"].(bool); ok {
		enabled = v
	}
	rawRules, hasRules := raw["rules"].([]any)
	if !hasRules {
		return enabled, pixDefaultAutoReviewRules()
	}
	rules := make([]pixAutoReviewRule, 0, len(rawRules))
	for _, item := range rawRules {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id, _ := m["id"].(string)
		text, _ := m["text"].(string)
		action, _ := m["action"].(string)
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		if action != "allow" {
			action = "ask"
		}
		if id == "" {
			id = "ar-" + strconv.Itoa(len(rules)+1)
		}
		rules = append(rules, pixAutoReviewRule{ID: id, Text: text, Action: action})
	}
	return enabled, rules
}

func (a *App) pixSaveAutoReview(enabled bool, rules []pixAutoReviewRule) {
	rawRules := make([]any, 0, len(rules))
	for _, r := range rules {
		action := r.Action
		if action != "allow" {
			action = "ask"
		}
		rawRules = append(rawRules, map[string]any{
			"id":     r.ID,
			"text":   strings.TrimSpace(r.Text),
			"action": action,
		})
	}
	a.pixSaveUIKey(pixAutoReviewUIKey, map[string]any{
		"enabled": enabled,
		"rules":   rawRules,
	})
}

func (a *App) pixAddAutoReviewRule(text string) bool {
	clean := strings.TrimSpace(text)
	if clean == "" {
		return false
	}
	enabled, rules := a.pixAutoReview()
	id := fmt.Sprintf("ar-%d", len(rules)+1)
	for i := 0; i < 64; i++ {
		cand := fmt.Sprintf("ar-%d", len(rules)+1+i)
		dup := false
		for _, existing := range rules {
			if existing.ID == cand {
				dup = true
				break
			}
		}
		if !dup {
			id = cand
			break
		}
	}
	rules = append(rules, pixAutoReviewRule{ID: id, Text: clean, Action: "ask"})
	a.pixSaveAutoReview(enabled, rules)
	return true
}

func (a *App) pixToggleAutoReviewRule(id string) {
	enabled, rules := a.pixAutoReview()
	changed := false
	for i := range rules {
		if rules[i].ID == id {
			if rules[i].Action == "allow" {
				rules[i].Action = "ask"
			} else {
				rules[i].Action = "allow"
			}
			changed = true
			break
		}
	}
	if changed {
		a.pixSaveAutoReview(enabled, rules)
	}
}

func (a *App) pixDeleteAutoReviewRule(id string) {
	enabled, rules := a.pixAutoReview()
	next := make([]pixAutoReviewRule, 0, len(rules))
	for _, r := range rules {
		if r.ID != id {
			next = append(next, r)
		}
	}
	a.pixSaveAutoReview(enabled, next)
}

// ---- Connection status helper ----

func (a *App) pixConnStatus(p *theme.Palette) (label string, dot ui.Color, host string) {
	t := a.etCurrentTunnel()
	green := ui.Hex("#16a34a")
	amber := ui.Hex("#d97706")
	red := ui.Hex("#dc2626")
	if p.Dark {
		green = ui.Hex("#4ade80")
		amber = ui.Hex("#fbbf24")
		red = ui.Hex("#f87171")
	}
	if a.etCtrl != nil && a.etCtrl.Config != nil {
		if cfg := a.etCtrl.Config(); cfg != nil {
			host = cfg.Hostname
		}
	}
	switch {
	case a.connected && (t == nil || t.IsRunning()):
		return "已连接", green, host
	case t != nil && t.IsRunning():
		return "连接中", amber, host
	case a.backendErr != "":
		return "异常", red, host
	default:
		return "未连接", red, host
	}
}

// ---- Smart 2-line preview & avatar ----

func (a *App) pixBotPreviewText(bot *api.BotProfile, dmID string) (string, bool) {
	if dmID != "" && a.sbThreadWorking(dmID) {
		return "正在处理中…", true
	}
	if dmID != "" {
		if ts := a.states[dmID]; ts != nil && ts.data != nil {
			for i := len(ts.data.Messages) - 1; i >= 0; i-- {
				txt := strings.TrimSpace(messageText(&ts.data.Messages[i]))
				if txt != "" {
					txt = strings.ReplaceAll(txt, "\n", " ")
					return txt, false
				}
			}
		}
		if a.threadUnread(dmID) && a.current != dmID {
			return "有新消息未读", false
		}
	}
	if bot != nil {
		if d := strings.TrimSpace(bot.Description); d != "" {
			if !(bot.IsDefault && strings.HasPrefix(d, "Your main personal agent")) {
				return strings.ReplaceAll(d, "\n", " "), false
			}
		}
		if bot.IsDefault {
			return "主助手 · 随时待命", false
		}
		if sub := strings.TrimSpace(a.botRosterSubText(bot)); sub != "" {
			return sub, false
		}
	}
	return "点击开始对话", false
}

func (a *App) pixBotCircleAvatar(c *ui.Context, p *theme.Palette, bot *api.BotProfile, size float32, slot string) {
	if bot == nil || bot.IsDefault {
		bm := pixAvatar()
		if bm != nil {
			ui.Box(c).Size(size, size).ForceRadius(size / 2).Clip().Shrink(0).
				Background(mascotDisc(p)).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				ui.Image(c.Key("pix-av"), bm).Size(size, size).Shrink(0)
			})
			return
		}
	}
	hasPic := bot != nil && bot.Avatar != nil && botAvatarPicture(*bot.Avatar) != ""
	if hasPic {
		ui.Box(c).Size(size, size).ForceRadius(size / 2).Clip().Shrink(0).Children(func() {
			botAvatarLive(c.Key("av"), p, bot.Avatar, bot.Color, bot.Slug, size, a.botMoodOf(bot), slot, false)
		})
		return
	}
	var avPtr *string
	seed := "pix"
	colorHex := botAvatarDefaultColor
	if bot != nil {
		avPtr = bot.Avatar
		seed = bot.Slug
		colorHex = bot.Color
	}
	if bm := botPortraitFor(avPtr, seed); bm != nil {
		ui.Box(c).Size(size, size).ForceRadius(size / 2).Clip().Shrink(0).
			Background(mascotDisc(p)).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			ui.Image(c.Key("pt"), bm).Size(size, size).Shrink(0)
		})
		return
	}
	accent := botAccentColor(colorHex, ui.Hex(botAvatarDefaultColor))
	bgAlpha := float32(0.16)
	if p.Dark {
		bgAlpha = 0.24
	}
	ui.Box(c).Size(size, size).ForceRadius(size / 2).Clip().Shrink(0).
		Background(accent.Alpha(bgAlpha)).Border(1, accent.Alpha(0.28)).
		Justify(ui.Center).AlignItems(ui.Center).Children(func() {
		if bot != nil {
			botAvatarLive(c.Key("av"), p, bot.Avatar, bot.Color, bot.Slug, size*0.74, a.botMoodOf(bot), slot, false)
		}
	})
}

func (a *App) pixClosePopovers() {
	a.pixUI.accountMenuOpen = false
	a.pixUI.newMenuOpen = false
}

// ---- Grok-Bot Vertical 2-Line Sidebar Row ----

func (a *App) pixSidebarBotRow(c *ui.Context, p *theme.Palette, bot api.BotProfile, pinned, hiddenRow bool, dragList []api.BotProfile) {
	dmID := ""
	if bot.IsDefault && a.sb.pers.id != "" {
		dmID = a.sb.pers.id
	} else if bot.DmThreadID != nil {
		dmID = *bot.DmThreadID
	}
	active := dmID != "" && a.current == dmID
	working := dmID != "" && a.sbThreadWorking(dmID)
	unread := dmID != "" && a.threadUnread(dmID) && !active
	still := c.Preferences().ReduceMotion
	slot := "pix-sb"
	if pinned {
		slot = "pix-pin"
	}
	key := "sb-bot-" + bot.ID
	if bot.IsDefault {
		key = "sbPersonal"
	}
	row := ui.ButtonBase(c.Key(key)).FillWidth().Height(52).Padding(6, 10).Radius(12).
		AlignItems(ui.Center).Justify(ui.Start).Gap(10).Label(bot.Name)
	if !pinned && !hiddenRow && dragList != nil && !bot.IsDefault {
		a.sbBotRowDrag(c, row, &bot, dragList)
	}
	hov := row.Hovered()
	switch {
	case active:
		row.Background(p.Muted)
	case hov:
		row.Background(sbHoverFill(p))
	}
	row.Transition(colorFade(hoverDuration))
	preview, accentPrev := a.pixBotPreviewText(&bot, dmID)
	row.Children(func() {
		avWrap := ui.Box(c.Key("avw")).Size(36, 36).Shrink(0).Justify(ui.Center).AlignItems(ui.Center).PassThrough()
		if working && !still {
			avWrap.ForceRadius(18).Border(1.5, p.Border)
			arc := p.Primary
			avWrap.DrawOver(func(pt *ui.Painter, r ui.Rect) {
				sbMascotArc(pt, r, arc)
				pt.AnimationFrameRate(mascotFPS)
			})
		}
		avWrap.Children(func() {
			a.pixBotCircleAvatar(c, p, &bot, 32, slot)
		})
		if unread && !working {
			avWrap.Children(func() {
				ui.Box(c).Absolute().Top(0).Right(0).Size(8, 8).Radius(4).
					Border(1.5, p.Card).Background(a.ux26DotColor(p, dmID))
			})
		}
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).PassThrough().Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(4).MinWidth(0).Children(func() {
				weight := 500
				if active || unread {
					weight = 600
				}
				ui.Text(c, bot.Name).FontSize(13).LineHeight(1.25).FontWeight(weight).
					TextColor(p.Foreground).MaxLines(1).Ellipsis("…").Shrink(1).MinWidth(0)
				if pinned {
					ui.Icon(c, sbIPinFill).Size(9.5, 9.5).TextColor(p.MutedForeground.Alpha(0.65)).Shrink(0)
				}
			})
			subCol := p.MutedForeground
			if accentPrev {
				subCol = p.Primary
			} else if unread {
				subCol = p.Foreground.Alpha(0.78)
			}
			ui.Text(c, preview).FontSize(11.5).LineHeight(1.25).
				TextColor(subCol).MaxLines(1).Ellipsis("…").MinWidth(0)
		})
	})
	if row.Clicked() {
		a.pixClosePopovers()
		if bot.IsDefault {
			if dmID != "" {
				a.ux21OpenRow(dmID)
			} else {
				a.persNewMain(false)
			}
		} else {
			a.openBotDM(bot.ID)
		}
	}
	row.ContextMenu(func(m *ui.Menu) {
		if hiddenRow {
			if m.Item("打开对话").Chosen() {
				a.openBotDM(bot.ID)
			}
			if m.Item("恢复显示到侧边栏").Chosen() {
				a.pixSetBotHidden(bot.ID, false)
			}
			if m.Item("查看详情与配置…").Chosen() {
				a.pixOpenBotDetails(bot.ID)
			}
			m.Separator()
			if m.Item("删除机器人…").Chosen() {
				a.bots.del.ask(bot)
			}
			return
		}
		if bot.IsDefault {
			if m.Item("查看详情与配置…").Chosen() {
				a.pixOpenBotDetails(bot.ID)
			}
			if m.Item("新对话").Chosen() {
				a.persNewMain(false)
			}
			return
		}
		if pinned {
			if m.Item("取消置顶").Chosen() {
				a.sbBotSetPinned(bot.ID, false)
			}
		} else {
			if m.Item("置顶到顶部").Chosen() {
				a.sbBotSetPinned(bot.ID, true)
			}
		}
		m.Separator()
		if m.Item("打开对话").Chosen() {
			a.openBotDM(bot.ID)
		}
		a.botChatsMenu(m, &bot)
		if m.Item("拉进群聊（新建群聊）…").Chosen() {
			a.botsNewRoomOpen("rooms", bot.ID)
		}
		if m.Item("查看详情与配置…").Chosen() {
			a.pixOpenBotDetails(bot.ID)
		}
		m.Separator()
		curCat := botCleanCategory(bot.Category)
		for _, cat := range a.botAllCategories() {
			label := "移至分类：" + cat
			if curCat == cat {
				label = "✓ 分类：" + cat
			}
			if m.Item(label).Chosen() && curCat != cat {
				a.botSetCategory(bot.ID, cat)
			}
		}
		editLabel := "设置分类…"
		if curCat != "" {
			editLabel = "编辑分类…"
		}
		if m.Item(editLabel).Chosen() {
			a.botsOpenCatAssign(bot)
		}
		if curCat != "" {
			if m.Item("移出分类（未分类）").Chosen() {
				a.botSetCategory(bot.ID, "")
			}
		}
		m.Separator()
		if m.Item("从侧边栏隐藏").Chosen() {
			a.pixSetBotHidden(bot.ID, true)
		}
		if m.Item("删除机器人…").Chosen() {
			a.bots.del.ask(bot)
		}
	})
}

// ---- Grok-Bot Sidebar Footer ----

func (a *App) pixSidebarFooter(c *ui.Context, p *theme.Palette) {
	_, dotCol, _ := a.pixConnStatus(p)
	ui.Column(c.Key("pix-sb-footer")).Shrink(0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.55)).Padding(8, 10).Gap(6).Children(func() {
		if aboutUpd.status == "available" || aboutUpd.status == "downloaded" || aboutUpd.status == "downloading" {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				a.cvUpdateBadgeButton(c, p)
			})
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			avBtn := ui.ButtonBase(c.Key("pix-acct-btn")).Size(34, 34).ForceRadius(17).
				Border(1, p.Border).Background(mascotDisc(p)).Justify(ui.Center).AlignItems(ui.Center).
				Label("菜单").Tooltip("设置与账号菜单")
			if avBtn.Hovered() || a.pixUI.accountMenuOpen {
				avBtn.Border(1, p.Foreground.Alpha(0.45))
			}
			avBtn.Children(func() {
				if bm := pixAvatar(); bm != nil {
					ui.Image(c.Key("pix-ft-av"), bm).Size(32, 32).ForceRadius(16).Shrink(0)
				}
				ui.Box(c).Absolute().Bottom(-1).Right(-1).Size(10, 10).ForceRadius(5).
					Border(2, p.Card).Background(dotCol)
			})
			if avBtn.Clicked() {
				a.pixUI.newMenuOpen = false
				a.pixUI.accountMenuOpen = !a.pixUI.accountMenuOpen
			}

			appsBtn := ui.ButtonBase(c.Key("pix-connect-apps")).Grow(1).MinWidth(0).Height(34).Padding(0, 10).
				Radius(10).Background(p.Background).Border(1, p.Border).
				AlignItems(ui.Center).Justify(ui.Center).Gap(6).Label("连接应用").Tooltip("连接应用与插件（⌘⇧M）")
			fg := p.Foreground.Alpha(0.88)
			if appsBtn.Hovered() || a.pixUI.appsOpen {
				appsBtn.Background(p.Muted.Alpha(0.7))
				fg = p.Foreground
			}
			appsBtn.Transition(colorFade(hoverDuration))
			appsBtn.Children(func() {
				ui.Icon(c, siProvPlug).Size(14, 14).TextColor(fg)
				ui.Text(c, "连接应用").FontSize(12.5).FontWeight(500).TextColor(fg).MaxLines(1).NoWrap()
				a.sbmoPluginBadge(c, p)
			})
			if appsBtn.Clicked() {
				a.pixOpenApps()
			}
		})
	})
}

// ---- Upward Popovers ----

func (a *App) pixAccountPopover(c *ui.Context, p *theme.Palette) {
	if !a.pixUI.accountMenuOpen {
		return
	}
	backdrop := ui.ButtonBase(c.Key("pix-acct-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Label("关闭菜单")
	if backdrop.Clicked() {
		a.pixUI.accountMenuOpen = false
		return
	}
	statusLabel, dotCol, host := a.pixConnStatus(p)
	sub := "EasyTier " + statusLabel
	if host != "" {
		sub += " · " + host
	}
	pop := ui.Column(c.Key("pix-acct-pop")).Absolute().
		Left(sidebarMargin + 10).Bottom(sidebarMargin + 56).Width(226).
		Radius(12).Background(p.Card).Border(1, p.Border).Padding(6).Gap(2).
		Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.14))
	pop.Children(func() {
		ui.Column(c).Padding(6, 10, 8, 10).Gap(2).Children(func() {
				acctTitle := a.persDisplayName() + " · 远程"
				if a.pixUI.auth.account != nil {
					acctTitle = a.pixUI.auth.account.Email
				}
				ui.Text(c, acctTitle).FontSize(12.5).FontWeight(600).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
			ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
				ui.Box(c).Size(6, 6).ForceRadius(3).Background(dotCol)
				ui.Text(c, sub).FontSize(11).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
			})
		})
		ui.Box(c).FillWidth().Height(1).Background(p.Border.Alpha(0.6)).Margin(0, 0, 2, 0)
		item := func(key, label, kbd string, icon *ui.SVG, danger bool, fn func()) {
			b := ui.ButtonBase(c.Key(key)).FillWidth().Height(32).Padding(0, 10).Radius(8).
				AlignItems(ui.Center).Gap(8).Label(label)
			fg := p.Foreground
			if danger {
				fg = p.Destructive
			}
			if b.Hovered() {
				b.Background(p.Muted.Alpha(0.8))
			}
			b.Children(func() {
				ui.Icon(c, icon).Size(14, 14).TextColor(fg.Alpha(0.82))
				ui.Text(c, label).FontSize(12.5).FontWeight(500).TextColor(fg).Grow(1).MaxLines(1)
				if kbd != "" {
					ui.Box(c).Padding(1, 5).Radius(5).Border(1, p.Border).Background(p.Background).Children(func() {
						ui.Text(c, kbd).FontSize(10.5).TextColor(p.MutedForeground)
					})
				}
			})
			if b.Clicked() {
				a.pixUI.accountMenuOpen = false
				fn()
			}
		}
		item("pa-settings", "设置", "⌘,", snCog, false, func() { a.showSettings("general", "") })
			if len(a.pixUI.auth.saved) > 1 {
				swBtn := ui.ButtonBase(c.Key("pa-switch-tog")).FillWidth().Height(32).Padding(0, 10).Radius(8).
					AlignItems(ui.Center).Gap(8).Label("切换账号")
				if swBtn.Hovered() {
					swBtn.Background(p.Muted.Alpha(0.8))
				}
				swBtn.Children(func() {
					ui.Icon(c, pixIRefreshCw).Size(14, 14).TextColor(p.Foreground.Alpha(0.82))
					ui.Text(c, "切换账号").FontSize(12.5).FontWeight(500).TextColor(p.Foreground).Grow(1).MaxLines(1)
					ui.Text(c, "›").FontSize(13).TextColor(p.MutedForeground)
				})
				if swBtn.Clicked() {
					a.pixUI.auth.switchMenuOpen = !a.pixUI.auth.switchMenuOpen
				}
				if a.pixUI.auth.switchMenuOpen {
					for _, s := range a.pixUI.auth.saved {
						if a.pixUI.auth.account != nil && strings.EqualFold(s.Email, a.pixUI.auth.account.Email) {
							continue
						}
						em := s.Email
						sb := ui.ButtonBase(c.Key("pa-sw-"+em)).FillWidth().Height(28).Padding(0, 12, 0, 28).Radius(6).AlignItems(ui.Center)
						if sb.Hovered() {
							sb.Background(p.Muted.Alpha(0.75))
						}
						sb.Children(func() {
							ui.Text(c, em).FontSize(11.5).TextColor(p.Foreground.Alpha(0.88)).MaxLines(1).Ellipsis("…")
						})
						if sb.Clicked() {
							a.pixUI.accountMenuOpen = false
							a.pixAuthSwitchAccount(em)
						}
					}
				}
			}
		item("pa-computer", "电脑", "", pixIMonitor, false, func() { a.showSettings("computer", "") })
		item("pa-secrets", "密码箱", "", pixILock, false, func() { a.showSettings("secrets", "") })
		item("pa-usage", "用量统计", "", pixICreditCard, false, func() { a.showSettings("usage", "") })
		item("pa-about", "更新 · v"+aboutVersion(), "", pixIRefreshCw, false, func() { a.showSettings("about", "") })
		ui.Box(c).FillWidth().Height(1).Background(p.Border.Alpha(0.6)).Margin(2, 0)
			if a.pixUI.auth.account != nil {
				item("pa-logout", "退出登录", "", pixIClose, true, func() { a.pixAuthLogout() })
			} else {
				item("pa-login", "邮箱验证码登录", "", pixILock, false, func() { a.pixAuthOpenAddAccount() })
			}
		item("pa-reconnect", "重新连接服务端", "", siProvRefreshCw, false, func() { a.pixTriggerReconnect() })
	})
}

func (a *App) pixNewPopover(c *ui.Context, p *theme.Palette) {
	if !a.pixUI.newMenuOpen {
		return
	}
	backdrop := ui.ButtonBase(c.Key("pix-new-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Label("关闭菜单")
	if backdrop.Clicked() {
		a.pixUI.newMenuOpen = false
		return
	}
	left := max(a.sb.width-168, 16)
	pop := ui.Column(c.Key("pix-new-pop")).Absolute().Left(left).Top(44).Width(182).
		Radius(12).Background(p.Card).Border(1, p.Border).Padding(6).Gap(2).
		Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.14))
	pop.Children(func() {
		item := func(key, label, kbd string, icon *ui.SVG, fn func()) {
			b := ui.ButtonBase(c.Key(key)).FillWidth().Height(32).Padding(0, 10).Radius(8).
				AlignItems(ui.Center).Gap(8).Label(label)
			if b.Hovered() {
				b.Background(p.Muted.Alpha(0.8))
			}
			b.Children(func() {
				ui.Icon(c, icon).Size(14, 14).TextColor(p.Foreground.Alpha(0.8))
				ui.Text(c, label).FontSize(12.5).FontWeight(500).TextColor(p.Foreground).Grow(1).MaxLines(1)
				if kbd != "" {
					ui.Text(c, kbd).FontSize(10.5).TextColor(p.MutedForeground)
				}
			})
			if b.Clicked() {
				a.pixUI.newMenuOpen = false
				fn()
			}
		}
		item("pn-bot", "新建机器人", "⌘N", pixIPlus, func() { a.pixOpenNewBot() })
		item("pn-room", "新建群聊", "⌘⇧N", luHash, func() { a.botsNewRoomOpen("rooms", "") })
		ui.Box(c).FillWidth().Height(1).Background(p.Border.Alpha(0.6)).Margin(2, 0)
		item("pn-cats", "管理分类与群聊…", "", luFolder, func() { a.pixOpenManageOrg() })
	})
}

func (a *App) pixTriggerReconnect() {
	if a.etCtrl == nil || a.etCtrl.Reconnect == nil {
		a.showSettings("computer", "")
		return
	}
	if a.etCtrl.Config == nil {
		return
	}
	cur := a.etCtrl.Config()
	if cur == nil {
		a.showSettings("computer", "")
		return
	}
	a.pixUI.connActionMsg = "正在重连服务端…"
	a.pixUI.connActionErr = false
	go func() {
		err := a.etCtrl.Reconnect(cur)
		a.update(func() {
			if err != nil {
				a.pixUI.connActionMsg = "重连失败：" + err.Error()
				a.pixUI.connActionErr = true
				a.showError(a.pixUI.connActionMsg)
			} else {
				a.pixUI.connActionMsg = "已重新连接服务端"
				a.pixUI.connActionErr = false
			}
		})
	}()
}

// ---- Centered Header Pill ----

func (a *App) pixHeaderPill(c *ui.Context, p *theme.Palette) {
	var bot *api.BotProfile
	var room *api.BotRoom
	switch {
	case a.current != "":
		if r := a.botRoomFor(a.current); r != nil {
			room = r
		} else if b := a.botTitled(a.current); b != nil {
			bot = b
		} else if a.persThread(a.current) {
			bot = a.botDefault()
		}
	default:
		bot = a.botDefault()
	}
	if bot == nil && room == nil {
		bot = &api.BotProfile{ID: "alma", Slug: "alma", Name: a.persDisplayName(), IsDefault: true}
	}
	ui.Row(c.Key("pix-hdr-center")).Grow(1).MinWidth(0).Height(iconBtn).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		ui.Box(c).Grow(1).MinWidth(0)
		label := ""
		if room != nil {
			label = room.Title
		} else if bot != nil {
			label = bot.Name
		}
		pill := ui.ButtonBase(c.Key("pix-header-pill")).Height(30).Padding(0, 12, 0, 6).Radius(15).
			Background(p.Card.Alpha(0.95)).Border(1, p.Border.Alpha(0.8)).
			AlignItems(ui.Center).Gap(7).Label(label).Tooltip("查看详情与配置（⌘⇧I）")
		if pill.Hovered() {
			pill.Background(p.Muted.Alpha(0.85))
		}
		pill.Transition(colorFade(hoverDuration))
		pill.Children(func() {
			if room != nil {
				ui.Box(c).Size(20, 20).ForceRadius(10).Background(p.Muted).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, luHash).Size(12, 12).TextColor(p.Foreground.Alpha(0.8))
				})
				ui.Text(c, room.Title).FontSize(13).FontWeight(600).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
				if len(room.Members) > 0 {
					ui.Text(c, strconv.Itoa(len(room.Members))).FontSize(11).TextColor(p.MutedForeground)
				}
			} else {
				a.pixBotCircleAvatar(c, p, bot, 20, "pix-hdr")
				ui.Text(c, bot.Name).FontSize(13).FontWeight(600).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
			}
		})
		if pill.Clicked() {
			if room != nil {
				a.pixOpenManageOrg()
			} else if bot != nil && bot.ID != "" {
				a.pixOpenBotDetails(bot.ID)
			}
		}
		ui.Box(c).Grow(1).MinWidth(0)
		vbtn := ui.ButtonBase(c.Key("pix-hdr-browser")).Height(28).Padding(0, 10).Radius(14).
			Background(p.Card.Alpha(0.95)).Border(1, p.Border.Alpha(0.8)).
			AlignItems(ui.Center).Gap(5).Shrink(0).Label("浏览器").Tooltip("打开云端实时浏览器（⌘⇧B）")
		if vbtn.Hovered() || a.pixUI.vnc.open {
			vbtn.Background(p.Muted.Alpha(0.85))
		}
		vbtn.Children(func() {
			if a.pixUI.vnc.status != nil && a.pixUI.vnc.status.Running {
				dot := ui.Hex("#16a34a")
				if a.pixUI.vnc.status.Takeover {
					dot = ui.Hex("#d97706")
				}
				ui.Box(c).Size(6, 6).ForceRadius(3).Background(dot)
			}
			ui.Icon(c, pixIMonitor).Size(13, 13).TextColor(p.Foreground.Alpha(0.82))
			ui.Text(c, "浏览器").FontSize(12).FontWeight(500).TextColor(p.Foreground.Alpha(0.88)).NoWrap()
		})
		if vbtn.Clicked() {
			a.pixToggleVNCPanel()
		}
	})
}

// ---- Overlay Hub ----

func (a *App) pixGrokOverlays(c *ui.Context, p *theme.Palette) {
	if !a.easytierMode {
		return
	}
	a.pixAccountPopover(c, p)
	a.pixNewPopover(c, p)
	a.pixAppsModal(c, p)
	a.pixBotDetailsModal(c, p)
	a.pixNewBotModal(c, p)
	a.pixSettingsModal(c, p)
	a.pixImportMemoryDialog(c, p)
	a.pixVNCModal(c, p)
	a.pixManageOrgModal(c, p)
	a.pixDeviceApprovalOverlay(c, p)
	a.pixAuthOverlay(c, p)
}

func (a *App) pixHandleEscape() bool {
	if !a.easytierMode {
		return false
	}
	switch {
	case a.pixUI.auth.addAccountOpen && !a.pixUI.auth.loginRequired:
		a.pixUI.auth.addAccountOpen = false
		return true
	case a.pixUI.vnc.open:
		a.pixCloseVNC()
		return true
	case a.pixUI.devices.orgModalOpen:
		a.pixUI.devices.orgModalOpen = false
		return true
	case a.pixUI.importOpen:
		a.pixUI.importOpen = false
		return true
	case a.pixUI.newBotOpen:
		a.pixUI.newBotOpen = false
		return true
	case a.pixUI.botDetailsID != "":
		a.pixUI.botDetailsID = ""
		return true
	case a.pixUI.appsOpen:
		a.pixUI.appsOpen = false
		return true
	case a.settingsOpen && a.sw.win == nil:
		a.closeSettings()
		return true
	case a.pixUI.accountMenuOpen:
		a.pixUI.accountMenuOpen = false
		return true
	case a.pixUI.newMenuOpen:
		a.pixUI.newMenuOpen = false
		return true
	}
	return false
}

func (a *App) pixModalArea(c *ui.Context) (left, availW, availH float32) {
	ww, wh := c.Size()
	if ww <= 0 {
		ww = 1280
	}
	if wh <= 0 {
		wh = 820
	}
	if a.sidebarShown && ww >= 980 {
		left = a.sb.width + sidebarMargin
	}
	return left, max(ww-left, 480), max(wh, 420)
}

func (a *App) pixModalCardBounds(c *ui.Context, prefW, prefH float32) (w, h float32) {
	_, availW, availH := a.pixModalArea(c)
	w = min(prefW, max(availW-48, 460))
	h = min(prefH, max(availH-48, 420))
	return w, h
}

func (a *App) pixCloseCircleBtn(c *ui.Context, p *theme.Palette, key string, onClose func()) {
	b := ui.ButtonBase(c.Key(key)).Size(28, 28).ForceRadius(14).
		Background(p.Background).Border(1, p.Border).Justify(ui.Center).AlignItems(ui.Center).
		Label("关闭").Tooltip("关闭 (Esc)")
	if b.Hovered() {
		b.Background(p.Muted)
	}
	b.Children(func() {
		ui.Icon(c, pixIClose).Size(14, 14).TextColor(p.MutedForeground)
	})
	if b.Clicked() {
		onClose()
	}
}
