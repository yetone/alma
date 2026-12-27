package bots

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/router"
)

type instruction struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Content string `json:"content"`
}

type instructionRef struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

type instructionLibrary struct {
	Items    []instruction               `json:"items"`
	Bindings map[string][]instructionRef `json:"bindings"`
}

// InstructionPrompt reads just this speaker's enabled bodies on every turn.
// Names are library labels. Keep whitespace, including Markdown indentation.
func (r *Registry) InstructionPrompt(ctx context.Context, botID string) (string, error) {
	db, err := r.db(ctx)
	if err != nil {
		return "", err
	}
	rows, err := db.QueryContext(ctx, `SELECT i.content FROM bot_instruction_bindings b
		JOIN bot_instructions i ON i.id = b.instruction_id
		WHERE b.bot_id = ? AND b.enabled = 1 ORDER BY b.position`, botID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var bodies []string
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			return "", err
		}
		bodies = append(bodies, text)
	}
	return strings.Join(bodies, "\n\n"), rows.Err()
}

// Read both halves in the same transaction as the edit. A slow settings
// client can use the response directly, without reloading a stale bot list.
func readInstructions(ctx context.Context, tx *sql.Tx) (*instructionLibrary, error) {
	lib := &instructionLibrary{Items: []instruction{}, Bindings: make(map[string][]instructionRef)}
	rows, err := tx.QueryContext(ctx, `SELECT id, name, content FROM bot_instructions ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item instruction
		if err := rows.Scan(&item.ID, &item.Name, &item.Content); err != nil {
			return nil, err
		}
		lib.Items = append(lib.Items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	refs, err := tx.QueryContext(ctx, `SELECT bot_id, instruction_id, enabled FROM bot_instruction_bindings ORDER BY bot_id, position`)
	if err != nil {
		return nil, err
	}
	defer refs.Close()
	for refs.Next() {
		var botID string
		var ref instructionRef
		if err := refs.Scan(&botID, &ref.ID, &ref.Enabled); err != nil {
			return nil, err
		}
		lib.Bindings[botID] = append(lib.Bindings[botID], ref)
	}
	return lib, refs.Err()
}

func saveInstruction(ctx context.Context, tx *sql.Tx, id string, body []byte) error {
	var item instruction
	if !utf8.Valid(body) || json.Unmarshal(body, &item) != nil || strings.TrimSpace(item.Name) == "" ||
		strings.TrimSpace(item.Content) == "" || strings.ContainsAny(item.Name, "\r\n\x00") || strings.ContainsRune(item.Content, 0) {
		return berr(400, "A single-line name and instruction content are required")
	}
	item.Name = strings.TrimSpace(item.Name)
	if id == "" {
		_, err := tx.ExecContext(ctx, `INSERT INTO bot_instructions (id, name, content) VALUES (?, ?, ?)`, "ins_"+shortID(), item.Name, item.Content)
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE bot_instructions SET name = ?, content = ? WHERE id = ?`, item.Name, item.Content, id)
	if err == nil {
		if n, _ := res.RowsAffected(); n == 0 {
			return berr(404, "Instruction not found")
		}
	}
	return err
}

func deleteInstruction(ctx context.Context, tx *sql.Tx, id string, _ []byte) error {
	// SQLite foreign keys may be off. Even a disabled link blocks deletion.
	res, err := tx.ExecContext(ctx, `DELETE FROM bot_instructions WHERE id = ? AND NOT EXISTS
		(SELECT 1 FROM bot_instruction_bindings WHERE instruction_id = ?)`, id, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_instructions WHERE id = ?)`, id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return berr(404, "Instruction not found")
		}
		return berr(409, "Unlink this instruction from all bots first")
	}
	return nil
}

func bindInstructions(ctx context.Context, tx *sql.Tx, botID string, body []byte) error {
	var in struct {
		Bindings []struct {
			ID      string `json:"id"`
			Enabled *bool  `json:"enabled"`
		} `json:"bindings"`
	}
	if json.Unmarshal(body, &in) != nil || in.Bindings == nil {
		return berr(400, "bindings must be an array")
	}
	// Acquire the write lock before checking IDs. Invalid replacements roll
	// back in full, including the old order. Only [] means unlink all.
	if _, err := tx.ExecContext(ctx, `DELETE FROM bot_instruction_bindings WHERE bot_id = ?`, botID); err != nil {
		return err
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bots WHERE id = ?)`, botID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return berr(404, "Bot not found")
	}
	seen := make(map[string]bool)
	for pos, ref := range in.Bindings {
		if ref.ID == "" || seen[ref.ID] || ref.Enabled == nil {
			return berr(400, "Each binding needs a unique instruction ID and an enabled flag")
		}
		seen[ref.ID] = true
		res, err := tx.ExecContext(ctx, `INSERT INTO bot_instruction_bindings (bot_id, instruction_id, position, enabled)
			SELECT ?, id, ?, ? FROM bot_instructions WHERE id = ?`, botID, pos, *ref.Enabled, ref.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return berr(400, "Unknown instruction ID")
		}
	}
	return nil
}

func registerInstructionRoutes(reg *router.Registry, deps RoutesDeps) {
	registry := deps.Orchestrator.Registry
	handle := func(method, path string, edit func(context.Context, *sql.Tx, string, []byte) error) {
		reg.Handle(method, path, Group, true, func(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
			if over {
				return writeErr(w, r, berr(http.StatusRequestEntityTooLarge, "Instruction request too large"))
			}
			// The snapshot includes other bots' bodies, so reads are owner-only too.
			if err := deps.requireUserAction(r, parseMap(body)); err != nil {
				return writeErr(w, r, err)
			}
			ctx := r.Context()
			db, err := registry.db(ctx)
			if err != nil {
				return writeErr(w, r, err)
			}
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				return writeErr(w, r, err)
			}
			defer tx.Rollback()
			if edit != nil {
				if err := edit(ctx, tx, router.Param(r, "id"), body); err != nil {
					return writeErr(w, r, err)
				}
			}
			lib, err := readInstructions(ctx, tx)
			if err != nil {
				return writeErr(w, r, err)
			}
			if err := tx.Commit(); err != nil {
				return writeErr(w, r, err)
			}
			httpx.JSON(w, r, http.StatusOK, lib)
			return nil
		})
	}
	handle("GET", "/api/bot-instructions", nil)
	handle("POST", "/api/bot-instructions", saveInstruction)
	handle("PUT", "/api/bot-instructions/:id", saveInstruction)
	handle("DELETE", "/api/bot-instructions/:id", deleteInstruction)
	handle("PUT", "/api/bots/:id/instructions", bindInstructions)
}
