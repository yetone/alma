package app

import (
	"encoding/json"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Plugins can arrange existing rows, never supply their labels, identity or actions.
type pluginBotEntry struct {
	BotID       string   `json:"botId"`
	ParentBotID string   `json:"parentBotId"`
	ThreadIDs   []string `json:"threadIds"`
}

type pluginBotLayout struct {
	entries       []pluginBotEntry
	folded        map[string]bool
	chats         map[string][]int
	version, size int
}

func (a *App) setPluginBots(entries []pluginBotEntry) {
	old := a.bots.layout.folded
	l := pluginBotLayout{}
	if len(entries) > 0 {
		l.entries = entries
		l.folded = map[string]bool{}
		for _, e := range entries {
			for _, id := range []string{e.BotID, e.ParentBotID} {
				if old[id] {
					l.folded[id] = true
				}
			}
		}
	}
	a.bots.layout = l
}

// Only expose explicitly picked, visible chats belonging to this bot. Never
// promote group lanes, unrelated background work or the primary DM.
func pluginBotOwns(b api.BotProfile, t *api.Thread) bool {
	if t.IsIncognito || t.ParentThreadID != nil || hiddenFromThreadList(*t) || b.DmThreadID != nil && *b.DmThreadID == t.ID {
		return false
	}
	m := sbThreadMeta(t)
	if m.GtdStatus == "archived" || m.BotDm != "" && m.BotDm != b.ID {
		return false
	}
	var fields struct {
		BotChat                      *struct{ BotID string }
		PersonalRun                  *struct{ BotID, Kind, RunID, ParentThreadID string }
		Archived, External, Headless bool
	}
	if json.Unmarshal(t.Metadata, &fields) != nil || fields.Archived || fields.External || fields.Headless {
		return false
	}
	if fields.BotChat != nil && fields.BotChat.BotID != b.ID {
		return false
	}
	if m.hasPersonalRun {
		r := fields.PersonalRun
		return r != nil && r.Kind == "dispatch" && r.BotID == b.ID && r.RunID != "" && r.ParentThreadID != "" && !m.personalRunFollowUp
	}
	return m.BotDm == b.ID || fields.BotChat != nil
}

func (a *App) pluginBotChats(bots map[string]api.BotProfile) map[string][]int {
	l := &a.bots.layout
	if l.chats != nil && l.version == a.sb.ver && l.size == len(a.threads) {
		return l.chats
	}
	l.version, l.size = a.sb.ver, len(a.threads)
	l.chats = map[string][]int{}
	indexes := make(map[string]int, len(a.threads))
	for i := range a.threads {
		indexes[a.threads[i].ID] = i
	}
	for _, e := range l.entries {
		b, ok := bots[e.BotID]
		if !ok {
			continue
		}
		for _, tid := range e.ThreadIDs {
			if i, ok := indexes[tid]; ok && pluginBotOwns(b, &a.threads[i]) {
				l.chats[b.ID] = append(l.chats[b.ID], i)
			}
		}
	}
	return l.chats
}

// Keep roster order. A missing or disabled parent leaves the child at the
// top. Ignore the edge that would close a cycle, even across plugins.
func pluginBotParents(entries []pluginBotEntry, bots map[string]api.BotProfile) map[string]string {
	parents := map[string]string{}
next:
	for _, e := range entries {
		if _, ok := bots[e.BotID]; !ok {
			continue
		}
		if _, ok := bots[e.ParentBotID]; !ok {
			continue
		}
		for id := e.ParentBotID; id != ""; id = parents[id] {
			if id == e.BotID {
				continue next
			}
		}
		parents[e.BotID] = e.ParentBotID
	}
	return parents
}

func (a *App) sbPluginBots(c *ui.Context, p *theme.Palette, bots []api.BotProfile, draw func(api.BotProfile)) {
	l := &a.bots.layout
	if len(l.entries) == 0 {
		for _, b := range bots {
			draw(b)
		}
		return
	}
	enabled := map[string]api.BotProfile{}
	for _, b := range bots {
		if !b.IsDefault && b.ID != "" {
			enabled[b.ID] = b
		}
	}
	parents := pluginBotParents(l.entries, enabled)
	kids := map[string][]api.BotProfile{}
	for _, b := range bots {
		parent := parents[b.ID]
		kids[parent] = append(kids[parent], b)
	}
	chats := a.pluginBotChats(enabled)
	var visit func(api.BotProfile, int)
	visit = func(b api.BotProfile, depth int) {
		id := b.ID
		hasKids := len(kids[id])+len(chats[id]) > 0
		if !hasKids && depth == 0 {
			draw(b)
			return
		}
		indent := float32(min(depth, 4) * 16)
		ui.Row(c.Key("bot-tree-" + id)).PaddingStart(indent).AlignItems(ui.Center).Children(func() {
			if hasKids {
				toggle := ui.ButtonBase(c.Key("fold")).Size(18, 26).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).
					Label(i18n.T("bots.sidebar.toggleBranch", "Toggle items under {{name}}", "name", b.Name))
				if toggle.Clicked() {
					l.folded[id] = !l.folded[id]
				}
				toggle.Children(func() {
					icon := ui.Icon(c, sbIChevronRight).Size(11, 11).TextColor(p.MutedForeground)
					if !l.folded[id] {
						icon.Rotate(90)
					}
				})
			}
			ui.Box(c.Key("item")).Grow(1).MinWidth(0).Children(func() { draw(b) })
		})
		if l.folded[id] {
			return
		}
		for _, i := range chats[id] {
			t := &a.threads[i]
			ui.Box(c.Key("bot-thread-" + t.ID)).PaddingStart(indent + 32).Children(func() {
				row := a.sbBotsRow(c, p, "bot-project-"+t.ID, sbTitle(t), a.current == t.ID)
				if row.Clicked() {
					a.navigate(t.ID)
				}
				row.Children(func() {
					ui.Icon(c, luMessageSquare).Size(13, 13).TextColor(p.MutedForeground).Shrink(0)
					sbBotsRowText(c, p, sbTitle(t), a.current == t.ID)
				})
			})
		}
		for _, child := range kids[id] {
			visit(child, depth+1)
		}
	}
	for _, b := range kids[""] {
		visit(b, 0)
	}
}
