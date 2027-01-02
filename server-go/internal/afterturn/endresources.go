package afterturn

// finalizeTurn's end resources (server.ts finalizeTurn): with
// chat.endResources.enabled ?? true, the thread's workspace path, then
// end-resource-extractor.ts extractEndResources(message, workspacePath),
// and with any resource updateMessageMetadata(id, { endResources:
// mergeEndResources(current, resources) }) plus message_updated.
//
// Go hands the step to Node before anything is sent for a workspace path
// that is not absolute (path.resolve would read Node's cwd). On Windows
// (G304) the paths are path.win32's (winpaths.go).

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"
	"path"
	"runtime"
	"strconv"
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/toolgen"
)

// StepEndResources is finalizeTurn's end-resource extraction.
const StepEndResources = "endResources"

const (
	maxResources        = 8
	maxTextChars        = 2000
	maxToolHints        = 30
	maxBashCommandChars = 200
)

const endResourcesSystemPrompt = `You are an artifact extractor. Read an assistant's reply (and optional tool-call summary) and return ONLY the file paths that were produced for the user as **final deliverables** in this turn.

CRITICAL RULES:
1. Output absolute paths only. Resolve "~/..." against the home directory if obvious. If the workspace root is given and the assistant mentions a workspace-relative path (e.g. "src/foo.md"), you may join them.
2. Distinguish FINAL deliverables from INTERMEDIATES:
   - If the assistant wrote a script (e.g. helper.py, make_docx.js) AND used it to produce another file, only the produced file is the deliverable. Drop the script.
   - If the assistant wrote multiple final files (e.g. "I created A.md, B.md, C.md"), include all of them.
   - If the assistant only modified existing files as part of a code change request, those modified files ARE deliverables — include them.
   - Backups, exports, snapshots, dumps, and saved listings the assistant created for the user to keep or restore from (e.g. "备份清单在 X", "已导出到 Y", "saved a backup to Z") ARE final deliverables — include them even when the turn's main goal was an action (disabling something, cleanup, a migration) rather than producing a file. They are exactly what the user reaches for later.
3. Skip files the assistant only **read** or **referenced** (not produced/modified this turn).
4. Skip directories.
5. If the assistant produced nothing this turn (just answered a question, refused, asked a clarifying question), return an empty list.
6. Languages: the assistant message may be in any language (English / Chinese / Japanese / etc). Read it natively.
7. Do not invent paths. Every path you output should be either explicitly stated in the assistant's text or evident from the tool calls.
8. Maximum 8 paths. If more, pick the ones the assistant emphasizes as the deliverable.
9. For each resource, also write a "description": ONE short sentence (max ~12 words) telling the user what this file is / why they'd open it. Base it on the assistant's text, not guesses. Write it in the SAME language as the assistant's message. No trailing period needed. If you can't say anything beyond the filename, omit the field.

OUTPUT FORMAT (strict JSON):
{ "resources": [ { "path": "/absolute/path/to/file", "description": "..." }, ... ] }

If nothing qualifies, return: { "resources": [] }

EXAMPLES:

Assistant text: "I wrote a small Python script (` + "`/tmp/gen.py`" + `) and ran it to produce ` + "`/tmp/report.docx`" + `. The report is ready."
Tool calls:
- [write] /tmp/gen.py
- [bash] python /tmp/gen.py
→ { "resources": [ { "path": "/tmp/report.docx", "description": "The generated report, ready to review" } ] }

Assistant text: "改好了，已经把 src/foo.md、src/bar.md 都加上了 frontmatter。"
Tool calls:
- [edit] src/foo.md
- [edit] src/bar.md
Workspace root: /Users/me/proj
→ { "resources": [ { "path": "/Users/me/proj/src/foo.md", "description": "已添加 frontmatter" }, { "path": "/Users/me/proj/src/bar.md", "description": "已添加 frontmatter" } ] }

Assistant text: "搞定啦，你点名的这些都已禁用，19/19 全部成功。备份清单在 ` + "`/Users/me/.config/app/disable-backup-20260613.txt`" + `，建议重启一次。"
Tool calls:
- [bash] set -euo pipefail; backup="$HOME/.config/app/disable-backup-..."; cp ... "$backup"; launchctl disable ...
→ { "resources": [ { "path": "/Users/me/.config/app/disable-backup-20260613.txt", "description": "禁用项的备份清单，可据此恢复" } ] }

Assistant text: "Here's how the algorithm works..." (no tool calls, just explanation)
→ { "resources": [] }

Assistant text: "I'll need more info before I can do that."
→ { "resources": [] }`

func endResourcesPrompt(lastText, hints, workspaceLine string) string {
	return "Assistant message (last " + strconv.Itoa(maxTextChars) + " chars):\n\"\"\"\n" + lastText +
		"\n\"\"\"\n\nTool calls in this turn (max " + strconv.Itoa(maxToolHints) + "):\n" + hints + workspaceLine + "\n\nReturn strict JSON."
}

// errMergeNode: the stored endResources is a value mergeEndResources reads
// in a way Go does not reproduce; Node merges and writes.
var errMergeNode = errors.New("afterturn: Node merges the end resources")

// endResources is finalizeTurn's end-resource block for a Go turn.
func (s *Service) endResources(threadID, messageID string) {
	ctx, cancel := background(threadID)
	defer cancel()
	db := s.DB()
	if db == nil {
		s.toNode(ctx, StepEndResources, threadID, messageID, "no database")
		return
	}
	on, err := settingEnabled(db, "chat", "endResources")
	if err != nil {
		s.toNode(ctx, StepEndResources, threadID, messageID, "settings")
		return
	}
	if !on {
		return
	}
	msg, err := readMessage(ctx, db, messageID)
	if err != nil {
		s.toNode(ctx, StepEndResources, threadID, messageID, "message")
		return
	}
	if msg == nil {
		return
	}
	ws, err := threadWorkspacePath(ctx, db, threadID)
	if err != nil {
		s.toNode(ctx, StepEndResources, threadID, messageID, "workspace")
		return
	}
	resources, err := s.extractEndResources(ctx, msg, ws)
	if errors.Is(err, errNode) {
		s.toNode(ctx, StepEndResources, threadID, messageID, "unported")
		return
	}
	if err != nil {
		log.Printf("[EndResources] Background extraction failed: %v", err)
		return
	}
	if len(resources) == 0 {
		return
	}
	written, err := s.WriteWith(ctx, messageID, func(current any) (*jsonx.Object, error) {
		merged, ok := mergeEndResources(current, resources)
		if !ok {
			return nil, errMergeNode
		}
		patch := jsonx.NewObject()
		patch.Set("endResources", merged)
		return patch, nil
	})
	if err != nil {
		// Node reads the stored list and merges (after-turn-write).
		incoming := make([]any, len(resources))
		for i, r := range resources {
			incoming[i] = r
		}
		body := jsonx.NewObject()
		body.Set("op", "after-turn-write")
		body.Set("threadId", threadID)
		body.Set("messageId", messageID)
		body.Set("mergeEndResources", incoming)
		out, nerr := s.Node(ctx, body)
		if nerr != nil {
			log.Printf("[after-turn] message %s: Node's write failed: %v", messageID, nerr)
			return
		}
		log.Printf("[after-turn] message %s: written by Node", messageID)
		written = out != nil && out.Val("written") == true
	}
	if written {
		log.Printf("[EndResources] Stored %d resource(s) for message %s", len(resources), messageID)
	}
}

// threadWorkspacePath is finalizeTurn's resourceWorkspacePath: the
// artifact workspace's path when artifacts are on, else the thread
// workspace's; "" for none (Node's null and "" read alike).
func threadWorkspacePath(ctx context.Context, db *sql.DB, threadID string) (string, error) {
	var enable any
	var artifactWS, ws sql.NullString
	err := db.QueryRowContext(ctx, `SELECT "enable_artifacts", "artifact_workspace_id", "workspace_id" FROM "chat_threads" WHERE "id" = ? LIMIT 1`, threadID).
		Scan(&enable, &artifactWS, &ws)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", errNode
	}
	// drizzle's boolean column: Number(value) === 1.
	artifacts := false
	switch v := enable.(type) {
	case nil:
	case int64:
		artifacts = v == 1
	case float64:
		artifacts = v == 1
	default:
		return "", errNode
	}
	id := ""
	if artifacts && artifactWS.Valid && artifactWS.String != "" {
		id = artifactWS.String
	} else if ws.Valid && ws.String != "" {
		id = ws.String
	}
	if id == "" {
		return "", nil
	}
	var p sql.NullString
	err = db.QueryRowContext(ctx, `SELECT "path" FROM "workspaces" WHERE "id" = ? LIMIT 1`, id).Scan(&p)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil || loneSurrogateText(p.String) {
		return "", errNode
	}
	return p.String, nil
}

// loneSurrogateText: the Go driver hands a lone surrogate over as U+FFFD
// bytes we cannot tell apart; a stored replacement character defers.
func loneSurrogateText(s string) bool { return strings.ContainsRune(s, '�') }

type toolHint struct{ kind, detail string }

// collectToolHints is end-resource-extractor.ts collectToolHints.
func collectToolHints(parts []any) ([]toolHint, error) {
	var hints []toolHint
	for _, part := range parts {
		if len(hints) >= maxToolHints {
			break
		}
		po, ok := jsonx.AsObject(part)
		if !ok {
			return nil, errNode
		}
		state := po.Val("state")
		if state != "output-available" && state != "done" {
			continue
		}
		input, _ := jsonx.AsObject(po.Val("input"))
		field := func(k string) (string, bool) {
			if input == nil {
				return "", false
			}
			v, ok := input.Val(k).(string)
			return v, ok
		}
		switch po.Val("type") {
		case "tool-Write":
			if p, ok := field("file_path"); ok {
				hints = append(hints, toolHint{"write", p})
			}
		case "tool-Edit":
			if p, ok := field("file_path"); ok {
				hints = append(hints, toolHint{"edit", p})
			}
		case "tool-Bash":
			if cmd, ok := field("command"); ok {
				units := u16(cmd)
				if len(units) > maxBashCommandChars {
					head := units[:maxBashCommandChars]
					if last := head[len(head)-1]; last >= 0xd800 && last < 0xdc00 {
						return nil, errNode // the slice splits a surrogate pair
					}
					cmd = u16string(head) + "…"
				}
				hints = append(hints, toolHint{"bash", cmd})
			}
		}
	}
	return hints, nil
}

// extractEndResources is end-resource-extractor.ts extractEndResources.
func (s *Service) extractEndResources(ctx context.Context, msg *jsonx.Object, workspacePath string) ([]*jsonx.Object, error) {
	if msg.Val("role") != "assistant" {
		return nil, nil
	}
	// message.parts ?? []: a present non-array throws in filter.
	var parts []any
	switch p := msg.Val("parts").(type) {
	case nil:
	case []any:
		parts = p
	default:
		return nil, errNode
	}
	text, err := messageText(msg)
	if err != nil {
		return nil, err
	}
	if len(u16(jsonx.TrimJS(text))) < 20 {
		return nil, nil
	}
	hints, err := collectToolHints(parts)
	if err != nil {
		return nil, err
	}
	win := runtime.GOOS == "windows"
	if win {
		if !winEndResourcesOK(workspacePath) {
			return nil, errNode
		}
	} else if workspacePath != "" && !strings.HasPrefix(workspacePath, "/") {
		return nil, errNode
	}
	pid, mid, ok, err := s.toolModel(ctx, s.DB(), toolModelSkips{
		"[EndResources] No tool model configured, skipping",
		"[EndResources] Invalid tool model string, skipping",
		"[EndResources] Tool model provider unavailable, skipping",
	})
	if err != nil || !ok {
		return nil, err
	}
	lastText, ok := u16tail(u16(text), maxTextChars)
	if !ok {
		return nil, errNode
	}
	hintsBlock := "(no file-touching tool calls in this turn)"
	if len(hints) > 0 {
		lines := make([]string, len(hints))
		for i, h := range hints {
			lines[i] = "- [" + h.kind + "] " + h.detail
		}
		hintsBlock = strings.Join(lines, "\n")
	}
	workspaceLine := ""
	if workspacePath != "" {
		workspaceLine = "\nWorkspace root (use to resolve relative paths): " + workspacePath
	}
	out, ok, err := s.Gen.Text(ctx, pid, mid, endResourcesSystemPrompt, endResourcesPrompt(lastText, hintsBlock, workspaceLine), afterTurnUsage)
	if err != nil {
		if errors.Is(err, toolgen.ErrNode) {
			return nil, errNode
		}
		log.Printf("[EndResources] Tool-model call failed: %v", err)
		return nil, nil
	}
	if !ok {
		return nil, errNode
	}
	rawText := jsonx.TrimJS(out)
	src := rawText
	if i := strings.IndexByte(rawText, '{'); i >= 0 {
		if j := strings.LastIndexByte(rawText, '}'); j > i {
			src = rawText[i : j+1]
		}
	}
	parsed, err := jsonx.Parse([]byte(src))
	if err != nil {
		head, _ := u16head(rawText, 200)
		log.Printf("[EndResources] Failed to parse tool model response: %s", head)
		return nil, nil
	}
	var candidates []any
	if o, ok := jsonx.AsObject(parsed); ok {
		candidates, _ = o.Val("resources").([]any)
	}
	home, _ := os.UserHomeDir()
	seen := map[string]bool{}
	var validated []*jsonx.Object
	for _, c := range candidates {
		if len(validated) >= maxResources {
			break
		}
		co, ok := jsonx.AsObject(c)
		if !ok {
			continue
		}
		p, ok := co.Val("path").(string)
		if !ok {
			continue
		}
		p = jsonx.TrimJS(p)
		if p == "" {
			continue
		}
		if win {
			if p, ok = winResolveCandidate(p, home, workspacePath); !ok {
				log.Printf("[EndResources] Skipping a path on another drive's cwd: %s", co.Val("path"))
				continue
			}
		} else {
			p = expandHome(p, home)
			if !probablyAbsolute(p) && workspacePath != "" {
				p = resolvePath(workspacePath, p)
			}
		}
		if !probablyAbsolute(p) {
			continue
		}
		if !fileExists(p) {
			log.Printf("[EndResources] Skipping non-existent path: %s", p)
			continue
		}
		if seen[p] {
			continue
		}
		seen[p] = true
		r := jsonx.NewObject()
		r.Set("type", "file")
		r.Set("path", p)
		if t, ok := co.Val("title").(string); ok && jsonx.TrimJS(t) != "" {
			r.Set("title", jsonx.TrimJS(t))
		}
		if d, ok := co.Val("description").(string); ok && jsonx.TrimJS(d) != "" {
			r.Set("description", jsonx.TrimJS(d))
		}
		validated = append(validated, r)
	}
	if len(validated) > 0 {
		log.Printf("[EndResources] Extracted %d resource(s)", len(validated))
	}
	return validated, nil
}

// expandHome is end-resource-extractor.ts expandHome: path.join(homedir,
// p.slice(1)) for "~" and "~/...".
func expandHome(p, home string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		return posixJoin(home, p[1:])
	}
	return p
}

// posixJoin is path.posix.join of two segments: empty ones are dropped,
// the result normalized, a trailing slash kept.
func posixJoin(a, b string) string {
	joined := a
	switch {
	case a == "":
		joined = b
	case b != "":
		joined = a + "/" + b
	}
	return posixNormalize(joined)
}

// posixNormalize is path.posix.normalize.
func posixNormalize(p string) string {
	if p == "" {
		return "."
	}
	n := path.Clean(p)
	if strings.HasSuffix(p, "/") && n != "/" {
		n += "/"
	}
	return n
}

// resolvePath is path.posix.resolve(base, p) for an absolute base and a
// relative p: normalized, no trailing slash.
func resolvePath(base, p string) string { return path.Clean(base + "/" + p) }

// probablyAbsolute is isProbablyAbsolute.
func probablyAbsolute(p string) bool {
	if p == "" {
		return false
	}
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~/") || p == "~" {
		return true
	}
	return len(p) >= 3 && (p[0] >= 'A' && p[0] <= 'Z' || p[0] >= 'a' && p[0] <= 'z') && p[1] == ':' && (p[2] == '/' || p[2] == '\\')
}

// fileExists is fs.access(p) (F_OK).
func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// mergeEndResources is threadFileDelivery.ts mergeEndResources(current
// ?.endResources, incoming); ok is false for a stored value Go does not
// read the way Node does (null, a non-array, an entry that is not a plain
// resource).
func mergeEndResources(current any, incoming []*jsonx.Object) ([]any, bool) {
	var existing []any
	if o, ok := jsonx.AsObject(current); ok {
		v, has := o.Get("endResources")
		switch x := v.(type) {
		case []any:
			existing = x
		case nil:
			if has {
				return nil, false // [...null] throws
			}
		default:
			return nil, false
		}
	}
	all := append(append([]any{}, existing...), func() []any {
		out := make([]any, len(incoming))
		for i, r := range incoming {
			out[i] = r
		}
		return out
	}()...)
	seen := map[string]bool{}
	merged := []any{}
	for _, r := range all {
		ro, ok := jsonx.AsObject(r)
		if !ok {
			return nil, false
		}
		typ, ok := templateString(ro, "type")
		if !ok {
			return nil, false
		}
		field := "target"
		if v, _ := ro.Get("type"); v == "file" {
			field = "path"
		}
		target, ok := templateString(ro, field)
		if !ok {
			return nil, false
		}
		key := typ + ":" + target
		if seen[key] {
			continue
		}
		seen[key] = true
		merged = append(merged, r)
	}
	return merged, true
}

// templateString is `${o[k]}` for a string, a missing key or null.
func templateString(o *jsonx.Object, k string) (string, bool) {
	v, has := o.Get(k)
	switch x := v.(type) {
	case string:
		return x, true
	case nil:
		if has {
			return "null", true
		}
		return "undefined", true
	}
	return "", false
}
