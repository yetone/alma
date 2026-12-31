package telegrambridge

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/bridgeidle"
	"github.com/yetone/alma/server-go/internal/chanbind"
	"github.com/yetone/alma/server-go/internal/dbrow"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/threadshttp"
)

// The chat → thread mapping (channelMappingService for platform telegram),
// on channel_mappings directly.

const platform = "telegram"

func (b *Bot) accountID() string {
	if b.own == nil || b.own.account == nil {
		return ""
	}
	return str(b.own.account.Val("botId"))
}

// Telegram uses the same numeric chat ID across bots. Keep the legacy
// mapping key untouched and namespace only additional accounts.
func (b *Bot) mappingPlatform() string {
	if id := b.accountID(); id != "" {
		return platform + ":" + id
	}
	return platform
}

func (b *Bot) accountDM(chatID string) bool {
	return b.accountID() != "" && chatID != "" && !strings.HasPrefix(chatID, "-")
}

var errNoDB = errors.New("database not open")

func (b *Bot) db() (*sql.DB, error) {
	if b.s.cfg.DB == nil {
		return nil, errNoDB
	}
	db := b.s.cfg.DB()
	if db == nil {
		return nil, errNoDB
	}
	return db, nil
}

type mapping struct {
	threadID string
	isActive bool
}

func isoNow() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

func randomUUID() string {
	var u [16]byte
	_, _ = rand.Read(u[:])
	u[6] = u[6]&0x0f | 0x40
	u[8] = u[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:16])
}

// activeMapping is getActiveChannelMapping.
func (b *Bot) activeMapping(chatID, userID string) (string, bool, error) {
	db, err := b.db()
	if err != nil {
		return "", false, err
	}
	var threadID string
	err = db.QueryRow(`SELECT thread_id FROM channel_mappings WHERE platform = ? AND external_chat_id = ? AND external_user_id = ? AND is_active = 1`, b.mappingPlatform(), chatID, userID).Scan(&threadID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return threadID, err == nil, err
}

// binding is the chat's partner binding (chanbind), if it has one.
func (b *Bot) binding(chatID string) (chanbind.Binding, bool) {
	if b.accountDM(chatID) {
		if resolve := b.s.cfg.AccountBot; resolve != nil {
			bd, ok := resolve(b.ctx, b.accountID())
			if ok && bd.BotID == b.accountID() && bd.ThreadID != "" {
				return bd, true
			}
		}
		return chanbind.Binding{}, false
	}
	if b.s.cfg.BoundChannel == nil || chatID == "" {
		return chanbind.Binding{}, false
	}
	return b.s.cfg.BoundChannel(b.ctx, platform, chatID)
}

// getOrCreateMapping is channelMappingService.getOrCreateMapping.
func (b *Bot) getOrCreateMapping(chatID, userID string, defaultModel, workspaceID any) (string, bool, chanbind.Binding, error) {
	bd, ok := b.binding(chatID)
	if ok {
		db, err := b.db()
		if err != nil {
			return "", false, bd, err
		}
		id, err := chanbind.Route(b.ctx, db, b.mappingPlatform(), chatID, userID, bd)
		return id, false, bd, err
	}
	if b.accountDM(chatID) {
		return "", false, bd, errors.New("Telegram account bot unavailable")
	}
	if id, ok, err := b.activeMapping(chatID, userID); err != nil || ok {
		return id, false, bd, err
	}
	threadID, err := b.createThread("Telegram Chat", defaultModel, workspaceID, nil)
	if err != nil {
		return "", false, bd, err
	}
	db, err := b.db()
	if err != nil {
		return "", false, bd, err
	}
	now := isoNow()
	_, err = db.Exec(`INSERT INTO channel_mappings (id, platform, external_chat_id, external_user_id, thread_id, is_active, created_at, updated_at) VALUES (?, ?, ?, ?, ?, 1, ?, ?)`,
		randomUUID(), b.mappingPlatform(), chatID, userID, threadID, now, now)
	if err != nil {
		return "", false, bd, err
	}
	return threadID, true, bd, nil
}

// setActiveThread is setActiveChannelMapping.
func (b *Bot) setActiveThread(chatID, userID, threadID string) error {
	db, err := b.db()
	if err != nil {
		return err
	}
	if _, err := db.Exec(`UPDATE channel_mappings SET is_active = 0, updated_at = ? WHERE platform = ? AND external_chat_id = ? AND external_user_id = ?`, isoNow(), b.mappingPlatform(), chatID, userID); err != nil {
		return err
	}
	res, err := db.Exec(`UPDATE channel_mappings SET is_active = 1, updated_at = ? WHERE platform = ? AND external_chat_id = ? AND external_user_id = ? AND thread_id = ?`, isoNow(), b.mappingPlatform(), chatID, userID, threadID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		now := isoNow()
		_, err = db.Exec(`INSERT INTO channel_mappings (id, platform, external_chat_id, external_user_id, thread_id, is_active, created_at, updated_at) VALUES (?, ?, ?, ?, ?, 1, ?, ?)`,
			dbrow.NewID(), b.mappingPlatform(), chatID, userID, threadID, now, now)
	}
	return err
}

// userMappings is getChannelMappingsForUser (updatedAt desc).
func (b *Bot) userMappings(userID string) ([]mapping, error) {
	db, err := b.db()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT thread_id, is_active FROM channel_mappings WHERE platform = ? AND external_user_id = ? ORDER BY updated_at DESC`, b.mappingPlatform(), userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []mapping
	for rows.Next() {
		var m mapping
		var active sql.NullInt64
		if err := rows.Scan(&m.threadID, &active); err != nil {
			return nil, err
		}
		m.isActive = active.Valid && active.Int64 != 0
		out = append(out, m)
	}
	return out, rows.Err()
}

// mappedChatID is the fallback path's
// SELECT external_chat_id … WHERE platform = 'telegram' AND thread_id = ? AND is_active = 1.
func (b *Bot) mappedChatID(threadID string) (string, bool, error) {
	db, err := b.db()
	if err != nil {
		return "", false, err
	}
	var chat string
	// A pre-existing /continue or chat binding can point the main bot at
	// this same DM. An untracked broadcast has no proof of its recipient.
	err = db.QueryRow(`SELECT external_chat_id FROM channel_mappings m
		WHERE platform = ? AND thread_id = ? AND is_active = 1
		AND NOT EXISTS (SELECT 1 FROM channel_mappings other WHERE other.thread_id = m.thread_id
			AND other.platform LIKE 'telegram:%' AND other.platform != m.platform AND other.is_active = 1)
		LIMIT 1`, b.mappingPlatform(), threadID).Scan(&chat)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return chat, err == nil, err
}

// --- threads, messages, settings ---

type threadRow struct {
	title        sql.NullString
	model        sql.NullString
	workspaceID  sql.NullString
	isGenerating bool
}

// thread is getThreadById (nil: none).
func (b *Bot) thread(id string) (*threadRow, error) {
	db, err := b.db()
	if err != nil {
		return nil, err
	}
	var t threadRow
	var gen sql.NullInt64
	err = db.QueryRow(`SELECT title, model, workspace_id, is_generating FROM chat_threads WHERE id = ?`, id).Scan(&t.title, &t.model, &t.workspaceID, &gen)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t.isGenerating = gen.Valid && gen.Int64 != 0
	return &t, nil
}

// createThread is databaseService.createThread in Node.
func (b *Bot) createThread(title string, model, workspaceID, parentThreadID any) (string, error) {
	if threadsInGo() {
		id, err := b.goCreateThread(title, model, workspaceID, parentThreadID)
		if !errors.Is(err, errThreadsNode) {
			return id, err
		}
	}
	v, err := b.call("create-thread", obj("title", title, "model", model, "workspaceId", workspaceID, "parentThreadId", parentThreadID))
	if err != nil {
		return "", err
	}
	id := str(get(v, "id"))
	if id == "" {
		return "", errors.New("create-thread: no id")
	}
	return id, nil
}

// turnReply is the watchdog's lastAssistant (G405, bridgeidle.TurnReply):
// stale when the thread's last reply is an earlier turn's.
func (b *Bot) turnReply(threadID string) (*jsonx.Object, bool, error) {
	_, msg, stale, err := b.turnReplyRow(threadID)
	return msg, stale, err
}

// turnReplyRow is turnReply plus the matched row's id.
func (b *Bot) turnReplyRow(threadID string) (string, *jsonx.Object, bool, error) {
	db, err := b.db()
	if err != nil {
		return "", nil, false, err
	}
	return bridgeidle.TurnReplyRow(db, threadID)
}

// lastAssistant is the thread's last top-level (non-subagent) assistant row:
// the row's id and its message.
func (b *Bot) lastAssistant(threadID string) (string, *jsonx.Object, error) {
	return b.assistantMessage(threadID, "")
}

// assistantMessage returns the named top-level assistant row when
// assistantMessageID is set (ignoring subagent rows with parentToolCallId),
// falling back to the thread's last top-level assistant row.
func (b *Bot) assistantMessage(threadID, assistantMessageID string) (string, *jsonx.Object, error) {
	db, err := b.db()
	if err != nil {
		return "", nil, err
	}
	rows, err := threadshttp.ThreadMessages(db, threadID)
	if err != nil {
		return "", nil, err
	}
	parse := func(row any) (string, *jsonx.Object, bool) {
		if jsonx.Truthy(get(row, "parentToolCallId")) {
			return "", nil, false
		}
		msg := get(row, "message")
		if s, ok := msg.(string); ok {
			if v, err := jsonx.Parse([]byte(s)); err == nil {
				msg = v
			}
		}
		if m, ok := jsonx.AsObject(msg); ok && m.Val("role") == "assistant" {
			return jsonx.ToString(get(row, "id")), m, true
		}
		return "", nil, false
	}
	if assistantMessageID != "" {
		for _, r := range rows {
			if jsonx.ToString(get(r, "id")) != assistantMessageID {
				continue
			}
			if id, m, ok := parse(r); ok {
				return id, m, nil
			}
		}
	}
	for i := len(rows) - 1; i >= 0; i-- {
		if id, m, ok := parse(rows[i]); ok {
			return id, m, nil
		}
	}
	return "", nil, nil
}

func parts(msg *jsonx.Object) []any {
	if msg == nil {
		return nil
	}
	p, _ := msg.Val("parts").([]any)
	return p
}

// settings is JSON.parse(databaseService.getSettings().settingsData).
func (b *Bot) settings() *jsonx.Object {
	if b.s.cfg.Settings == nil {
		return jsonx.NewObject()
	}
	ctx, cancel := context.WithTimeout(b.ctx, 10*time.Second)
	defer cancel()
	o, err := b.s.cfg.Settings(ctx)
	if err != nil || o == nil {
		return jsonx.NewObject()
	}
	if b.accountID() != "" {
		o = o.Clone()
		// The /model picker mutates stored settings without restarting the poll.
		tg := b.own.account
		for _, a := range asList(get(o, "telegram", "accounts")) {
			if get(a, "botId") == b.accountID() {
				tg, _ = jsonx.AsObject(a)
				break
			}
		}
		o.Set("telegram", tg)
	}
	return o
}

// or is a || b.
func or(vs ...any) any {
	for _, v := range vs {
		if jsonx.Truthy(v) {
			return v
		}
	}
	if len(vs) == 0 {
		return nil
	}
	return vs[len(vs)-1]
}
