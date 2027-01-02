package app

import "github.com/yetone/alma/desktop-native/internal/api"

// botMoodOf is what a bot is doing, as its live avatar shows it: asleep
// while turned off; thinking while it replies, in its DM or in a room;
// failed while its last DM reply failed unseen; with news while its DM has
// unread replies; else idle.
func (a *App) botMoodOf(bot *api.BotProfile) botMood {
	if bot == nil {
		return botMoodIdle
	}
	if !bot.Enabled {
		return botMoodSleep
	}
	dm := ""
	if bot.DmThreadID != nil {
		dm = *bot.DmThreadID
	}
	if dm != "" && a.generating[dm] {
		return botMoodThinking
	}
	for tid, ba := range a.bots.speaking {
		if ba != nil && ba.BotID == bot.ID && a.generating[tid] {
			return botMoodThinking
		}
	}
	folded := false // its topics' news shows on it while they are folded away
	if topics := a.botTopicIDs(bot); len(topics) > 0 {
		folded = !a.sbBotTopicsOpen(bot.ID)
		for _, id := range topics {
			if a.generating[id] {
				return botMoodThinking
			}
		}
	}
	if folded {
		for _, id := range a.botTopicIDs(bot) {
			if a.current == id {
				continue
			}
			if a.ux26Failed(id) {
				return botMoodError
			}
			if a.threadUnread(id) {
				return botMoodNotify
			}
		}
	}
	if dm != "" && a.current != dm {
		if a.ux26Failed(dm) {
			return botMoodError
		}
		if a.threadUnread(dm) {
			return botMoodNotify
		}
	}
	return botMoodIdle
}

// botMessageMood is a bot's message header's: thinking while the reply
// streams, failed when it is the thread's last and its turn failed.
func (a *App) botMessageMood(m *api.Message, streaming, last bool) botMood {
	switch {
	case streaming:
		return botMoodThinking
	case last && a.w8().failed[m.ThreadID]:
		return botMoodError
	}
	return botMoodIdle
}
