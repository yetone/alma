package telegrambridge

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// G13f: the /model picker's three bridge calls (MessageBridge's
// picker-providers, picker-provider, set-default-model;
// model-picker-providers.ts) answered from Go while Node's plugin provider
// registry is empty: the database providers are then all the picker lists.
// With a plugin provider, or ALMA_NODE_TG_PICKER=1, they are Node's.
const EnvNodePicker = "ALMA_NODE_TG_PICKER"

// errPickerNode: Node is to answer this call.
var errPickerNode = errors.New("picker: Node's")

// pickerCall is b.call(name, args) for a picker call, from Go when it can.
func (b *Bot) pickerCall(name string, args *jsonx.Object) (any, error) {
	if name == "set-default-model" && b.accountID() != "" {
		// Never let Node's legacy picker write the primary account.
		if b.s.cfg.MutateSettings == nil {
			return nil, errors.New("settings unavailable")
		}
		err := b.s.cfg.MutateSettings(b.ctx, func(st *jsonx.Object) error {
			for _, raw := range asList(get(st, "telegram", "accounts")) {
				if a, ok := jsonx.AsObject(raw); ok && a.Val("botId") == b.accountID() && strings.TrimSpace(str(a.Val("botToken"))) == b.own.token {
					a.Set("defaultModel", str(get(args, "model")))
					return nil
				}
			}
			return errors.New("Telegram account no longer configured")
		})
		return nil, err
	}
	if v, err := b.pickerLocal(name, args); !errors.Is(err, errPickerNode) {
		return v, err
	}
	return b.call(name, args)
}

func (b *Bot) pickerLocal(name string, args *jsonx.Object) (any, error) {
	cfg := b.s.cfg
	if nodeKeeps(EnvNodePicker) || nodeChannel() || cfg.DB == nil || cfg.PluginsEmpty == nil || !cfg.PluginsEmpty() {
		return nil, errPickerNode
	}
	db := cfg.DB()
	if db == nil {
		return nil, errPickerNode
	}
	ctx, cancel := context.WithTimeout(b.ctx, 30*time.Second)
	defer cancel()
	switch name {
	case "picker-providers":
		return pickerProviders(ctx, db)
	case "picker-provider":
		var id string
		if args != nil {
			id = str(args.Val("providerId"))
		}
		return pickerProvider(ctx, db, id)
	case "set-default-model":
		if cfg.MutateSettings == nil {
			return nil, errPickerNode
		}
		var model any
		if args != nil {
			if m, ok := args.Val("model").(string); ok {
				model = m
			}
		}
		err := cfg.MutateSettings(ctx, func(s *jsonx.Object) error {
			tg := s.Val("telegram")
			if !jsonx.Truthy(tg) {
				tg = jsonx.NewObject()
				s.Set("telegram", tg)
			}
			o, ok := jsonx.AsObject(tg)
			if !ok || o == nil {
				return errPickerNode // a property set on a primitive
			}
			if model == nil {
				o.Delete("defaultModel") // JSON drops undefined
			} else {
				o.Set("defaultModel", model)
			}
			return nil
		})
		if err != nil {
			return nil, errPickerNode // Node's saveSettings, as before
		}
		return nil, nil
	}
	return nil, errPickerNode
}

// pickerModels is drizzle's json column through parseDbProviderModels:
// ok false for a value Go would read otherwise (drizzle's JSON.parse
// throws, a model that is not a string).
func pickerModels(text sql.NullString) ([]any, bool) {
	if !text.Valid {
		return []any{}, true
	}
	v, err := jsonx.Parse([]byte(text.String))
	if err != nil {
		return nil, false
	}
	if s, isStr := v.(string); isStr {
		if v, err = jsonx.Parse([]byte(s)); err != nil {
			return []any{}, true // the catch: []
		}
	}
	a, isArr := v.([]any)
	if !isArr {
		return []any{}, true
	}
	for _, m := range a {
		if _, isStr := m.(string); !isStr {
			return nil, false
		}
	}
	return a, true
}

// pickerProviders is buildProviderKeyboard over getEnabledProviders().
func pickerProviders(ctx context.Context, db *sql.DB) (any, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, name, models FROM providers WHERE enabled = 1 ORDER BY created_at DESC`)
	if err != nil {
		return nil, errPickerNode
	}
	defer rows.Close()
	out := []any{}
	for rows.Next() {
		var id, name string
		var models sql.NullString
		if rows.Scan(&id, &name, &models) != nil {
			return nil, errPickerNode
		}
		if _, ok := pickerModels(models); !ok {
			return nil, errPickerNode
		}
		out = append(out, []any{obj("text", "📦 "+name, "callback_data", "mp:"+id)})
	}
	if rows.Err() != nil {
		return nil, errPickerNode
	}
	return out, nil
}

// pickerProvider is getModelPickerProvider(id) as the bridge answers it:
// {name, enabledModels}, or null (a plugin: id, with no plugin provider
// registered, is unknown).
func pickerProvider(ctx context.Context, db *sql.DB, id string) (any, error) {
	if strings.HasPrefix(id, "plugin:") {
		return nil, nil
	}
	var name string
	var models sql.NullString
	err := db.QueryRowContext(ctx, `SELECT name, models FROM providers WHERE id = ?`, id).Scan(&name, &models)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errPickerNode
	}
	m, ok := pickerModels(models)
	if !ok {
		return nil, errPickerNode
	}
	return obj("name", name, "enabledModels", m), nil
}
