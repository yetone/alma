package app

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	sbBotCategoriesUIKey = "botCategories"
	botCategoryMaxRunes  = 32
)

type botCatDialog struct {
	mode     string // "" closed, "assign", "rename"
	botID    string
	botName  string
	oldName  string
	text     string
	err      string
	selected bool
	pres     presence
}

type sbBotCatDrag struct{ name string }

type botCatDragState struct {
	dragged    string
	initial    []string
	local      []string
	over       string
	sawOver    bool
	linger     int
	showDrop   bool
	dragBotID  string
	dragBotCat string
	hoverCat   string
	nextHover  string
}

func (a *App) botsCatDragTick(c *ui.Context) {
	st := &a.bots.catDrag
	st.hoverCat = st.nextHover
	st.nextHover = ""

	d, on := ui.DraggedValue[sbBotDrag](c)
	on = on && d.id != ""
	if on {
		st.linger = 2
		st.dragBotID = d.id
		if b := a.botByID(d.id); b != nil {
			st.dragBotCat = botCleanCategory(b.Category)
		}
	} else if st.linger > 0 {
		st.linger--
		on = true
		c.Invalidate()
	} else {
		st.dragBotID = ""
		st.dragBotCat = ""
	}
	if on != st.showDrop {
		st.showDrop = on
		a.sbTouch()
	}

	if st.dragged != "" {
		if _, ok := ui.DraggedValue[sbBotCatDrag](c); !ok {
			a.botsCatOrderEnd()
			return
		}
		if !st.sawOver {
			st.over = ""
		}
		st.sawOver = false
	}
}

func (a *App) botsCatOrderStart(name string) {
	st := &a.bots.catDrag
	if st.dragged != "" || name == "" || name == botUncategorizedLabel {
		return
	}
	base := a.botAllCategories()
	if !slices.Contains(base, name) {
		return
	}
	st.dragged = name
	st.initial = slices.Clone(base)
	st.local = slices.Clone(base)
	st.over = ""
	st.sawOver = false
}

func (a *App) botsCatOrderApplyOver(c *ui.Context, over string) {
	st := &a.bots.catDrag
	if st.dragged == "" || over == "" || over == st.dragged || over == botUncategorizedLabel {
		return
	}
	st.sawOver = true
	if st.over == over {
		return
	}
	st.over = over
	from, to := slices.Index(st.local, st.dragged), slices.Index(st.local, over)
	if from >= 0 && to >= 0 && from != to {
		st.local = slices.Insert(slices.Delete(slices.Clone(st.local), from, from+1), to, st.dragged)
		a.sbTouch()
		c.Invalidate()
	}
}

func (a *App) botsCatOrderEnd() {
	st := &a.bots.catDrag
	if st.dragged == "" {
		return
	}
	was, now := st.initial, st.local
	st.dragged, st.initial, st.local, st.over, st.sawOver = "", nil, nil, "", false
	a.sbTouch()
	if !slices.Equal(was, now) {
		a.botSaveCategories(now)
	}
}

func (a *App) botMoveToCategory(botID, targetCat string) {
	target := botCleanCategory(targetCat)
	a.botsDragCancel()
	a.bots.catDrag.hoverCat = ""
	a.bots.catDrag.nextHover = ""
	b := a.botByID(botID)
	if b == nil || b.IsDefault {
		return
	}
	if botCleanCategory(b.Category) == target {
		return
	}
	label := target
	if label == "" {
		label = botUncategorizedLabel
	}
	if a.bots.catCollapsed != nil && a.bots.catCollapsed[label] {
		a.bots.catCollapsed[label] = false
	}
	a.botSetCategory(botID, target)
}

func botCleanCategory(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || s == botUncategorizedLabel {
		return ""
	}
	r := []rune(s)
	if len(r) > botCategoryMaxRunes {
		s = strings.TrimSpace(string(r[:botCategoryMaxRunes]))
	}
	if s == botUncategorizedLabel {
		return ""
	}
	return s
}

func (a *App) botSavedCategories() []string {
	r := a.rcRoot()
	if r == nil || r.settingsTree == nil {
		return nil
	}
	u, _ := r.settingsTree["ui"].(map[string]any)
	if u == nil {
		return nil
	}
	raw, ok := u[sbBotCategoriesUIKey]
	if !ok || raw == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(v string) {
		clean := botCleanCategory(v)
		if clean != "" && !seen[clean] {
			seen[clean] = true
			out = append(out, clean)
		}
	}
	switch list := raw.(type) {
	case []string:
		for _, item := range list {
			add(item)
		}
	case []any:
		for _, item := range list {
			if s, ok := item.(string); ok {
				add(s)
			}
		}
	}
	return out
}

func (a *App) botSaveCategories(cats []string) {
	next := make([]string, 0, len(cats))
	seen := map[string]bool{}
	for _, raw := range cats {
		clean := botCleanCategory(raw)
		if clean != "" && !seen[clean] {
			seen[clean] = true
			next = append(next, clean)
		}
	}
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
	u[sbBotCategoriesUIKey] = next
	r.settingsTree["ui"] = u
	r.sbSaveUI(map[string]any{sbBotCategoriesUIKey: next})
	a.sbTouch()
}

func (a *App) botAddCategory(name string) bool {
	clean := botCleanCategory(name)
	if clean == "" {
		return false
	}
	cur := a.botSavedCategories()
	if slices.Contains(cur, clean) {
		return false
	}
	next := append(append([]string(nil), cur...), clean)
	a.botSaveCategories(next)
	return true
}

func (a *App) botRenameCategory(oldName, newName string) bool {
	oldClean := botCleanCategory(oldName)
	newClean := botCleanCategory(newName)
	if oldClean == "" || newClean == "" || oldClean == newClean {
		return false
	}
	cur := a.botSavedCategories()
	next := make([]string, 0, len(cur)+1)
	seen := map[string]bool{}
	replaced := false
	for _, item := range cur {
		target := item
		if item == oldClean {
			target = newClean
			replaced = true
		}
		if target != "" && !seen[target] {
			seen[target] = true
			next = append(next, target)
		}
	}
	if !replaced && !seen[newClean] {
		next = append(next, newClean)
	}
	a.botSaveCategories(next)
	if a.bots.catCollapsed != nil {
		if collapsed, ok := a.bots.catCollapsed[oldClean]; ok {
			delete(a.bots.catCollapsed, oldClean)
			a.bots.catCollapsed[newClean] = collapsed
		}
	}
	var toUpdate []string
	for i := range a.bots.bots {
		if !a.bots.bots[i].IsDefault && botCleanCategory(a.bots.bots[i].Category) == oldClean {
			a.bots.bots[i].Category = newClean
			toUpdate = append(toUpdate, a.bots.bots[i].ID)
		}
	}
	a.botBatchSetCategory(toUpdate, newClean, "重命名分类失败：")
	return true
}

func (a *App) botDeleteCategory(name string) bool {
	clean := botCleanCategory(name)
	if clean == "" {
		return false
	}
	cur := a.botSavedCategories()
	next := make([]string, 0, len(cur))
	for _, item := range cur {
		if item != clean {
			next = append(next, item)
		}
	}
	a.botSaveCategories(next)
	if a.bots.catCollapsed != nil {
		delete(a.bots.catCollapsed, clean)
	}
	var toUpdate []string
	for i := range a.bots.bots {
		if !a.bots.bots[i].IsDefault && botCleanCategory(a.bots.bots[i].Category) == clean {
			a.bots.bots[i].Category = ""
			toUpdate = append(toUpdate, a.bots.bots[i].ID)
		}
	}
	a.botBatchSetCategory(toUpdate, "", "删除分类失败：")
	return true
}

func (a *App) botBatchSetCategory(botIDs []string, category, errPrefix string) {
	if len(botIDs) == 0 {
		a.botsChanged()
		return
	}
	client := a.client
	if client == nil {
		a.botsChanged()
		return
	}
	a.botsChanged()
	go func() {
		var lastErr error
		var updated []*api.BotProfile
		for _, id := range botIDs {
			b, err := client.UpdateBot(a.ctx, id, map[string]any{"category": category})
			if err != nil {
				lastErr = err
				continue
			}
			if b != nil {
				updated = append(updated, b)
			}
		}
		a.update(func() {
			for _, b := range updated {
				a.botPut(b)
			}
			if lastErr != nil {
				a.showError(errPrefix + d6ErrText(lastErr))
			}
			a.botsChanged()
		})
	}()
}

func (a *App) botsOpenCatAssign(bot api.BotProfile) {
	if bot.ID == "" || bot.IsDefault {
		return
	}
	a.bots.catDlg = botCatDialog{
		mode:    "assign",
		botID:   bot.ID,
		botName: bot.Name,
		text:    botCleanCategory(bot.Category),
		pres:    a.bots.catDlg.pres,
	}
}

func (a *App) botsOpenCatRename(oldName string) {
	clean := botCleanCategory(oldName)
	if clean == "" {
		return
	}
	a.bots.catDlg = botCatDialog{
		mode:    "rename",
		oldName: clean,
		text:    clean,
		pres:    a.bots.catDlg.pres,
	}
}

func (a *App) botsCatDialogView(c *ui.Context, p *theme.Palette) {
	d := &a.bots.catDlg
	open := d.mode != ""
	title := "重命名分类"
	placeholder := "输入新的分类名称"
	if d.mode == "assign" {
		title = "设置分类 · " + d.botName
		placeholder = "输入自定义分类名（留空为未分类）"
	}
	cancel := func() {
		d.mode = ""
		d.err = ""
		d.selected = false
	}
	submit := func() {
		clean := botCleanCategory(d.text)
		if d.mode == "rename" {
			if clean == "" {
				d.err = "请输入有效的分类名（不能为“未分类”）"
				return
			}
			a.botRenameCategory(d.oldName, clean)
			cancel()
			return
		}
		if d.mode == "assign" {
			a.botSetCategory(d.botID, clean)
			cancel()
		}
	}
	msgDialog(c, p, "bots-cat-dlg", &d.pres, open, cancel, 380, func() {
		g4DlgHeader(c, p, title, "")
		ui.Column(c).Gap(8).Padding(sgStep6, sgStep16).Children(func() {
			in := g3Input(c.Key("cat-in"), p, &d.text, placeholder)
			if d.pres.entering {
				in.Focus()
				if !d.selected {
					d.selected = true
					in.SetTextSelection(0, len([]rune(d.text)))
				}
			}
			if in.Submitted() {
				submit()
			}
			if d.mode == "assign" {
				cats := a.botAllCategories()
				cur := strings.TrimSpace(d.text)
				if len(cats) > 0 || cur != "" {
					ui.Row(c).Gap(6).Wrap().Children(func() {
						for _, cat := range cats {
							if sCheckChip(c.Key("cat-chip-"+cat), p, cat, cur == cat) {
								d.text = cat
								submit()
							}
						}
						if cur != "" && sCheckChip(c.Key("cat-chip-clear"), p, "清除", false) {
							d.text = ""
						}
					})
				}
			}
			if d.err != "" {
				g4Xs(c, d.err, p.Destructive)
			}
		})
		g4DlgFooter(c, func() {
			if g4Btn(c, p, g4B{v: g4Outline, label: "取消"}).Clicked() {
				cancel()
			}
			if g4Btn(c, p, g4B{v: g4Primary, label: "保存"}).Clicked() {
				submit()
			}
		})
	})
}
