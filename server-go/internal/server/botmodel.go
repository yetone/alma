package server

import (
	"context"
	"log"

	"github.com/yetone/alma/server-go/internal/bots"
)

// botModelToChat puts the model and effort a person just chose for a bot on
// the chat they have with it: its chat keeps a model of its own, from the
// day it was made, so the bot went on answering with the one before
// (Discord: aike888). A room asks the bot itself (botTurnModel).
func (s *Server) botModelToChat(ctx context.Context, before, after *bots.BotProfile) {
	s.syncBotNameToThread(ctx, before, after)
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	chat := str(after.DmThreadID)
	if after.IsDefault {
		if a := s.ensurePersonalAgentForBots(); a != nil {
			chat = a.MainThreadID(ctx)
		}
	}
	db := s.DB()
	if s.botThreads == nil || db == nil || chat == "" {
		return
	}
	modelOf := func(b *bots.BotProfile) string {
		if m, _ := s.botEffectiveModelAndEffort(ctx, b); m != "" {
			return qualifyBotModel(ctx, db, m)
		}
		return ""
	}
	model := modelOf(after)
	if model == modelOf(before) {
		model = ""
	}
	_, effort := s.botEffectiveModelAndEffort(ctx, after)
	_, prevEffort := s.botEffectiveModelAndEffort(ctx, before)
	if effort == prevEffort {
		effort = ""
	}
	if err := s.botThreads.SetModel(ctx, chat, model, effort); err != nil {
		log.Printf("[bots] %s: its chat stays on its model: %v", after.Slug, err)
	}
}
