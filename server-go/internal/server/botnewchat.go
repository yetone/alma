package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"

	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lead"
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
	if s.botThreads != nil {
		if err := s.botThreads.Succeed(ctx, cur, tid, bare); err != nil {
			// The new chat is in place; the old one only stays in the list.
			log.Printf("[Bots] %s: archiving its chat %s: %v", bot.Slug, cur, err)
		}
	}
	if s.leads != nil && s.leads.IsLeadThread(cur) {
		b := jsonx.NewObject()
		b.Set("ref", lead.AlmaRef(cur))
		if _, err := s.leads.StopLead(ctx, b); err != nil {
			log.Printf("[Bots] %s: stopping lead on archived chat %s: %v", bot.Slug, cur, err)
		}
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
