package dingtalk

// emotion.go is the robot emoji reactions on the user's message:
// 🤔Thinking when the message comes in, 🥳Done when the turn's answer is
// out — the same UX the Feishu bridge's "Typing" reaction has. Every call
// is fire-and-forget: a reaction that fails is logged, never raised, so it
// can hold no reply back.

import (
	"context"
	"time"
)

const (
	// thinkEmotion goes on the user's message while the turn runs;
	// doneEmotion replaces it when the answer is out.
	thinkEmotion = "🤔Thinking"
	doneEmotion  = "🥳Done"

	// emotionWait is how long one emotion call may take.
	emotionWait = 30 * time.Second
)

// emote is one chat's reaction state: the user's message the reactions go
// on, and whether 🥳Done fired for it (once per message).
type emote struct {
	msgID, conversationID string
	done                  bool
}

// think puts 🤔Thinking on the user's message as its turn starts (the
// chat's previous state, if any, is replaced).
func (b *bridge) think(chatID string, m *Message) {
	if chatID == "" || m.MsgID == "" || m.ConversationID == "" {
		return
	}
	b.mu.Lock()
	b.emotes[chatID] = &emote{msgID: m.MsgID, conversationID: m.ConversationID}
	b.mu.Unlock()
	go b.addEmotion(m.MsgID, m.ConversationID, thinkEmotion)
}

// fireDone swaps 🤔Thinking for 🥳Done on the chat's message once the
// turn's answer is out; once per message.
func (b *bridge) fireDone(chatID string) {
	b.mu.Lock()
	e := b.emotes[chatID]
	if e == nil || e.done || e.msgID == "" {
		b.mu.Unlock()
		return
	}
	e.done = true
	msgID, conversationID := e.msgID, e.conversationID
	b.mu.Unlock()
	go func() {
		b.recallEmotion(msgID, conversationID, thinkEmotion)
		b.addEmotion(msgID, conversationID, doneEmotion)
	}()
}

// clearThinking takes 🤔Thinking back off: the turn ended without an
// answer (stopped, or dropped as stale).
func (b *bridge) clearThinking(chatID string) {
	b.mu.Lock()
	e := b.emotes[chatID]
	delete(b.emotes, chatID)
	b.mu.Unlock()
	if e != nil && !e.done && e.msgID != "" {
		go b.recallEmotion(e.msgID, e.conversationID, thinkEmotion)
	}
}

// addEmotion puts an emoji reaction on a message (errors logged only).
func (b *bridge) addEmotion(msgID, conversationID, name string) {
	ctx, cancel := context.WithTimeout(b.ctx, emotionWait)
	defer cancel()
	if err := b.api.AddEmotion(ctx, msgID, conversationID, name); err != nil {
		b.logf("addEmotion failed: %v", err)
	}
}

// recallEmotion takes an emoji reaction off a message (errors logged
// only).
func (b *bridge) recallEmotion(msgID, conversationID, name string) {
	ctx, cancel := context.WithTimeout(b.ctx, emotionWait)
	defer cancel()
	if err := b.api.RecallEmotion(ctx, msgID, conversationID, name); err != nil {
		b.logf("recallEmotion failed: %v", err)
	}
}
