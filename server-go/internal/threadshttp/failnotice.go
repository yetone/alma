package threadshttp

import (
	"context"
	"log"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/msgtree"
)

// FailureNotice is server.ts persistGenerationFailureNoticeForAutomatedTurn's
// addMessage and broadcast for a Node-less turn (G7 (d) step 4 part 2): the
// assistant row `${threadId}--${uiID}` with the one text part, parent the
// activePath's last id and depth its length (read in the transaction),
// appended to the path, metadata {turnEndReason: 'error'}; then
// indexInsertedMessage and message_added (Node's notice-added when Go
// cannot). text is the part's text as jsonx writes it (a string, or a
// jsonx.Raw literal with a lone surrogate). false: nothing was written
// (Node's catch logs it and goes on).
func (s *Service) FailureNotice(ctx context.Context, threadID, uiID string, text any, push func(ctx context.Context, typ string, data any) error) bool {
	db, err := s.db()
	if err != nil {
		log.Printf("[Generation] failed to persist failure notice: %v", err)
		return false
	}
	id := threadID + "--" + uiID
	part := jsonx.NewObject()
	part.Set("type", "text")
	part.Set("text", text)
	msg := jsonx.NewObject()
	msg.Set("id", uiID)
	msg.Set("role", "assistant")
	msg.Set("parts", []any{part})
	meta := jsonx.NewObject()
	meta.Set("turnEndReason", "error")
	if s.ThreadBotAuthor != nil {
		if ba := s.ThreadBotAuthor(ctx, threadID); ba != nil {
			meta.Set("botAuthor", ba)
		}
	}
	if err := msgtree.Insert(ctx, db, msgtree.Request{
		ThreadID: threadID,
		Row: msgtree.Row{
			ID:       id,
			Message:  jsonx.MarshalString(msg),
			Metadata: jsonx.MarshalString(meta),
			SlotID:   id,
		},
		AppendToActivePath: true,
		ParentFromPath:     true,
		Role:               "assistant",
	}); err != nil {
		log.Printf("[Generation] failed to persist failure notice: %v", err)
		return false
	}
	if push == nil || s.Reindex == nil || !s.cronPostIndexed(ctx, db, threadID, id, push) {
		if _, err := s.threadsRT(ctx, "notice-added", "threadId", threadID, "messageId", id); err != nil {
			log.Printf("[local-finish] thread %s: Node's index and broadcast of %s did not answer: %v", threadID, id, err)
		}
	}
	return true
}
