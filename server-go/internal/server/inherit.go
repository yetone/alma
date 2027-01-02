package server

// G27 slice 2: turnSettingsInheritance.ts for the idle driver. A turn the
// server starts itself (a goal's, a steering follow-up's, …) carries no tool
// selection; generateChatResponse gives it the thread's last interactive
// turn's (captureInteractiveTurnSettings / inheritTurnSettings), or after a
// restart the thread's saved selection (interactiveTurnSettingsFor), so its
// request sends the same tool list and keeps the prompt cache. A Go-started
// turn handed back to Node carries those settings on the internal claim;
// Node checks the bound picker and workspace against the live thread.

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/turnprep"
)

// settingsInheritingSources is SETTINGS_INHERITING_SOURCES.
var settingsInheritingSources = map[string]bool{
	"background-resume": true, "steering-followup": true, "loop": true,
	"goal": true, "recovery": true, "personal-followup": true,
}

// turnSettings is InheritableTurnSettings (fast: fastMode, G410).
type turnSettings struct {
	toolKeys, mcp, effort, fast any
	capturedAt                  int64
	policy                      turnSettingsPolicy
}

type turnSettingsPolicy struct {
	workspaceID, workspaceHostID, savedJSON, defaultSelection string
}

func (p turnSettingsPolicy) object() *jsonx.Object {
	o := jsonx.NewObject()
	o.Set("workspaceId", p.workspaceID)
	o.Set("workspaceHostId", p.workspaceHostID)
	saved, _ := jsonx.Parse([]byte(p.savedJSON))
	o.Set("savedTools", saved)
	o.Set("defaultSelection", p.defaultSelection)
	return o
}

// constrain keeps an earlier option snapshot from outranking the persisted
// picker when that picker was restricted while the turn was preparing.
func (t turnSettings) constrain() turnSettings {
	saved, _ := jsonx.Parse([]byte(t.policy.savedJSON))
	allowed, manual := saved.([]any)
	if !manual && !(saved == nil && t.policy.defaultSelection == "none") {
		return t
	}
	previous, _ := t.toolKeys.([]any)
	auto := len(previous) == 1 && previous[0] == turnprep.AutoTools
	keys := make([]any, 0, len(allowed))
	if auto {
		globalMCPTools := []string{"ToolSearch", "run_script", "mcp_list_resources", "mcp_read_resource"}
		// Manual MCP keys bypass the Auto server list. DNS-normalized
		// MCP names cannot start with the plugin-- prefix.
		for _, k := range allowed {
			if key, ok := k.(string); ok && !slices.Contains(globalMCPTools, key) &&
				(strings.HasPrefix(key, "plugin--") || !strings.Contains(key, "__")) {
				keys = append(keys, key)
			}
		}
	} else {
		for _, k := range previous {
			if key, ok := k.(string); ok && slices.Contains(allowed, any(key)) {
				keys = append(keys, key)
			}
		}
	}
	if auto || len(keys) == 0 || len(keys) != len(previous) {
		t.toolKeys, t.mcp = keys, []any{}
	}
	return t
}

// interactiveSettings is Node's lastInteractiveTurnSettings for the turns
// the idle driver ran.
type interactiveSettings struct {
	mu sync.Mutex
	m  map[string]turnSettings
}

func (i *interactiveSettings) set(threadID string, t turnSettings) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.m == nil {
		i.m = map[string]turnSettings{}
	}
	if previous, ok := i.m[threadID]; !ok || t.capturedAt >= previous.capturedAt {
		i.m[threadID] = t
	}
}

func (i *interactiveSettings) get(threadID string) (turnSettings, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	t, ok := i.m[threadID]
	return t, ok
}

func (i *interactiveSettings) applicable(threadID string, p turnSettingsPolicy) (turnSettings, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	t, ok := i.m[threadID]
	if ok && t.policy != p {
		delete(i.m, threadID) // A later return to this scope cannot revive t.
		return turnSettings{}, false
	}
	return t, ok
}

// acceptInteractiveTurnSettings is only called by the authenticated Node
// bridge while the matching Go claim is live. Check policy on use, including
// if the thread's picker changed while the Node turn was still running.
func (s *Server) acceptInteractiveTurnSettings(threadID string, raw json.RawMessage) {
	v, err := jsonx.Parse(raw)
	o, _ := jsonx.AsObject(v)
	if err != nil || o == nil {
		return
	}
	policy, _ := jsonx.AsObject(o.Val("policy"))
	settings, _ := jsonx.AsObject(o.Val("settings"))
	capturedAt, _ := o.Val("capturedAt").(float64)
	if policy == nil || settings == nil || capturedAt <= 0 {
		return
	}
	keys, ok := settings.Val("toolKeys").([]any)
	if !ok || slices.ContainsFunc(keys, notString) {
		return
	}
	mcp := settings.Val("enabledMCPServerIds")
	if servers, ok := mcp.([]any); mcp != nil && (!ok || slices.ContainsFunc(servers, notString)) {
		return
	}
	workspaceID, _ := policy.Val("workspaceId").(string)
	workspaceHostID, _ := policy.Val("workspaceHostId").(string)
	defaultSelection, _ := policy.Val("defaultSelection").(string)
	t := turnSettings{
		toolKeys: keys, mcp: mcp, effort: settings.Val("reasoningEffort"), fast: turnprep.FastChoice(settings.Val("fastMode")),
		capturedAt: int64(capturedAt), policy: turnSettingsPolicy{
			workspaceID: workspaceID, workspaceHostID: workspaceHostID,
			savedJSON: string(jsonx.Marshal(policy.Val("savedTools"))), defaultSelection: defaultSelection,
		},
	}
	s.interactive.set(threadID, t.constrain())
}

func notString(v any) bool {
	_, ok := v.(string)
	return !ok
}

// inheritSettings is generateChatResponse's capture-or-inherit on the
// entered send e (after the WS handler's pickerless read): a send that
// names its tools and is not one the server started is remembered; a
// server-started one fills what it left unset from the remembered or the
// saved selection. why != "": the saved selection cannot be read as Node
// reads it.
func (s *Server) inheritSettings(ctx context.Context, db *sql.DB, threadID string, e *turnprep.EnteredSend) (inherited bool, why string) {
	src := e.Source()
	if !settingsInheritingSources[src] {
		if (src != "" && src != "app") || e.BotID != "" || e.RoomThreadID != "" {
			return false, ""
		}
		// A read-only or no-tools frame never enters the idle builder.
		if _, ok := e.ToolKeys.([]any); ok {
			policy, why := s.readTurnSettingsPolicy(ctx, db, threadID)
			if why != "" {
				return false, why
			}
			t := turnSettings{
				toolKeys: jsonx.DeepClone(e.ToolKeys), mcp: jsonx.DeepClone(e.EnabledMCP),
				effort: e.Effort, fast: turnprep.FastChoice(e.FastMode), capturedAt: time.Now().UnixMilli(), policy: policy,
			}
			// Keep the frame's selection for this turn. The persisted
			// picker caps the snapshot used by later automated turns.
			s.interactive.set(threadID, t.constrain())
		}
		return false, ""
	}
	fb, found, why := s.interactiveTurnSettingsFor(ctx, db, threadID)
	if why != "" {
		return false, why
	}
	if !found {
		// With no trustworthy previous choice there is no tool discovery.
		fb.toolKeys, fb.mcp = []any{}, []any{}
	}
	// inheritTurnSettings: only what the turn left undefined.
	if e.ToolKeys == nil {
		e.ToolKeys = jsonx.DeepClone(fb.toolKeys)
	}
	if e.EnabledMCP == nil {
		e.EnabledMCP = jsonx.DeepClone(fb.mcp)
	}
	if e.Effort == nil {
		e.Effort = fb.effort
	}
	if turnprep.FastChoice(e.FastMode) == nil {
		e.FastMode = fb.fast
	}
	return true, ""
}

// readTurnSettingsPolicy snapshots the persisted picker that a remembered
// selection was made under. Invalidate only when that picker or scope changes.
func (s *Server) readTurnSettingsPolicy(ctx context.Context, db *sql.DB, threadID string) (turnSettingsPolicy, string) {
	p := turnSettingsPolicy{savedJSON: "null", defaultSelection: "auto"}
	if db == nil {
		return p, ""
	}
	var raw, workspaceID, workspaceHostID sql.NullString
	if err := db.QueryRowContext(ctx, `
		SELECT t."tools", COALESCE(w."id", t."workspace_id"), w."remote_host_id"
		FROM "chat_threads" t LEFT JOIN "workspaces" w ON w."id" =
			CASE WHEN t."enable_artifacts" <> 0 AND COALESCE(t."artifact_workspace_id", '') <> ''
			THEN t."artifact_workspace_id" ELSE t."workspace_id" END
		WHERE t."id" = ?`, threadID).Scan(&raw, &workspaceID, &workspaceHostID); err != nil {
		return p, "thread tool policy: " + err.Error()
	}
	p.workspaceID, p.workspaceHostID = workspaceID.String, workspaceHostID.String
	if raw.Valid && raw.String != "" {
		v, err := jsonx.Parse([]byte(raw.String))
		if err != nil {
			return p, "thread tools: bad JSON"
		}
		p.savedJSON = string(jsonx.Marshal(v))
	}
	if p.savedJSON == "null" && s.Settings != nil {
		st, err := s.Settings.Stored(ctx)
		if err != nil {
			return p, "settings: " + err.Error()
		}
		if st != nil {
			if chat, _ := jsonx.AsObject(st.Val("chat")); chat != nil {
				if selection, ok := chat.Val("defaultToolSelection").(string); ok {
					p.defaultSelection = selection
				}
			}
		}
	}
	return p, ""
}

// interactiveTurnSettingsFor is Node's: the remembered settings while still
// applicable, else the saved selection. An unset picker is ambiguous after a
// restart, so it cannot opt a background turn into discovery.
func (s *Server) interactiveTurnSettingsFor(ctx context.Context, db *sql.DB, threadID string) (turnSettings, bool, string) {
	p, why := s.readTurnSettingsPolicy(ctx, db, threadID)
	if why != "" {
		return turnSettings{}, false, why
	}
	if t, ok := s.interactive.applicable(threadID, p); ok {
		return t.constrain(), true, ""
	}
	t := turnSettings{policy: p}
	saved, _ := jsonx.Parse([]byte(p.savedJSON))
	switch k := saved.(type) {
	case string:
		if k == turnprep.AutoTools {
			t.toolKeys = []any{turnprep.AutoTools}
			return t, true, ""
		}
	case []any:
		keys := make([]any, 0, len(k))
		for _, v := range k {
			if key, ok := v.(string); ok {
				keys = append(keys, key)
			}
		}
		t.toolKeys = keys
		return t, true, ""
	}
	if p.defaultSelection == "none" {
		t.toolKeys = []any{}
		return t, true, ""
	}
	return t, false, ""
}

// inheritedTurnSettingsForNode is called under the held claim when Go sends
// one of its own automated turns to Node, including after a failed Go build.
func (s *Server) inheritedTurnSettingsForNode(threadID string, frame []byte) *jsonx.Object {
	v, err := jsonx.Parse(frame)
	o, _ := jsonx.AsObject(v)
	if err != nil || o == nil {
		return nil
	}
	d, _ := jsonx.AsObject(o.Val("data"))
	if d == nil || d.Val("threadId") != threadID || jsonx.Truthy(d.Val("noTools")) || jsonx.Truthy(d.Val("readOnly")) {
		return nil
	}
	source, _ := d.Val("source").(string)
	if !settingsInheritingSources[source] {
		return nil
	}
	s.openDB()
	return s.nodeTurnSettings(context.Background(), threadID)
}

// Node can own a background shell even though Go received the interactive
// send. Its internal flush has no Go claim. Read the same scoped snapshot;
// this private route neither creates a claim nor accepts a caller's settings.
const backgroundSettingsPath = "/__alma_go/background-settings"

func (s *Server) serveBackgroundSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !s.fromNode(r) {
		http.NotFound(w, r)
		return
	}
	var req struct {
		ThreadID string `json:"threadId"`
	}
	body := http.MaxBytesReader(w, r.Body, 4096)
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || req.ThreadID == "" || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	out := s.nodeTurnSettings(r.Context(), req.ThreadID)
	if out == nil {
		_, _ = w.Write([]byte("null"))
		return
	}
	_, _ = w.Write(jsonx.Marshal(out))
}

func (s *Server) nodeTurnSettings(parent context.Context, threadID string) *jsonx.Object {
	db := s.DB()
	if db == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	fb, found, why := s.interactiveTurnSettingsFor(ctx, db, threadID)
	if !found || why != "" {
		return nil
	}
	settings := jsonx.NewObject()
	settings.Set("toolKeys", fb.toolKeys)
	if fb.mcp != nil {
		settings.Set("enabledMCPServerIds", fb.mcp)
	}
	if fb.effort != nil {
		settings.Set("reasoningEffort", fb.effort)
	}
	if fb.fast != nil {
		settings.Set("fastMode", fb.fast)
	}
	out := jsonx.NewObject()
	out.Set("threadId", threadID)
	out.Set("policy", fb.policy.object())
	out.Set("settings", settings)
	out.Set("capturedAt", fb.capturedAt)
	return out
}
