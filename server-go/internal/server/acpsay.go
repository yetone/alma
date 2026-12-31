package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/threadshttp"
)

// acpSay adds what an ACP agent said between two turns to its chat (acphost
// Deps.Say); false when the chat can't take it now.
func (s *Server) acpSay(threadID, text string) bool {
	if s.trash == nil || s.Threads == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	id, err := s.trash.AgentPost(ctx, threadID, text, func(ctx context.Context, typ string, data any) error {
		return s.Threads.Broadcast(ctx, typ, json.RawMessage(jsonx.Marshal(data)), nil)
	})
	if err != nil && !errors.Is(err, threadshttp.ErrCronPostDefer) {
		log.Printf("[ACP] thread %s: what the agent said was not saved: %v", threadID, err)
	}
	return err == nil && id != ""
}
