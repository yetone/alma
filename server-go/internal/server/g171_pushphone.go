package server

// G171: the personal agent's pushPhone (firePhoneReplyNotification) is sent
// by Go's push sender, as herdr's alerts are (G137): the agent is Go's, the
// relay socket is Go's, so its push no longer wakes Node. With no Go sender
// (ALMA_NODE_MOBILE_PUSH=1) or ALMA_NODE_PERSONAL_NOTICES=1, Node sends it.

import (
	"context"
	"log"
	"os"
	"strings"

	"github.com/yetone/alma/server-go/internal/mobilepush"
	"github.com/yetone/alma/server-go/internal/personal"
)

func (s *Server) personalPushPhoneGo(h *personal.NodeHost) {
	if os.Getenv(personalNoticesNodeKey) == "1" {
		return
	}
	h.GoPushPhone = s.pushPhoneGo
}

// pushPhoneGo is firePhoneReplyNotification; false leaves it to Node.
func (s *Server) pushPhoneGo(ctx context.Context, threadID, title, body, messageID string) bool {
	if s.Push == nil {
		return false
	}
	db := s.DB()
	if db == nil {
		return false
	}
	has, err := mobilepush.HasDevices(ctx, db)
	if err != nil {
		return false
	}
	if !has || s.atDesk() {
		return true
	}
	c := mobilepush.Content{ThreadID: threadID, Title: title, Body: body, Kind: "reply"}
	if msgID := strings.TrimSpace(messageID); msgID != "" {
		c.Data = [][2]string{{"messageId", msgID}}
	}
	frame, err := s.Push.Notify(ctx, c)
	if err != nil {
		log.Printf("[ReplyNotification] thread %s: %v", threadID, err)
		return true // sent or not, never twice
	}
	if frame != nil {
		n, _ := frame.Val("notifications").([]any)
		log.Printf("[ReplyNotification] phone push queued { threadId: %s, devices: %d }", threadID, len(n))
	}
	return true
}
