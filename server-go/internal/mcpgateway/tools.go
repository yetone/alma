package mcpgateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

func exactMeta() map[string]any {
	return map[string]any{"alma/outputSafetyMode": "exact"}
}

func readOnlyAnn(title string) map[string]any {
	return map[string]any{"title": title, "readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false}
}

func actionAnn(title string) map[string]any {
	return map[string]any{"title": title, "readOnlyHint": false, "destructiveHint": false, "idempotentHint": false, "openWorldHint": false}
}

// ToolCatalog returns the 12 built-in Herdr & Alma tools exposed over /mcp.
func ToolCatalog() []map[string]any {
	cat := []map[string]any{
		{
			"name":        "herdr_computers",
			"annotations": readOnlyAnn("List Paired Computers"),
			"description": "List paired remote computers reachable through Alma's Herdr remote tunnel (returns computer 16-hex IDs, labels, and connection states) plus this local computer.",
			"_meta":       exactMeta(),
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "herdr_workspaces",
			"annotations": readOnlyAnn("List Herdr Workspaces"),
			"description": "List active Herdr CLI terminal workspaces, tabs, and running coding agents managed by Alma.",
			"_meta":       exactMeta(),
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"computer": map[string]any{"type": "string", "description": "Optional paired remote computer 16-hex ID or label from herdr_computers (omit or 'local' for this computer)"},
				},
			},
		},
		{
			"name":        "herdr_chats",
			"annotations": readOnlyAnn("List Herdr Chats"),
			"description": "List Herdr CLI agent panes across workspaces with optional workspace or status filtering.",
			"_meta":       exactMeta(),
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"workspace": map[string]any{"type": "string", "description": "Optional workspace ID or label filter"},
					"status":    map[string]any{"type": "string", "description": "Optional agent status filter (working, done, blocked, idle)"},
					"computer":  map[string]any{"type": "string", "description": "Optional paired remote computer 16-hex ID or label from herdr_computers (omit or 'local' for this computer)"},
				},
			},
		},
		{
			"name":        "herdr_read",
			"annotations": readOnlyAnn("Read Herdr Transcript"),
			"description": "Read recent transcript turns from a Herdr CLI agent pane.",
			"_meta":       exactMeta(),
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"pane"},
				"properties": map[string]any{
					"pane":     map[string]any{"type": "string", "description": "Herdr pane ID (e.g. w1:p1)"},
					"limit":    map[string]any{"type": "integer", "description": "Maximum messages to read (default 20)"},
					"computer": map[string]any{"type": "string", "description": "Optional paired remote computer 16-hex ID or label from herdr_computers (omit or 'local' for this computer)"},
				},
			},
		},
		{
			"name":        "herdr_dispatch",
			"annotations": actionAnn("Dispatch Herdr Task"),
			"description": "Spawn or dispatch a coding task to a local Herdr CLI agent (claude, codex, agy, pi, gemini).",
			"_meta":       exactMeta(),
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"text"},
				"properties": map[string]any{
					"text":            map[string]any{"type": "string", "description": "Task prompt to send to the CLI agent"},
					"pane":            map[string]any{"type": "string", "description": "Optional existing pane ID to continue"},
					"workspace":       map[string]any{"type": "string", "description": "Optional workspace ID or label"},
					"cwd":             map[string]any{"type": "string", "description": "Optional working directory"},
					"agent":           map[string]any{"type": "string", "description": "Optional CLI agent kind (claude, codex, agy, pi)"},
					"title":           map[string]any{"type": "string", "description": "Optional short tab title"},
					"reasoningEffort": map[string]any{"type": "string", "description": "Optional reasoning effort (low, medium, high)"},
					"new_workspace":   map[string]any{"type": "boolean", "description": "Create a new Herdr workspace if true"},
					"computer":        map[string]any{"type": "string", "description": "Optional paired remote computer 16-hex ID or label from herdr_computers (omit or 'local' for this computer)"},
				},
			},
		},
		{
			"name":        "herdr_send",
			"annotations": actionAnn("Send to Herdr Pane"),
			"description": "Send a follow-up prompt or approval answer to an existing Herdr CLI pane.",
			"_meta":       exactMeta(),
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"pane"},
				"properties": map[string]any{
					"pane":     map[string]any{"type": "string", "description": "Target Herdr pane ID"},
					"text":     map[string]any{"type": "string", "description": "Message or answer text (optional when answer is true and option is set)"},
					"answer":   map[string]any{"type": "boolean", "description": "If true, answer a pending interactive prompt via /api/herdr/answer"},
					"option":   map[string]any{"type": "integer", "description": "Optional 1-based choice index for interactive TUI menus (with answer=true)"},
					"computer": map[string]any{"type": "string", "description": "Optional paired remote computer 16-hex ID or label from herdr_computers (omit or 'local' for this computer)"},
				},
			},
		},
		{
			"name":        "alma_threads_list",
			"annotations": readOnlyAnn("List Alma Threads"),
			"description": "List recent Alma chat threads.",
			"_meta":       exactMeta(),
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"limit": map[string]any{"type": "integer", "description": "Maximum threads to return (default 20)"},
				},
			},
		},
		{
			"name":        "alma_thread_read",
			"annotations": readOnlyAnn("Read Alma Thread"),
			"description": "Read messages from a specific Alma chat thread.",
			"_meta":       exactMeta(),
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"thread_id"},
				"properties": map[string]any{
					"thread_id": map[string]any{"type": "string", "description": "Alma thread ID"},
					"limit":     map[string]any{"type": "integer", "description": "Maximum recent messages to return (default 30, max 100)"},
				},
			},
		},
		{
			"name":        "alma_boards_list",
			"annotations": readOnlyAnn("List Alma Boards"),
			"description": "List Alma task boards and column counts.",
			"_meta":       exactMeta(),
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "alma_board_create_card",
			"annotations": actionAnn("Create Board Card"),
			"description": "Create a card on an Alma task board.",
			"_meta":       exactMeta(),
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"board_id", "title"},
				"properties": map[string]any{
					"board_id":    map[string]any{"type": "string", "description": "Target board ID"},
					"title":       map[string]any{"type": "string", "description": "Card title"},
					"description": map[string]any{"type": "string", "description": "Optional card description"},
				},
			},
		},
		{
			"name":        "alma_board_get",
			"annotations": readOnlyAnn("Get Alma Board"),
			"description": "Get full details of an Alma task board including its columns and cards.",
			"_meta":       exactMeta(),
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"board_id"},
				"properties": map[string]any{
					"board_id": map[string]any{"type": "string", "description": "Target board ID"},
				},
			},
		},
		{
			"name":        "alma_board_run_card",
			"annotations": actionAnn("Run Board Card"),
			"description": "Run an Alma board card, or send a follow-up message to it when message is provided.",
			"_meta":       exactMeta(),
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"card_id"},
				"properties": map[string]any{
					"card_id": map[string]any{"type": "string", "description": "Target board card ID"},
					"message": map[string]any{"type": "string", "description": "Optional follow-up message to send to the card's session"},
				},
			},
		},
	}
	out := make([]map[string]any, len(cat))
	for i, m := range cat {
		cp := make(map[string]any, len(m))
		for k, v := range m {
			cp[k] = v
		}
		out[i] = cp
	}
	return out
}

func ToolNames() []string {
	cat := ToolCatalog()
	out := make([]string, 0, len(cat))
	for _, t := range cat {
		if n, ok := t["name"].(string); ok {
			out = append(out, n)
		}
	}
	return out
}

func (s *Service) internalCall(ctx context.Context, method, targetPath string, payload any) (int, []byte, error) {
	var bodyReader io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		bodyReader = bytes.NewReader(b)
	}
	if s.InternalHandler != nil {
		req, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1"+targetPath, bodyReader)
		if err != nil {
			return 0, nil, err
		}
		req.Host = "127.0.0.1"
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		s.InternalHandler.ServeHTTP(rec, req)
		return rec.Code, rec.Body.Bytes(), nil
	}
	port := s.PublicPort
	if port <= 0 {
		port = 23001
	}
	req, err := http.NewRequestWithContext(ctx, method, fmt.Sprintf("http://127.0.0.1:%d%s", port, targetPath), bodyReader)
	if err != nil {
		return 0, nil, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: 45 * time.Second}).Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return resp.StatusCode, b, err
}

func firstNonEmptyStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func strArg(m map[string]any, k string) string {
	if v, ok := m[k].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func intArg(m map[string]any, k string, def int) int {
	switch v := m[k].(type) {
	case float64:
		if int(v) > 0 {
			return int(v)
		}
	case int:
		if v > 0 {
			return v
		}
	}
	return def
}

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	b := []byte(s)[:maxBytes]
	for len(b) > 0 && !utf8.Valid(b) {
		b = b[:len(b)-1]
	}
	return string(b)
}

var dataURLRe = regexp.MustCompile(`data:image/[^;\s"']{1,64};base64,[A-Za-z0-9+/=]{200,}`)

func sanitizeToolOutput(txt string) string {
	txt = dataURLRe.ReplaceAllString(txt, "[data-url omitted]")
	return truncateUTF8(txt, 64*1024)
}

func (s *Service) callTool(ctx context.Context, name string, args map[string]any) (string, bool) {
	txt, isErr := s.callToolRaw(ctx, name, args)
	return sanitizeToolOutput(txt), isErr
}

func (s *Service) callToolRaw(ctx context.Context, name string, args map[string]any) (string, bool) {
	if args == nil {
		args = map[string]any{}
	}
	switch name {
	case "herdr_computers":
		code, b, err := s.internalCall(ctx, http.MethodGet, "/api/herdr/computers", nil)
		if err != nil {
			return formatInternalResult(code, b, err)
		}
		if code == http.StatusServiceUnavailable {
			out, _ := json.Marshal(map[string]any{"local": true, "computers": []any{}, "note": "paired remote computers unavailable (desktop tunnel not connected)"})
			return string(out), false
		}
		if code >= 400 {
			return formatInternalResult(code, b, err)
		}
		var parsed map[string]any
		if json.Unmarshal(b, &parsed) != nil || parsed == nil {
			parsed = map[string]any{"computers": []any{}}
		}
		parsed["local"] = true
		if _, ok := parsed["computers"]; !ok {
			parsed["computers"] = []any{}
		}
		out, _ := json.Marshal(parsed)
		return string(out), false
	case "herdr_workspaces":
		base, _, errJSON := s.resolveHerdrBase(ctx, strArg(args, "computer"))
		if errJSON != "" {
			return errJSON, true
		}
		code, b, err := s.internalCall(ctx, http.MethodGet, base+"/workspaces", nil)
		return formatInternalResult(code, b, err)
	case "herdr_chats":
		base, resolvedID, errJSON := s.resolveHerdrBase(ctx, strArg(args, "computer"))
		if errJSON != "" {
			return errJSON, true
		}
		code, b, err := s.internalCall(ctx, http.MethodGet, base+"/workspaces", nil)
		if err != nil || code >= 400 {
			return formatInternalResult(code, b, err)
		}
		wsFilter := strings.ToLower(strArg(args, "workspace"))
		stFilter := strings.ToLower(strArg(args, "status"))
		var parsed map[string]any
		if json.Unmarshal(b, &parsed) != nil {
			return string(b), false
		}
		workspaces, _ := parsed["workspaces"].([]any)
		var chats []map[string]any
		for _, rawWS := range workspaces {
			ws, ok := rawWS.(map[string]any)
			if !ok {
				continue
			}
			wsID := firstNonEmptyStr(ws, "workspace_id", "id")
			wsLabel, _ := ws["label"].(string)
			if wsFilter != "" && !strings.Contains(strings.ToLower(wsID), wsFilter) && !strings.Contains(strings.ToLower(wsLabel), wsFilter) {
				continue
			}
			list, ok := ws["chats"].([]any)
			if !ok {
				list, ok = ws["panes"].([]any)
			}
			if ok {
				for _, rp := range list {
					if pm, ok := rp.(map[string]any); ok {
						st := firstNonEmptyStr(pm, "status", "agent_status")
						if stFilter != "" && !strings.EqualFold(st, stFilter) {
							continue
						}
						pm["workspace_id"] = wsID
						pm["workspace_label"] = wsLabel
						pm["computer"] = resolvedID
						chats = append(chats, pm)
					}
				}
			} else {
				ws["computer"] = resolvedID
				chats = append(chats, ws)
			}
		}
		out, _ := json.MarshalIndent(map[string]any{"count": len(chats), "chats": chats}, "", "  ")
		return string(out), false
	case "herdr_read":
		pane := strArg(args, "pane")
		if pane == "" {
			return `{"error":"pane is required"}`, true
		}
		base, _, errJSON := s.resolveHerdrBase(ctx, strArg(args, "computer"))
		if errJSON != "" {
			return errJSON, true
		}
		limit := intArg(args, "limit", 20)
		q := base + "/chat?pane=" + url.QueryEscape(pane) + "&limit=" + strconv.Itoa(limit)
		code, b, err := s.internalCall(ctx, http.MethodGet, q, nil)
		return formatInternalResult(code, b, err)
	case "herdr_dispatch":
		text := strArg(args, "text")
		if text == "" {
			return `{"error":"text is required"}`, true
		}
		payload := map[string]any{"text": text}
		for _, k := range []string{"pane", "workspace", "cwd", "agent", "title", "reasoningEffort"} {
			if v := strArg(args, k); v != "" {
				payload[k] = v
			}
		}
		if nw, ok := args["new_workspace"].(bool); ok && nw {
			payload["new_workspace"] = true
		}
		base, _, errJSON := s.resolveHerdrBase(ctx, strArg(args, "computer"))
		if errJSON != "" {
			return errJSON, true
		}
		code, b, err := s.internalCall(ctx, http.MethodPost, base+"/task", payload)
		return formatInternalResult(code, b, err)
	case "herdr_send":
		pane := strArg(args, "pane")
		text := strArg(args, "text")
		if pane == "" {
			return `{"error":"pane is required"}`, true
		}
		if ans, _ := args["answer"].(bool); ans {
			payload := map[string]any{"pane": pane, "submit": true}
			if text != "" {
				payload["text"] = text
			}
			if opt := intArg(args, "option", 0); opt > 0 {
				payload["option"] = opt
			}
			if _, hasText := payload["text"]; !hasText {
				if _, hasOpt := payload["option"]; !hasOpt {
					return `{"error":"answer requires text or option"}`, true
				}
			}
			base, _, errJSON := s.resolveHerdrBase(ctx, strArg(args, "computer"))
			if errJSON != "" {
				return errJSON, true
			}
			code, b, err := s.internalCall(ctx, http.MethodPost, base+"/answer", payload)
			return formatInternalResult(code, b, err)
		}
		if text == "" {
			return `{"error":"text is required"}`, true
		}
		base, _, errJSON := s.resolveHerdrBase(ctx, strArg(args, "computer"))
		if errJSON != "" {
			return errJSON, true
		}
		code, b, err := s.internalCall(ctx, http.MethodPost, base+"/task", map[string]any{"pane": pane, "text": text})
		return formatInternalResult(code, b, err)
	case "alma_threads_list":
		limit := intArg(args, "limit", 20)
		code, b, err := s.internalCall(ctx, http.MethodGet, "/api/threads?fields=list", nil)
		if err != nil || code >= 400 {
			return formatInternalResult(code, b, err)
		}
		var arr []any
		if json.Unmarshal(b, &arr) == nil && len(arr) > limit {
			arr = arr[:limit]
			b, _ = json.Marshal(arr)
		}
		return string(b), false
	case "alma_thread_read":
		tid := strArg(args, "thread_id")
		if tid == "" {
			return `{"error":"thread_id is required"}`, true
		}
		limit := intArg(args, "limit", 30)
		if limit > 100 {
			limit = 100
		}
		code, b, err := s.internalCall(ctx, http.MethodGet, "/api/threads/"+url.PathEscape(tid)+"/messages", nil)
		if err != nil || code >= 400 {
			return formatInternalResult(code, b, err)
		}
		var arr []any
		if json.Unmarshal(b, &arr) == nil {
			if len(arr) > limit {
				arr = arr[len(arr)-limit:]
			}
			if nb, merr := json.Marshal(arr); merr == nil {
				b = nb
			}
		}
		return string(b), false
	case "alma_boards_list":
		code, b, err := s.internalCall(ctx, http.MethodGet, "/api/boards", nil)
		return formatInternalResult(code, b, err)
	case "alma_board_create_card":
		bid := strArg(args, "board_id")
		title := strArg(args, "title")
		if bid == "" || title == "" {
			return `{"error":"board_id and title are required"}`, true
		}
		payload := map[string]any{"title": title}
		if d := strArg(args, "description"); d != "" {
			payload["description"] = d
		}
		code, b, err := s.internalCall(ctx, http.MethodPost, "/api/boards/"+url.PathEscape(bid)+"/cards", payload)
		return formatInternalResult(code, b, err)
	case "alma_board_get":
		bid := strArg(args, "board_id")
		if bid == "" {
			return `{"error":"board_id is required"}`, true
		}
		code, b, err := s.internalCall(ctx, http.MethodGet, "/api/boards/"+url.PathEscape(bid), nil)
		return formatInternalResult(code, b, err)
	case "alma_board_run_card":
		cid := strArg(args, "card_id")
		if cid == "" {
			return `{"error":"card_id is required"}`, true
		}
		msg := strArg(args, "message")
		if msg != "" {
			code, b, err := s.internalCall(ctx, http.MethodPost, "/api/boards/cards/"+url.PathEscape(cid)+"/send", map[string]any{"text": msg, "message": msg})
			return formatInternalResult(code, b, err)
		}
		code, b, err := s.internalCall(ctx, http.MethodPost, "/api/boards/cards/"+url.PathEscape(cid)+"/run", map[string]any{})
		return formatInternalResult(code, b, err)
	default:
		return fmt.Sprintf(`{"error":"unknown tool %q"}`, name), true
	}
}

func formatInternalResult(code int, b []byte, err error) (string, bool) {
	if err != nil {
		return fmt.Sprintf(`{"error":%q}`, err.Error()), true
	}
	txt := strings.TrimSpace(string(b))
	if txt == "" {
		txt = fmt.Sprintf(`{"status":%d}`, code)
	}
	return txt, code >= 400
}

var computerHexRE = regexp.MustCompile("^[a-f0-9]{16}$")

// resolveHerdrBase maps an optional computer argument (empty, "local", 16-hex
// ID, or case-insensitive label/substring) to the local or remote Herdr base path.
func (s *Service) resolveHerdrBase(ctx context.Context, raw string) (basePath string, resolvedID string, errJSON string) {
	c := strings.TrimSpace(raw)
	if c == "" || strings.EqualFold(c, "local") {
		return "/api/herdr", "local", ""
	}
	if computerHexRE.MatchString(strings.ToLower(c)) {
		id := strings.ToLower(c)
		return "/api/herdr/computers/" + id, id, ""
	}
	if strings.ContainsAny(c, "/\\?#") {
		return "", "", `{"error":"invalid remote computer identifier"}`
	}
	code, b, err := s.internalCall(ctx, http.MethodGet, "/api/herdr/computers", nil)
	if err != nil || code >= 400 {
		return "", "", `{"error":"unknown remote computer; call herdr_computers to list available IDs"}`
	}
	var parsed map[string]any
	if json.Unmarshal(b, &parsed) != nil {
		return "", "", `{"error":"unknown remote computer; call herdr_computers to list available IDs"}`
	}
	computers, _ := parsed["computers"].([]any)
	lowerC := strings.ToLower(c)
	var exact, partial []string
	seenExact := map[string]bool{}
	seenPart := map[string]bool{}
	for _, item := range computers {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id := strings.ToLower(strings.TrimSpace(firstNonEmptyStr(m, "id")))
		label := strings.TrimSpace(firstNonEmptyStr(m, "label"))
		if !computerHexRE.MatchString(id) {
			continue
		}
		if strings.EqualFold(label, c) || id == lowerC {
			if !seenExact[id] {
				seenExact[id] = true
				exact = append(exact, id)
			}
			continue
		}
		if label != "" && strings.Contains(strings.ToLower(label), lowerC) {
			if !seenPart[id] {
				seenPart[id] = true
				partial = append(partial, id)
			}
		}
	}
	matches := exact
	if len(matches) == 0 {
		matches = partial
	}
	if len(matches) == 0 {
		return "", "", `{"error":"unknown remote computer; call herdr_computers to list available IDs"}`
	}
	if len(matches) > 1 {
		return "", "", `{"error":"ambiguous remote computer label; pass the exact 16-hex computer ID from herdr_computers"}`
	}
	return "/api/herdr/computers/" + matches[0], matches[0], ""
}
