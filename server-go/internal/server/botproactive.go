package server

import (
	"context"

	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// onBotEdited runs after a person changed a bot's settings.
func (s *Server) onBotEdited(ctx context.Context, before, after *bots.BotProfile) {
	s.botModelToChat(ctx, before, after)
	s.almaProactiveToPersonal(before, after)
}

// almaProactiveToPersonal: default Alma's check-in routine follows the
// personal agent's own proactive setting, not the bot row (syncBotCheckIns
// skips her), so the switch on her bot page goes there too (#635).
func (s *Server) almaProactiveToPersonal(before, after *bots.BotProfile) {
	if before == nil || after == nil || !after.IsDefault || before.Proactive == after.Proactive {
		return
	}
	a := s.ensurePersonalAgentForBots()
	if a == nil || a.Settings().Proactive == after.Proactive {
		return
	}
	patch := jsonx.NewObject()
	patch.Set("proactive", after.Proactive)
	a.UpdateSettings(patch)
}
