package server

import (
	"encoding/json"
	"strings"
	"sync"

	"github.com/yetone/alma/server-go/internal/pixauth"
	"github.com/yetone/alma/server-go/internal/wshub"
)

type tenantWSCache struct {
	mu      sync.RWMutex
	threads map[string]string
	bots    map[string]string
}

func (c *tenantWSCache) setThread(id, owner string) {
	if id == "" || owner == "" {
		return
	}
	c.mu.Lock()
	if c.threads == nil {
		c.threads = map[string]string{}
	}
	c.threads[id] = owner
	c.mu.Unlock()
}

func (c *tenantWSCache) getThread(id string) string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.threads[id]
}

func (c *tenantWSCache) getBot(id string) string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.bots[id]
}

func (c *tenantWSCache) setBot(id, owner string) {
	if id == "" || owner == "" {
		return
	}
	c.mu.Lock()
	if c.bots == nil {
		c.bots = map[string]string{}
	}
	c.bots[id] = owner
	c.mu.Unlock()
}

var threadWSRefreshOnlyEvents = map[string]bool{
	"bots_changed":       true,
	"rooms_changed":      true,
	"cron_state_changed": true,
}

func (s *Server) threadOwnerCached(threadID string) string {
	if owner := s.wsOwners.getThread(threadID); owner != "" {
		return owner
	}
	db := s.DB()
	if db == nil {
		return ""
	}
	var owner string
	if err := db.QueryRow(`SELECT COALESCE(account_id, '') FROM chat_threads WHERE id = ?`, threadID).Scan(&owner); err == nil && owner != "" {
		s.wsOwners.setThread(threadID, owner)
		return owner
	}
	if err := db.QueryRow(`SELECT COALESCE(account_id, '') FROM thread_trash WHERE thread_id = ?`, threadID).Scan(&owner); err == nil && owner != "" {
		s.wsOwners.setThread(threadID, owner)
		return owner
	}
	return ""
}

func (s *Server) botOwnerCached(botID string) string {
	if owner := s.wsOwners.getBot(botID); owner != "" {
		return owner
	}
	db := s.DB()
	if db == nil {
		return ""
	}
	var owner string
	if err := db.QueryRow(`SELECT COALESCE(account_id, '') FROM bots WHERE id = ?`, botID).Scan(&owner); err == nil && owner != "" {
		s.wsOwners.setBot(botID, owner)
		return owner
	}
	return ""
}

// canReceiveThreadWS restricts /ws/threads broadcasts to the owning account.
func (s *Server) canReceiveThreadWS(c *wshub.Client, msg []byte) bool {
	if c == nil || c.Request == nil {
		return true
	}
	acc := pixauth.AccountFromContext(c.Request.Context())
	if acc == nil {
		return true
	}
	var env struct {
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(msg, &env); err != nil {
		return false
	}
	if threadWSRefreshOnlyEvents[env.Type] {
		return true
	}
	var data map[string]any
	if len(env.Data) > 0 {
		_ = json.Unmarshal(env.Data, &data)
	}
	if data == nil {
		return false
	}
	if acctID, _ := data["accountId"].(string); acctID != "" {
		return acctID == acc.ID
	}
	str := func(m map[string]any, k string) string {
		if v, ok := m[k].(string); ok {
			return strings.TrimSpace(v)
		}
		return ""
	}
	threadID := str(data, "threadId")
	if threadID == "" {
		threadID = str(data, "roomThreadId")
	}
	if threadID == "" {
		if mObj, ok := data["message"].(map[string]any); ok {
			threadID = str(mObj, "threadId")
		}
	}
	if threadID == "" && strings.HasPrefix(env.Type, "thread_") {
		threadID = str(data, "id")
	}
	if threadID != "" {
		owner := s.threadOwnerCached(threadID)
		return owner != "" && owner == acc.ID
	}
	if env.Type == "workspace_created" || env.Type == "workspace_updated" || env.Type == "workspace_deleted" {
		if wsID := str(data, "id"); wsID != "" {
			db := s.DB()
			if db == nil {
				return false
			}
			var owner string
			if err := db.QueryRow(`SELECT COALESCE(account_id, '') FROM workspaces WHERE id = ?`, wsID).Scan(&owner); err == nil && owner != "" {
				return owner == acc.ID
			}
		}
		return false
	}
	if botID := str(data, "botId"); botID != "" {
		owner := s.botOwnerCached(botID)
		return owner != "" && owner == acc.ID
	}
	if strings.HasPrefix(env.Type, "bot_") {
		if botID := str(data, "id"); botID != "" {
			owner := s.botOwnerCached(botID)
			return owner != "" && owner == acc.ID
		}
	}
	return false
}

// canReceiveMemoryWS restricts /ws/memory broadcasts to the owning account.
func (s *Server) canReceiveMemoryWS(c *wshub.Client, msg []byte) bool {
	if c == nil || c.Request == nil {
		return true
	}
	acc := pixauth.AccountFromContext(c.Request.Context())
	if acc == nil {
		return true
	}
	var env struct {
		Data struct {
			UserID    string `json:"userId"`
			AccountID string `json:"accountId"`
			MemoryID  string `json:"memoryId"`
			ID        string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(msg, &env); err != nil {
		return false
	}
	if env.Data.AccountID != "" {
		return env.Data.AccountID == acc.ID
	}
	if env.Data.UserID != "" {
		return env.Data.UserID == acc.ID
	}
	id := env.Data.MemoryID
	if id == "" {
		id = env.Data.ID
	}
	if id != "" {
		return s.accountOwnsMemory(acc.ID, id)
	}
	return false
}
