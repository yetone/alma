package bots

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/yetone/alma/server-go/internal/chanbind"
)

// ChannelBinding is one chat (a Telegram/Discord/Feishu/Lark/WeChat
// conversation or group) that belongs to a bot: its messages go to the
// bot's DM thread, so the user keeps one conversation with the bot across
// the app and every channel. Stored in bots.channel_config as
// {"<platform>": {"chats": [{"chatId": "…", "name": "…"}]}}.
type ChannelBinding struct {
	Platform string `json:"platform"`
	ChatID   string `json:"chatId"`
	Name     string `json:"name,omitempty"`
	BotID    string `json:"botId,omitempty"`
}

const maxBindingName = 200

// channelBindings reads the bindings out of a bot's channel_config.
func channelBindings(botID string, cfg map[string]any) []ChannelBinding {
	var out []ChannelBinding
	for _, p := range chanbind.Platforms {
		pc, _ := cfg[p].(map[string]any)
		chats, _ := pc["chats"].([]any)
		for _, c := range chats {
			m, _ := c.(map[string]any)
			id, _ := m["chatId"].(string)
			if strings.TrimSpace(id) == "" {
				continue
			}
			name, _ := m["name"].(string)
			out = append(out, ChannelBinding{Platform: p, ChatID: id, Name: name, BotID: botID})
		}
	}
	return out
}

// setChannelChats writes platform's chat list back into cfg (nil: empty).
func setChannelChats(cfg map[string]any, platform string, list []ChannelBinding) map[string]any {
	if cfg == nil {
		cfg = map[string]any{}
	}
	pc, _ := cfg[platform].(map[string]any)
	if pc == nil {
		pc = map[string]any{}
	}
	chats := make([]any, 0, len(list))
	for _, b := range list {
		e := map[string]any{"chatId": b.ChatID}
		if b.Name != "" {
			e["name"] = b.Name
		}
		chats = append(chats, e)
	}
	if len(chats) == 0 {
		delete(pc, "chats")
	} else {
		pc["chats"] = chats
	}
	if len(pc) == 0 {
		delete(cfg, platform)
	} else {
		cfg[platform] = pc
	}
	return cfg
}

func chatsOn(all []ChannelBinding, platform string) []ChannelBinding {
	var out []ChannelBinding
	for _, b := range all {
		if b.Platform == platform {
			out = append(out, b)
		}
	}
	return out
}

type botChannelRow struct {
	id  string
	dm  string
	cfg map[string]any
}

func readChannelRows(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}) ([]botChannelRow, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, COALESCE(dm_thread_id, ''), channel_config FROM bots`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []botChannelRow
	for rows.Next() {
		var r botChannelRow
		var raw sql.NullString
		if err := rows.Scan(&r.id, &r.dm, &raw); err != nil {
			return nil, err
		}
		if raw.Valid && raw.String != "" {
			_ = json.Unmarshal([]byte(raw.String), &r.cfg)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func validateBinding(platform, chatID string) (string, string, error) {
	platform = strings.ToLower(strings.TrimSpace(platform))
	chatID = strings.TrimSpace(chatID)
	if !chanbind.ValidPlatform(platform) {
		return "", "", berr(400, "platform must be one of telegram, discord, feishu, lark, weixin")
	}
	if chatID == "" {
		return "", "", berr(400, "chatId is required")
	}
	return platform, chatID, nil
}

// ListChannelBindings lists every chat bound to a bot.
func (r *Registry) ListChannelBindings(ctx context.Context) ([]ChannelBinding, error) {
	db, err := r.db(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := readChannelRows(ctx, db)
	if err != nil {
		return nil, err
	}
	out := []ChannelBinding{}
	for _, row := range rows {
		out = append(out, channelBindings(row.id, row.cfg)...)
	}
	return out, nil
}

// BoundBot is the enabled bot a chat belongs to, or nil.
func (r *Registry) BoundBot(ctx context.Context, platform, chatID string) (*BotProfile, error) {
	if platform == "" || chatID == "" {
		return nil, nil
	}
	db, err := r.db(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := readChannelRows(ctx, db)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		for _, b := range channelBindings(row.id, row.cfg) {
			if b.Platform == platform && b.ChatID == chatID {
				bot, err := r.GetBot(ctx, row.id)
				if err != nil || bot == nil || !bot.Enabled {
					return nil, err
				}
				return bot, nil
			}
		}
	}
	return nil, nil
}

// BindChannel makes the chat belong to the bot. A chat belongs to one bot
// at a time: binding it here takes it from any other bot.
func (r *Registry) BindChannel(ctx context.Context, idOrSlug, platform, chatID, name string) (*BotProfile, error) {
	platform, chatID, err := validateBinding(platform, chatID)
	if err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	if rs := []rune(name); len(rs) > maxBindingName {
		name = string(rs[:maxBindingName])
	}
	bot, err := r.GetBot(ctx, idOrSlug)
	if err != nil {
		return nil, err
	}
	if bot == nil {
		return nil, berr(404, "Bot not found")
	}
	db, err := r.db(ctx)
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := readChannelRows(ctx, tx)
	if err != nil {
		return nil, err
	}
	now := nowISO()
	for _, row := range rows {
		all := channelBindings(row.id, row.cfg)
		list := chatsOn(all, platform)
		kept := list[:0:0]
		found := false
		for _, b := range list {
			if b.ChatID == chatID {
				found = true
				if row.id != bot.ID {
					continue
				}
				if name != "" {
					b.Name = name
				}
			}
			kept = append(kept, b)
		}
		if row.id == bot.ID && !found {
			kept = append(kept, ChannelBinding{Platform: platform, ChatID: chatID, Name: name})
		}
		if row.id != bot.ID && !found {
			continue
		}
		cfg := setChannelChats(row.cfg, platform, kept)
		var raw any
		if len(cfg) > 0 {
			b, _ := json.Marshal(cfg)
			raw = string(b)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE bots SET channel_config = ?, updated_at = ? WHERE id = ?`, raw, now, row.id); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	r.emitChange()
	return r.GetBot(ctx, bot.ID)
}

// releaseBotChannels lets go of every chat bound to a bot whose DM thread
// is being deleted with it: each mapping onto the DM thread is deactivated
// and the chat goes back to the thread it had before the binding. Runs in
// DeleteBot's transaction, before the thread rows are removed.
func releaseBotChannels(ctx context.Context, tx *sql.Tx, bot *BotProfile) error {
	if bot == nil || bot.DmThreadID == nil || *bot.DmThreadID == "" {
		return nil
	}
	var one int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'channel_mappings'`).Scan(&one); err != nil {
		return nil // a profile without channel mappings
	}
	dm := *bot.DmThreadID
	seen := map[string]bool{}
	release := func(platform, chatID string) error {
		key := platform + "\x00" + chatID
		if seen[key] {
			return nil
		}
		seen[key] = true
		return chanbind.ReleaseTx(ctx, tx, platform, chatID, dm)
	}
	for _, b := range channelBindings(bot.ID, bot.ChannelConfig) {
		if err := release(b.Platform, b.ChatID); err != nil {
			return err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT platform, external_chat_id FROM channel_mappings WHERE thread_id = ? AND is_active = 1`, dm)
	if err != nil {
		return err
	}
	var pairs [][2]string
	for rows.Next() {
		var p, c string
		if err := rows.Scan(&p, &c); err != nil {
			rows.Close()
			return err
		}
		pairs = append(pairs, [2]string{p, c})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, pc := range pairs {
		if err := release(pc[0], pc[1]); err != nil {
			return err
		}
	}
	return nil
}

// UnbindChannel lets the chat go from the bot. Its mappings onto the bot's
// thread are released, so the chat goes back to a thread of its own.
func (r *Registry) UnbindChannel(ctx context.Context, idOrSlug, platform, chatID string) (*BotProfile, bool, error) {
	platform, chatID, err := validateBinding(platform, chatID)
	if err != nil {
		return nil, false, err
	}
	bot, err := r.GetBot(ctx, idOrSlug)
	if err != nil {
		return nil, false, err
	}
	if bot == nil {
		return nil, false, berr(404, "Bot not found")
	}
	all := channelBindings(bot.ID, bot.ChannelConfig)
	list := chatsOn(all, platform)
	kept := list[:0:0]
	removed := false
	for _, b := range list {
		if b.ChatID == chatID {
			removed = true
			continue
		}
		kept = append(kept, b)
	}
	if !removed {
		return bot, false, nil
	}
	db, err := r.db(ctx)
	if err != nil {
		return nil, false, err
	}
	cfg := setChannelChats(bot.ChannelConfig, platform, kept)
	var raw any
	if len(cfg) > 0 {
		b, _ := json.Marshal(cfg)
		raw = string(b)
	}
	if _, err := db.ExecContext(ctx, `UPDATE bots SET channel_config = ?, updated_at = ? WHERE id = ?`, raw, nowISO(), bot.ID); err != nil {
		return nil, false, err
	}
	if bot.DmThreadID != nil {
		if err := chanbind.Release(ctx, db, platform, chatID, *bot.DmThreadID); err != nil {
			return nil, false, err
		}
	}
	r.emitChange()
	out, err := r.GetBot(ctx, bot.ID)
	return out, true, err
}
