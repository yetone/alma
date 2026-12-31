package bots

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

// TurnTokenIdentity binds a bash tool call's X-Alma-Turn-Token to the exact
// bot and thread executing that turn so bots cannot spoof another bot or
// invoke user-only mutations.
type TurnTokenIdentity struct {
	BotID        string
	ThreadID     string
	RoomThreadID string
	MessageID    string
	AccountID    string
	IssuedAt     time.Time
}

// TurnTokenStore manages ephemeral per-turn authentication tokens.
type TurnTokenStore struct {
	mu     sync.RWMutex
	tokens map[string]TurnTokenIdentity
}

// NewTurnTokenStore creates an empty token store.
func NewTurnTokenStore() *TurnTokenStore {
	return &TurnTokenStore{tokens: make(map[string]TurnTokenIdentity)}
}

// Issue mints a 24-byte random hex token bound to identity.
func (s *TurnTokenStore) Issue(id TurnTokenIdentity) string {
	buf := make([]byte, 24)
	_, _ = rand.Read(buf)
	tok := hex.EncodeToString(buf)
	id.IssuedAt = time.Now()
	s.mu.Lock()
	if len(s.tokens) > 500 {
		cutoff := time.Now().Add(-12 * time.Hour)
		for k, v := range s.tokens {
			if v.IssuedAt.Before(cutoff) {
				delete(s.tokens, k)
			}
		}
	}
	s.tokens[tok] = id
	s.mu.Unlock()
	return tok
}

// Verify looks up token and returns its bound identity.
func (s *TurnTokenStore) Verify(token string) (TurnTokenIdentity, bool) {
	if token == "" {
		return TurnTokenIdentity{}, false
	}
	s.mu.RLock()
	id, ok := s.tokens[token]
	s.mu.RUnlock()
	return id, ok
}

// Revoke removes one token.
func (s *TurnTokenStore) Revoke(token string) {
	if token == "" {
		return
	}
	s.mu.Lock()
	delete(s.tokens, token)
	s.mu.Unlock()
}

// RevokeByThread removes all tokens bound to threadID.
func (s *TurnTokenStore) RevokeByThread(threadID string) {
	if threadID == "" {
		return
	}
	s.mu.Lock()
	for k, v := range s.tokens {
		if v.ThreadID == threadID {
			delete(s.tokens, k)
		}
	}
	s.mu.Unlock()
}

// Clear drops all tokens (tests).
func (s *TurnTokenStore) Clear() {
	s.mu.Lock()
	clear(s.tokens)
	s.mu.Unlock()
}
