package server

// G7 4.3 step 3 part 3 (turnprep/lifecycle.go): the inputs Go reads for
// the rest of the lifecycle and model/provider groups — the send's user
// row as Go's save wrote it, the turn's workspace off the thread row, and
// opencode-go's format and openrouter's reasoning gate.

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/embeddings"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/providers"
	"github.com/yetone/alma/server-go/internal/threadshttp"
	"github.com/yetone/alma/server-go/internal/turnprep"
	"github.com/yetone/alma/server-go/internal/turns"
)

// savedUserTTL: a save older than this did not belong to the turn_prompt
// that finds it (its send never reached the prompt), so it is dropped.
const savedUserTTL = 2 * time.Minute

type savedUser struct {
	id, why string
	at      time.Time
	// started: the turn clock Go's entry stamped (G7 part 6), read by the
	// send's first turn_prompt only (Node adopts it on its first prepare;
	// a retry attempt stamps its own).
	started int64
	// read: a turn_prompt has had it, so it is that send's row.
	read bool
}

// savedUsers is the last user row Go's S4a save (or Go's entry) answered
// for each thread, read by the send's turn_prompt (and its retries).
type savedUsers struct {
	mu sync.Mutex
	m  map[string]savedUser
}

// put records a user_save's answer (out) for in's thread.
func (u *savedUsers) put(in, out *jsonx.Object) {
	threadID, _ := in.Val("threadId").(string)
	if threadID == "" {
		return
	}
	r := savedUser{at: time.Now()}
	if n, ok := in.Val("turnStartedAtMs").(float64); ok && n > 0 {
		r.started = int64(n)
	} else if n, ok := in.Val("turnStartedAtMs").(int64); ok && n > 0 {
		r.started = n
	}
	id := ""
	if out != nil {
		id, _ = out.Val("id").(string)
	}
	if out == nil || out.Val("ok") != true || id == "" {
		fb := ""
		if out != nil {
			fb, _ = out.Val("fallback").(string)
		}
		r.why = "Node saved the user row (" + fb + ")"
	} else {
		r.id = id
	}
	u.mu.Lock()
	if u.m == nil {
		u.m = map[string]savedUser{}
	}
	u.m[threadID] = r
	u.mu.Unlock()
}

// get is the thread's last save, kept after the first turn_prompt reads it:
// a Go turn's error retry asks for the same send's prompt again, with the
// same user row and no new save. Its turn clock is read once.
func (u *savedUsers) get(threadID string) (savedUser, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	r, ok := u.m[threadID]
	if ok && time.Since(r.at) > savedUserTTL {
		delete(u.m, threadID)
		return savedUser{}, false
	}
	if ok && (r.started != 0 || !r.read) {
		next := r
		next.started, next.read = 0, true
		u.m[threadID] = next
	}
	return r, ok
}

// retake is enteredSends.retake's half: a retry attempt Go's shell starts
// asks for the send's row again, however long the failed attempt ran, so
// a row a turn_prompt has read starts its TTL over. A long reasoning step
// that hit the stream inactivity timeout after the TTL left the retry
// without its user row, and the turn ended on its first retry (Discord:
// watsonldac).
func (u *savedUsers) retake(threadID string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if r, ok := u.m[threadID]; ok && r.read {
		r.at = time.Now()
		u.m[threadID] = r
	}
}

// turnSavedUser is the turn's savedUserMessageId as Go knows it: the row
// Go saved for the send; none for a send without a user message (Node's
// history section says so; without that word, a retry or a background
// resume); otherwise not Go's to say.
func (s *Server) turnSavedUser(threadID string, withUser any, retryOf, source string) *turnprep.SavedUserInputs {
	w, known := withUser.(bool)
	if (known && !w) || (!known && (retryOf != "" || source == "background-resume")) {
		return &turnprep.SavedUserInputs{}
	}
	if r, ok := s.savedUsers.get(threadID); ok {
		return &turnprep.SavedUserInputs{ID: r.id, Why: r.why, TurnStartedAtMs: r.started}
	}
	return &turnprep.SavedUserInputs{Why: "no user_save reached Go for this send"}
}

// turnWorkspace is prepareTurn's workspace resolution as the thread row
// holds it at turn_run: artifacts mode's workspace (no host), else the
// thread's workspace and its host; an empty path is null (`|| null`).
func turnWorkspace(ctx context.Context, db *sql.DB, threadID string) *turnprep.WorkspaceInputs {
	if db == nil {
		return &turnprep.WorkspaceInputs{Why: "no database"}
	}
	var wsID, artID sql.NullString
	var arts any
	err := db.QueryRowContext(ctx, `SELECT "workspace_id", "enable_artifacts", "artifact_workspace_id" FROM "chat_threads" WHERE "id" = ?`, threadID).Scan(&wsID, &arts, &artID)
	if errors.Is(err, sql.ErrNoRows) {
		return &turnprep.WorkspaceInputs{Why: "no thread row"}
	}
	if err != nil {
		return &turnprep.WorkspaceInputs{Why: "thread row: " + err.Error()}
	}
	ws := func(id string) (path, host *string, why string) {
		var p, h sql.NullString
		err := db.QueryRowContext(ctx, `SELECT "path", "remote_host_id" FROM "workspaces" WHERE "id" = ?`, id).Scan(&p, &h)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ""
		}
		if err != nil {
			return nil, nil, "workspace row: " + err.Error()
		}
		if p.Valid && p.String != "" {
			path = &p.String
		}
		if h.Valid {
			host = &h.String
		}
		return path, host, ""
	}
	if n, ok := arts.(int64); ok && n == 1 && artID.Valid && artID.String != "" {
		path, _, why := ws(artID.String)
		if why != "" {
			return &turnprep.WorkspaceInputs{Why: why}
		}
		if path != nil {
			return &turnprep.WorkspaceInputs{Path: path}
		}
		// No artifact path: the session workspace Node provisioned is the
		// thread's now.
		if wsID.Valid && wsID.String != "" {
			p, _, why := ws(wsID.String)
			return &turnprep.WorkspaceInputs{Path: p, Why: why}
		}
		return &turnprep.WorkspaceInputs{}
	} else if !ok && arts != nil {
		return &turnprep.WorkspaceInputs{Why: "enable_artifacts not an integer"}
	}
	if !wsID.Valid || wsID.String == "" {
		return &turnprep.WorkspaceInputs{}
	}
	path, host, why := ws(wsID.String)
	return &turnprep.WorkspaceInputs{Path: path, HostID: host, Why: why}
}

// turnModelWireInputs is group 6's inputs (turnprep/lifecycle.go): the
// turn's model string and its database provider row; opencode-go's API
// format; openrouter's effort (buildTurnProviderOptions' reasoning inputs:
// the send's effort h carries, the thread's, the project's default and the
// stored model's levels).
func (s *Server) turnModelWireInputs(ctx context.Context, db *sql.DB, model string, h, thread *jsonx.Object) *turnprep.ModelWireInputs {
	in := &turnprep.ModelWireInputs{Model: model}
	pid, mid, ok := embeddings.ParseModelString(model)
	if !ok || strings.HasPrefix(pid, "plugin:") {
		return in
	}
	row, err := providers.ByID(ctx, db, pid)
	switch {
	case err != nil:
		in.RowWhy = "provider row: " + err.Error()
		return in
	case row == nil:
		in.RowWhy = "no provider row"
		return in
	}
	in.Row = row
	switch typ, _ := row.Val("type").(string); typ {
	case "opencode-go":
		in.OpenCodeGoFormat = turns.OpenCodeGoFormat(mid, string(jsonx.Marshal(row.Val("availableModels"))))
	case "openrouter":
		on, why := s.turnReasoningOn(ctx, db, row, mid, h, thread)
		in.ReasoningOn, in.ReasoningWhy = on, why
	}
	return in
}

func (s *Server) turnReasoningOn(ctx context.Context, db *sql.DB, row *jsonx.Object, modelID string, h, thread *jsonx.Object) (*bool, string) {
	if thread == nil {
		return nil, "no thread row"
	}
	reqV, has := h.Get("reasoningEffort")
	if !has {
		return nil, "no reasoningEffort in the history section"
	}
	optStr := func(v any) (*string, bool) {
		switch x := v.(type) {
		case nil:
			return nil, true
		case string:
			return &x, true
		}
		return nil, false
	}
	requested, ok1 := optStr(reqV)
	threadEffort, ok2 := optStr(thread.Val("reasoningEffort"))
	if !ok1 || !ok2 {
		return nil, "an effort that is not a string"
	}
	supports, why := s.modelCap(ctx, row, modelID, "reasoning")
	if why != "" {
		return nil, why
	}
	var projectDefault *string
	if ws, _ := thread.Val("workspaceId").(string); ws != "" {
		_, e, err := threadshttp.ProjectRunDefaults(db, ws)
		if err != nil {
			return nil, "project defaults: " + err.Error()
		}
		if e != "" {
			projectDefault = &e
		}
	}
	levels, ok := storedReasoningLevels(row, modelID)
	if !ok {
		return nil, "reasoning levels that are not strings"
	}
	effort := turns.ResolveReasoningEffort(supports, requested, threadEffort, projectDefault, levels)
	on := effort != "off" && effort != "none"
	return &on, ""
}

// storedReasoningLevels is `overrides?.reasoningLevels ??
// caps?.reasoningLevels` of the stored model.
func storedReasoningLevels(row *jsonx.Object, modelID string) ([]string, bool) {
	models, _ := row.Val("availableModels").([]any)
	for _, m := range models {
		mo, ok := jsonx.AsObject(m)
		if !ok || mo.Val("id") != modelID {
			continue
		}
		var v any
		if ov, ok := jsonx.AsObject(mo.Val("capabilityOverrides")); ok {
			v = ov.Val("reasoningLevels")
		}
		if v == nil {
			if caps, ok := jsonx.AsObject(mo.Val("capabilities")); ok {
				v = caps.Val("reasoningLevels")
			}
		}
		if v == nil {
			return nil, true
		}
		list, ok := v.([]any)
		if !ok {
			return nil, false
		}
		out := make([]string, 0, len(list))
		for _, l := range list {
			s, ok := l.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	}
	return nil, true
}
