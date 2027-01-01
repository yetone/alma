package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"

	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/threadshttp"
)

// maxPastBotChats is how many of a bot's earlier chats are listed.
const maxPastBotChats = 50

// newBotChat gives the bot a fresh chat in place of its current one, which
// goes to Archived and stays listed under the bot (Discord: stir98). Who
// the bot is, its model, workspace and memory carry over; what was said
// does not, so the next message starts from an empty context (and, for an
// agent run by its own CLI, a session of its own). The bot's channels
// follow by themselves: they ask for its chat on each message. created is
// false when the current chat has nothing in it yet: it is the new one.
func (s *Server) newBotChat(ctx context.Context, bot *bots.BotProfile) (tid, prev string, created bool, err error) {
	return s.newBotChatFrom(ctx, bot, "", "")
}

// newTopicChat is personal.NodeHost's NewTopicChat: Alma's own conversation
// starts over, with what was said from the message from on.
func (s *Server) newTopicChat(ctx context.Context, threadID, from string) (string, error) {
	s.openDB()
	if s.Bots == nil || s.Bots.Registry == nil || s.botThreads == nil || s.DB() == nil {
		return "", errors.New("bots are not running")
	}
	bot, err := s.Bots.Registry.EnsureDefaultBot(ctx, threadID)
	if err != nil {
		return "", err
	}
	tid, _, created, err := s.newBotChatFrom(ctx, bot, threadID, from)
	if err != nil || !created {
		return "", err
	}
	return tid, nil
}

// lastSaid is personal.NodeHost's LastSaid.
func (s *Server) lastSaid(ctx context.Context, threadID string) string {
	if s.botThreads == nil {
		return ""
	}
	id, err := s.botThreads.LastUserMessage(ctx, threadID)
	if err != nil {
		log.Printf("[Bots] last message of %s: %v", threadID, err)
	}
	return id
}

// newBotChatFrom is newBotChat for the chat only, when it is given, and with
// its messages from fromMsg on taken along. created is false when that chat
// is no longer the bot's, or is in use again: nothing has changed.
func (s *Server) newBotChatFrom(ctx context.Context, bot *bots.BotProfile, only, fromMsg string) (tid, prev string, created bool, err error) {
	if bot == nil {
		return "", "", false, errors.New("bot is nil")
	}
	s.botNewChatMu.Lock()
	defer s.botNewChatMu.Unlock()
	if b, _ := s.Bots.Registry.GetBot(ctx, bot.ID); b != nil {
		bot = b // a second press waited for the first
	}
	before := ""
	if bot.DmThreadID != nil {
		before = *bot.DmThreadID
	}
	cur, err := s.ensureBotDMThread(ctx, bot)
	if err != nil {
		return "", "", false, err
	}
	db := s.DB()
	if db == nil {
		return "", "", false, fmt.Errorf("database unavailable")
	}
	if only != "" && cur != only {
		return cur, "", false, nil
	}
	if cur != before && !bot.IsDefault {
		return cur, "", true, nil // it had none until now
	}
	unused, err := threadshttp.ThreadUnused(ctx, db, cur)
	if err != nil {
		return "", "", false, err
	}
	if unused {
		return cur, "", false, nil
	}

	var model, ws sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT "model", "workspace_id" FROM "chat_threads" WHERE "id" = ?`, cur).Scan(&model, &ws); err != nil {
		return "", "", false, err
	}
	if model.String == "" {
		if bot.Model != nil && *bot.Model != "" {
			model.String = *bot.Model
		} else {
			model.String = s.defaultModelForBots(ctx)
		}
	}
	meta := jsonx.NewObject()
	meta.Set("botDm", map[string]any{"botId": bot.ID, "slug": bot.Slug})
	if ws.String != "" {
		meta.Set("projectId", ws.String)
	}
	title, bare := bot.Name, bot.Name
	if bot.IsDefault {
		// Alma's own conversation is named by what is said in it.
		title, bare = "New Chat", ""
	}
	tid, err = s.createThreadForBots(ctx, title, model.String, meta)
	if err != nil {
		return "", "", false, err
	}
	if fromMsg != "" {
		ok, err := s.botThreads.CopyTail(ctx, cur, tid, fromMsg)
		if err != nil || !ok || (s.Threads != nil && s.Threads.Busy(cur)) {
			if derr := (&serverBotHost{s: s}).DeleteThread(ctx, tid); derr != nil {
				log.Printf("[Bots] %s: the chat %s made for a new topic stays: %v", bot.Slug, tid, derr)
			}
			return cur, "", false, err
		}
	}
	if bot.IsDefault {
		if a := s.ensurePersonalAgentForBots(); a != nil {
			if err := a.SetMainThread(ctx, tid); err != nil {
				return "", "", false, err
			}
		}
	}
	if _, err := s.Bots.Registry.UpdateBot(ctx, bot.ID, bots.UpdateBotInput{DmThreadID: &tid}); err != nil {
		return "", "", false, err
	}
	// SetMainThread moves Alma's follows. Other DMs rotate here only.
	if !bot.IsDefault {
		if s.herdrRT != nil {
			s.herdrRT.Watches.Retarget(cur, tid)
		} else if s.Personal != nil && s.Personal.Node != nil {
			s.Personal.Node.RetargetHerdr(ctx, cur, tid)
		}
	}
	if s.botThreads != nil {
		if err := s.botThreads.Succeed(ctx, cur, tid, bare); err != nil {
			// The new chat is in place; the old one only stays in the list.
			log.Printf("[Bots] %s: archiving its chat %s: %v", bot.Slug, cur, err)
		}
	}
	if fromMsg != "" {
		// Named now, not after the next message: it already says something.
		s.botThreads.ScheduleCompletionTitle(ctx, tid)
	}
	return tid, cur, true, nil
}

// pastBotChats is the bot's chats before its current one, newest first.
func (s *Server) pastBotChats(ctx context.Context, bot *bots.BotProfile) ([]any, error) {
	if bot == nil {
		return []any{}, nil
	}
	if bot.IsDefault {
		if a := s.ensurePersonalAgentForBots(); a != nil {
			return a.PastMainThreads(ctx)
		}
	}
	s.openDB()
	db := s.DB()
	if db == nil {
		return nil, fmt.Errorf("database unavailable")
	}
	cur := ""
	if bot.DmThreadID != nil {
		cur = *bot.DmThreadID
	}
	return threadshttp.PastBotChats(ctx, db, bot.ID, cur, maxPastBotChats)
}
