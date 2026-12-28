package app

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Reuse the channel rows with stable keys. Array positions change when the
// user removes an account, and must never carry a revealed token to another.
const tgAccountPrefix = "telegram:"

func tgAccounts(s *settingsWindow) []any {
	rows, _ := s.get("telegram.accounts").([]any)
	return rows
}

func tgAccount(s *settingsWindow, id string) map[string]any {
	for _, row := range tgAccounts(s) {
		if m, ok := row.(map[string]any); ok && m["botId"] == id {
			return m
		}
	}
	return nil
}

func chValue(s *settingsWindow, section, key string) any {
	if id, ok := strings.CutPrefix(section, tgAccountPrefix); ok {
		return tgAccount(s, id)[key]
	}
	return s.get(section + "." + key)
}

func chString(s *settingsWindow, section, key string) string {
	v, _ := chValue(s, section, key).(string)
	return v
}

// A nil account removes only its channel. The profile and DM stay intact.
func tgSetAccount(s *settingsWindow, id string, account map[string]any) {
	rows := slices.Clone(tgAccounts(s))
	for i, row := range rows {
		if m, ok := row.(map[string]any); ok && m["botId"] == id {
			if account == nil {
				rows = slices.Delete(rows, i, i+1)
			} else {
				rows[i] = account
			}
			chUpdate(s, "telegram", "accounts", rows)
			return
		}
	}
	if account != nil {
		chUpdate(s, "telegram", "accounts", append(rows, account))
	}
}

func (a *App) chTelegramAccounts(c *ui.Context, p *theme.Palette, st *chState) {
	s, T := &a.sw, i18n.T
	if !a.bots.loaded || a.bots.dirty {
		a.botsRefresh()
	}
	var choices []selOpt
	for _, bot := range a.bots.bots {
		if !bot.IsDefault && bot.Enabled && tgAccount(s, bot.ID) == nil {
			choices = append(choices, selOpt{bot.ID, bot.Name})
		}
	}
	sGroupActs(c, p, T("settings.telegram.accounts", "Bot accounts"), "", func() {
		botsAddMenu(c.Key("add"), p, T("settings.telegram.addAccount", "Add account"), len(choices) == 0, func(m *ui.Menu) {
			for _, opt := range choices {
				if m.Item(opt.label).Chosen() {
					tgSetAccount(s, opt.value, map[string]any{"botId": opt.value, "enabled": false, "botToken": "", "allowedUserIds": []any{}})
				}
			}
		})
	}, func() {
		if len(tgAccounts(s)) == 0 {
			sEmptyRow(c.Key("empty"), p, T("settings.telegram.accountHint", "Continue a bot’s DM in Telegram"),
				T("settings.telegram.accountSetup", "Create a bot in Bots & Rooms, then add its own BotFather token here."))
		}
		for _, row := range tgAccounts(s) {
			m, _ := row.(map[string]any)
			id := chStr(m, "botId")
			if id == "" {
				continue
			}
			section := tgAccountPrefix + id
			ui.Column(c.Key(section)).Children(func() {
				name := id
				desc := T("settings.telegram.accountUnavailable", "Bot disabled or missing")
				if bot := a.botByID(id); bot != nil {
					name = bot.Name
					if bot.Enabled {
						desc = T("settings.telegram.accountHint", "Continue a bot’s DM in Telegram")
					}
				}
				on := truthy(m["enabled"])
				if chBotRow(c, p, chBot{mark: chBrandTelegram, name: name, desc: desc, on: on}) {
					chUpdate(s, section, "enabled", !on)
				}
				spec := sRowSpec{title: T("settings.telegram.botToken", "Bot token"), desc: T("settings.telegram.getTokenFrom", "Get one from"),
					link: "https://t.me/BotFather", linkText: "@BotFather"}
				a.chSecretRow(c, p, st, section, "botToken", "123456:ABC-DEF…", spec, func() {
					if sButton(c.Key("remove"), p, btnDanger, T("common.remove", "Remove"), false).Clicked() {
						a.wsConfirm(T("settings.telegram.removeAccount", "Remove the Telegram account for {{name}}?", "name", name), func() {
							tgSetAccount(s, id, nil)
							delete(st.showToken, section)
							delete(st.idInput, section+".allowedUserIds")
							delete(st.picks, section)
						})
					}
				})
				a.chModelRow(c, p, st, section)
				a.chIDList(c, p, st, section, "allowedUserIds", T("settings.telegram.allowedUserIds", "Allowed users"),
					T("settings.telegram.accountAccess", "Everyone listed shares this bot’s DM and memory. An empty list lets anyone in."),
					T("settings.telegram.userIdPlaceholder", "User ID"), nil)
			})
		}
	})
}
