// Package promptopt is POST /api/prompt/optimize in Go: server.ts
// optimizePrompt over electron/prompt-optimize.ts. Rewrites a composer
// draft prompt using the tool model (falling back to the request's model,
// thread model, default model, or first available chat model) with minimal
// thinking effort (respecting settings.toolModel.thinking).
package promptopt

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/yetone/alma/server-go/internal/embeddings"
	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lazyre"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/toolgen"
	"github.com/yetone/alma/server-go/internal/toolmodel"
)

// Group is the route group's kill-switch name.
const Group = "prompt"

// MaxChars is PROMPT_OPTIMIZE_MAX_CHARS (UTF-16 code units, matching JS String.length).
const MaxChars = 24_000

const (
	// Context bounds (kept compact so background disambiguation never bloats latency/tokens).
	maxContextTurns      = 4
	maxContextFetchRows  = 16
	maxContextTurnChars  = 450
	maxContextTotalChars = 1600
	maxAttachments       = 12
	maxAttachmentChars   = 160
	maxMetaFieldChars    = 120
	noModelMessage       = "No model configured. Please configure a model in settings."
	timeoutMessage       = "The operation was aborted due to timeout"
)

// optimizeTimeout is PROMPT_OPTIMIZE_TIMEOUT_MS (a test seam).
var optimizeTimeout = 45 * time.Second

// Mode is the composer target mode ('chat' or 'herdr').
type Mode string

const (
	ModeChat  Mode = "chat"
	ModeHerdr Mode = "herdr"
)

const baseInstructions = `You are a prompt optimizer. Rewrite the user's draft prompt so an AI assistant can execute it accurately with minimal ambiguity, while faithfully preserving the user's original intent, scope, and constraints.

Rules:
- Always output in the EXACT SAME LANGUAGE and register as the user's draft (Chinese in → Chinese out, English in → English out; preserve natural mixed-language phrasing).
- Match the user's tone and brevity: keep short, casual, or conversational drafts crisp and direct. NEVER pad with corporate or assistant filler, throat-clearing, or fake politeness (e.g., "please keep this carefully in mind as you work on it", "make sure to thoroughly consider").
- For complex or multi-part engineering, research, or analysis drafts, organize cleanly (e.g., goal, key constraints, expected deliverable, verification) ONLY when it improves clarity — NEVER invent unstated requirements, add speculative scope, or drop any user constraint.
- Preserve ALL special tokens, chips, references, commands, code, and literals VERBATIM — never alter, translate, drop, or escape:
  - Alma skill chips: <skill-name>
  - Alma inline reference tokens: @[label](alma://...)
  - Mentions and skills: @file, @path, @agent, $skill
  - Slash commands: /command and their arguments
  - File paths, URLs, code blocks, inline code, CLI flags, numbers, error messages, and symbol names
- When background context blocks (<conversation_context>, <attachments>, <workspace_context>) are provided alongside <draft_prompt>, use them ONLY to resolve ambiguous references/pronouns and match conversation tone. Rewrite ONLY the draft inside <draft_prompt> — NEVER answer or continue the conversation, and NEVER parrot background context that is already clear.
- Do NOT answer, fulfill, or converse with the prompt — only rewrite the prompt itself.
- Output ONLY the optimized prompt text — no preamble ("Sure, here is..."), no meta-commentary, no XML wrapper tags (<draft_prompt>, etc.), no added wrapping quotes, and no outer markdown code fence unless the original draft itself starts with one.`

const herdrSuffix = `
- Target context: this prompt will be sent to a coding agent working in a repository workspace; keep instructions direct, concrete, and engineering-focused.`

// Instructions returns the system instructions for mode (matches promptOptimizeInstructions).
func Instructions(mode Mode) string {
	if mode == ModeHerdr {
		return baseInstructions + herdrSuffix
	}
	return baseInstructions
}

// Input is the validated request payload.
type Input struct {
	Prompt      string
	Model       string
	ThreadID    string
	Mode        Mode
	Attachments []string
	Workspace   string
	Agent       string
	Stream      bool
}

// Turn is one compact user/assistant text turn extracted from a thread for disambiguation.
type Turn struct {
	Role string
	Text string
}

// loneSurrogate matches \uD8xx–\uDFxx escapes that Go strings cannot faithfully carry like JS.
var loneSurrogate = lazyre.New(`\\u[dD][89a-fA-F]`)

func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

func clipRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	rs := []rune(s)
	if len(rs) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	return strings.TrimSpace(string(rs[:maxRunes-1])) + "…"
}

func cleanSingleLine(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(jsonx.TrimJS(s)), " ")
	if s == "" {
		return ""
	}
	return clipRunes(s, maxRunes)
}

// ParseInput mirrors promptOptimizeInput over a JSON object body.
// ok is false only when capping at MaxChars would split a UTF-16 surrogate pair.
func ParseInput(body *jsonx.Object) (Input, bool) {
	if body == nil {
		return Input{}, true
	}
	rawPrompt, isStr := body.Val("prompt").(string)
	if !isStr {
		return Input{}, true
	}
	trimmed := jsonx.TrimJS(rawPrompt)
	if trimmed == "" {
		return Input{}, true
	}
	if utf16Len(trimmed) > MaxChars {
		u := utf16.Encode([]rune(trimmed))
		if c := u[MaxChars-1]; c >= 0xD800 && c < 0xDC00 {
			return Input{}, false
		}
		trimmed = string(utf16.Decode(u[:MaxChars]))
	}
	in := Input{Prompt: trimmed, Mode: ModeChat}
	if m, ok := body.Val("model").(string); ok {
		in.Model = jsonx.TrimJS(m)
	}
	if tid, ok := body.Val("threadId").(string); ok {
		in.ThreadID = jsonx.TrimJS(tid)
	}
	if mode, ok := body.Val("mode").(string); ok && mode == string(ModeHerdr) {
		in.Mode = ModeHerdr
	}
	if atts, ok := body.Val("attachments").([]any); ok && len(atts) > 0 {
		parsed := make([]string, 0, min(len(atts), maxAttachments))
		for _, item := range atts {
			s, isS := item.(string)
			if !isS {
				continue
			}
			cleaned := cleanSingleLine(s, maxAttachmentChars)
			if cleaned == "" {
				continue
			}
			parsed = append(parsed, cleaned)
			if len(parsed) >= maxAttachments {
				break
			}
		}
		if len(parsed) > 0 {
			in.Attachments = parsed
		}
	}
	if ws, ok := body.Val("workspace").(string); ok {
		in.Workspace = cleanSingleLine(ws, maxMetaFieldChars)
	}
	if ag, ok := body.Val("agent").(string); ok {
		in.Agent = cleanSingleLine(ag, maxMetaFieldChars)
	}
	if st, ok := body.Val("stream").(bool); ok {
		in.Stream = st
	}
	return in, true
}

var (
	outerFenceOpen         = lazyre.New("(?i)^```(?:markdown|md|text|txt|prompt)?[ \t]*\r?\n")
	outerFenceClose        = lazyre.New("\r?\n```[ \t]*$")
	innerFenceLine         = lazyre.New("(?:^|\r?\n)```")
	hiddenCtxBlocks        = lazyre.New(`(?is)<appshot\b[^>]*>.*?</appshot>|<picked-element\b[^>]*>.*?</picked-element>|<system-reminder\b[^>]*>.*?</system-reminder>`)
	reasoningTagToken      = lazyre.New(`(?i)<(/?)(?:think|thought|reasoning)\b[^>]*>`)
	dataURLPattern         = lazyre.New("(?i)\\bdata:[a-z0-9.+/-]*(?:;[a-z0-9.=_-]+)*,[^\\s<>)\"'`]+")
	privateKeyBlock        = lazyre.New(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	inlineSecretPattern    = lazyre.New(`\b(?:sk-(?:proj-|ant-)?[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|AKIA[0-9A-Z]{16})\b|(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{20,}`)
	closingConversationCtx = lazyre.New(`(?i)</conversation_context>`)
	closingAttachments     = lazyre.New(`(?i)</attachments>`)
	closingWorkspaceCtx    = lazyre.New(`(?i)</workspace_context>`)
	multiBlankLines        = lazyre.New(`\n{3,}`)
	quotePairs             = [][2]string{{`"`, `"`}, {"“", "”"}, {"「", "」"}, {"'", "'"}}
	promptWrapTags         = []string{"draft_prompt", "optimized_prompt"}
)

func unwrapOuterPromptTag(text, origTrimmed string) string {
	lower := strings.ToLower(text)
	origLower := strings.ToLower(origTrimmed)
	for _, tag := range promptWrapTags {
		openTag := "<" + tag + ">"
		closeTag := "</" + tag + ">"
		if strings.HasPrefix(lower, openTag) && strings.HasSuffix(lower, closeTag) && !strings.HasPrefix(origLower, openTag) {
			inner := text[len(openTag) : len(text)-len(closeTag)]
			if !strings.Contains(strings.ToLower(inner), closeTag) {
				return jsonx.TrimJS(inner)
			}
		}
	}
	return text
}

// sanitizeContextTag breaks any closing wrapper tag inside untrusted background
// context so it cannot prematurely close its own delimiter block. Uses regex
// matching so multi-byte Unicode case folding (e.g. Ⱥ -> ⱥ) cannot corrupt
// offsets or panic.
func sanitizeContextTag(s, tag string) string {
	repl := "</ " + tag + ">"
	switch tag {
	case "conversation_context":
		return closingConversationCtx.ReplaceAllString(s, repl)
	case "attachments":
		return closingAttachments.ReplaceAllString(s, repl)
	case "workspace_context":
		return closingWorkspaceCtx.ReplaceAllString(s, repl)
	default:
		return s
	}
}

// isStandaloneAttachmentPath mirrors desktop-native's mzAttachedPath (mz_user.go)
// plus ~/ paths so standalone non-image file path parts (including paths with
// spaces, Windows forward-slash paths, and UNC paths) never leak into context.
func isStandaloneAttachmentPath(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" || strings.ContainsAny(t, "\n\r\t<>\"*?|`") || strings.Contains(t, "://") {
		return false
	}
	var rest string
	switch {
	case strings.HasPrefix(t, `\\`): // UNC
		rest = t[2:]
	case strings.HasPrefix(t, "~/"):
		rest = t[2:]
	case strings.HasPrefix(t, "/"):
		rest = t[1:]
	case len(t) > 3 && (t[0]|0x20) >= 'a' && (t[0]|0x20) <= 'z' && t[1] == ':' && (t[2] == '\\' || t[2] == '/'):
		rest = t[3:]
	default:
		return false
	}
	if !strings.ContainsAny(rest, `/\`) || strings.HasSuffix(t, "/") || strings.HasSuffix(t, `\`) {
		return false
	}
	lastSep := strings.LastIndexAny(t, `/\`)
	if lastSep < 0 || lastSep == len(t)-1 {
		return false
	}
	name := t[lastSep+1:]
	if name == "" || strings.TrimSpace(name) != name {
		return false
	}
	if strings.Contains(t, " ") {
		dot := strings.LastIndexByte(name, '.')
		if dot <= 0 || dot == len(name)-1 || strings.Contains(name[dot:], " ") {
			return false
		}
	}
	return true
}

// stripReasoningTags removes <think>/<thought>/<reasoning> blocks including
// arbitrarily nested or unclosed blocks and stray closing tags.
func stripReasoningTags(s string) string {
	locs := reasoningTagToken.FindAllStringSubmatchIndex(s, -1)
	if len(locs) == 0 {
		return s
	}
	var out strings.Builder
	depth := 0
	last := 0
	for _, m := range locs {
		start, end := m[0], m[1]
		isClose := m[3] > m[2]
		if depth == 0 && start > last {
			out.WriteString(s[last:start])
		}
		if isClose {
			if depth > 0 {
				depth--
			}
		} else {
			depth++
		}
		last = end
	}
	if depth == 0 && last < len(s) {
		out.WriteString(s[last:])
	}
	return out.String()
}

// cleanTurnText strips hidden internal blocks, inline reasoning tags, data URLs,
// and credential literals before injecting conversation context.
func cleanTurnText(raw string) string {
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	s = hiddenCtxBlocks.ReplaceAllString(s, "")
	s = stripReasoningTags(s)
	s = privateKeyBlock.ReplaceAllString(s, "[REDACTED]")
	s = dataURLPattern.ReplaceAllString(s, "[data-url]")
	s = inlineSecretPattern.ReplaceAllString(s, "[REDACTED]")
	s = multiBlankLines.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

// FormatConversationContext formats up to the last 4 turns within the ~1,600-char
// budget, prioritizing the most recent turns.
func FormatConversationContext(turns []Turn) string {
	if len(turns) == 0 {
		return ""
	}
	var filtered []Turn
	for _, t := range turns {
		if t.Role != "user" && t.Role != "assistant" {
			continue
		}
		txt := cleanTurnText(t.Text)
		if txt == "" {
			continue
		}
		filtered = append(filtered, Turn{Role: t.Role, Text: txt})
	}
	if len(filtered) == 0 {
		return ""
	}
	if len(filtered) > maxContextTurns {
		filtered = filtered[len(filtered)-maxContextTurns:]
	}

	// Build from newest backward so recent turns are never starved by an older long turn.
	lines := make([]string, 0, len(filtered))
	used := 0
	for i := len(filtered) - 1; i >= 0; i-- {
		prefix := "User: "
		if filtered[i].Role == "assistant" {
			prefix = "Assistant: "
		}
		sepLen := 0
		if len(lines) > 0 {
			sepLen = 1
		}
		prefixLen := len([]rune(prefix))
		remaining := maxContextTotalChars - used - sepLen - prefixLen
		if remaining < 24 {
			break
		}
		capRunes := min(maxContextTurnChars, remaining)
		body := clipRunes(filtered[i].Text, capRunes)
		line := prefix + body
		lines = append(lines, line)
		used += sepLen + len([]rune(line))
	}
	if len(lines) == 0 {
		return ""
	}
	// Restore chronological order.
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	return sanitizeContextTag(strings.Join(lines, "\n"), "conversation_context")
}

// BuildUserMessage constructs the user message for the optimizer LLM. When no
// background context is present it returns in.Prompt verbatim.
func BuildUserMessage(in Input, recentTurns []Turn) string {
	var sections []string

	if conv := FormatConversationContext(recentTurns); conv != "" {
		sections = append(sections, "<conversation_context>\n"+conv+"\n</conversation_context>")
	}
	if len(in.Attachments) > 0 {
		var b strings.Builder
		b.WriteString("<attachments>\n")
		for i, att := range in.Attachments {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString("- ")
			b.WriteString(sanitizeContextTag(att, "attachments"))
		}
		b.WriteString("\n</attachments>")
		sections = append(sections, b.String())
	}
	if in.Workspace != "" || in.Agent != "" {
		var wsLines []string
		if in.Workspace != "" {
			wsLines = append(wsLines, "Workspace: "+sanitizeContextTag(in.Workspace, "workspace_context"))
		}
		if in.Agent != "" {
			wsLines = append(wsLines, "Agent: "+sanitizeContextTag(in.Agent, "workspace_context"))
		}
		sections = append(sections, "<workspace_context>\n"+strings.Join(wsLines, "\n")+"\n</workspace_context>")
	}

	if len(sections) == 0 {
		return in.Prompt
	}

	var out strings.Builder
	out.WriteString("Background context (use ONLY to disambiguate references/pronouns and match tone — do NOT answer, continue, or repeat this context):\n\n")
	for _, sec := range sections {
		out.WriteString(sec)
		out.WriteString("\n\n")
	}
	out.WriteString("<draft_prompt>\n")
	out.WriteString(in.Prompt)
	out.WriteString("\n</draft_prompt>")
	return out.String()
}

// extractTurnFromJSON extracts a user/assistant text turn from a stored chat_messages.message JSON blob.
// Thinking/reasoning and tool-call parts are intentionally ignored.
func extractTurnFromJSON(msgRaw string, metaRaw sql.NullString) (Turn, bool) {
	if metaRaw.Valid && metaRaw.String != "" {
		if mv, err := jsonx.Parse([]byte(metaRaw.String)); err == nil {
			if mo, ok := jsonx.AsObject(mv); ok && mo != nil && jsonx.Truthy(mo.Val("personalDuplicateOf")) {
				return Turn{}, false
			}
		}
	}
	v, err := jsonx.Parse([]byte(msgRaw))
	if err != nil {
		return Turn{}, false
	}
	o, ok := jsonx.AsObject(v)
	if !ok || o == nil {
		return Turn{}, false
	}
	role, _ := o.Val("role").(string)
	if role != "user" && role != "assistant" {
		return Turn{}, false
	}
	var text string
	if parts, ok := o.Val("parts").([]any); ok && len(parts) > 0 {
		var xs []string
		for _, p := range parts {
			po, _ := jsonx.AsObject(p)
			if po == nil || po.Val("type") != "text" {
				continue
			}
			if s, ok := po.Val("text").(string); ok && strings.TrimSpace(s) != "" && !isStandaloneAttachmentPath(s) {
				xs = append(xs, s)
			}
		}
		text = strings.Join(xs, "\n")
	} else if c, ok := o.Val("content").(string); ok && !isStandaloneAttachmentPath(c) {
		text = c
	}
	text = cleanTurnText(text)
	if text == "" {
		return Turn{}, false
	}
	return Turn{Role: role, Text: text}, true
}

// loadRecentTurns fetches up to the last maxContextTurns user/assistant text
// turns on the thread's active path. Any DB error or missing table is skipped
// gracefully so optimization never fails due to optional context lookup.
func loadRecentTurns(ctx context.Context, db *sql.DB, threadID string) []Turn {
	if db == nil || threadID == "" {
		return nil
	}

	var activeIDs []string
	var hasActivePath bool
	var threadMeta sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT "metadata" FROM "chat_threads" WHERE "id" = ? LIMIT 1`, threadID).Scan(&threadMeta); err != nil {
		// Thread does not exist or DB error: fail closed (never scan unscoped rows).
		return nil
	}
	if threadMeta.Valid && strings.TrimSpace(threadMeta.String) != "" {
		v, perr := jsonx.Parse([]byte(threadMeta.String))
		if perr != nil {
			return nil
		}
		mo, ok := jsonx.AsObject(v)
		if !ok || mo == nil {
			return nil
		}
		if rawVal, exists := mo.Get("activePath"); exists {
			rawPath, isArr := rawVal.([]any)
			if !isArr {
				return nil
			}
			hasActivePath = true
			for _, item := range rawPath {
				if id, isStr := item.(string); isStr && id != "" {
					activeIDs = append(activeIDs, id)
				}
			}
		}
	}

	if hasActivePath {
		if len(activeIDs) == 0 {
			return nil
		}
		if len(activeIDs) > maxContextFetchRows {
			activeIDs = activeIDs[len(activeIDs)-maxContextFetchRows:]
		}
		placeholders := strings.Repeat("?,", len(activeIDs))
		placeholders = placeholders[:len(placeholders)-1]
		args := make([]any, 0, len(activeIDs)+1)
		args = append(args, threadID)
		for _, id := range activeIDs {
			args = append(args, id)
		}
		query := fmt.Sprintf(
			`SELECT "id", "message", "metadata" FROM "chat_messages" WHERE "thread_id" = ? AND ("parent_tool_call_id" IS NULL OR "parent_tool_call_id" = '') AND "id" IN (%s)`,
			placeholders,
		)
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil
		}
		defer rows.Close()
		byID := make(map[string]Turn, len(activeIDs))
		for rows.Next() {
			var id, msgRaw string
			var metaRaw sql.NullString
			if rows.Scan(&id, &msgRaw, &metaRaw) != nil {
				continue
			}
			if turn, ok := extractTurnFromJSON(msgRaw, metaRaw); ok {
				byID[id] = turn
			}
		}
		turns := make([]Turn, 0, len(byID))
		for _, id := range activeIDs {
			if turn, ok := byID[id]; ok {
				turns = append(turns, turn)
			}
		}
		if len(turns) > maxContextTurns {
			turns = turns[len(turns)-maxContextTurns:]
		}
		return turns
	}

	// Fallback when chat_threads has no activePath (e.g., legacy or lightweight threads).
	rows, err := db.QueryContext(ctx, `
		SELECT "message", "metadata" FROM "chat_messages"
		WHERE "thread_id" = ? AND ("parent_tool_call_id" IS NULL OR "parent_tool_call_id" = '')
		ORDER BY "timestamp" DESC, rowid DESC LIMIT ?`, threadID, maxContextFetchRows)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var rev []Turn
	for rows.Next() {
		var msgRaw string
		var metaRaw sql.NullString
		if rows.Scan(&msgRaw, &metaRaw) != nil {
			continue
		}
		if turn, ok := extractTurnFromJSON(msgRaw, metaRaw); ok {
			rev = append(rev, turn)
			if len(rev) >= maxContextTurns {
				break
			}
		}
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

// Output mirrors promptOptimizeOutput: unwraps an outer wrapper fence,
// accidental XML prompt wrapper tag, or quote pair only when the original did
// not use it and unwrapping cannot corrupt inner blocks.
func Output(answer, original string) string {
	text := jsonx.TrimJS(answer)
	origTrimmed := jsonx.TrimJS(original)

	if !strings.HasPrefix(origTrimmed, "```") {
		openLoc := outerFenceOpen.FindStringIndex(text)
		closeLoc := outerFenceClose.FindStringIndex(text)
		if openLoc != nil && closeLoc != nil && openLoc[1] <= closeLoc[0] {
			inner := text[openLoc[1]:closeLoc[0]]
			if !innerFenceLine.MatchString(inner) {
				text = jsonx.TrimJS(inner)
			}
		}
	}

	text = unwrapOuterPromptTag(text, origTrimmed)

	for _, p := range quotePairs {
		if utf16Len(text) >= 2 && strings.HasPrefix(text, p[0]) && strings.HasSuffix(text, p[1]) && !strings.HasPrefix(origTrimmed, p[0]) {
			inner := text[len(p[0]) : len(text)-len(p[1])]
			if !strings.Contains(inner, p[1]) {
				text = jsonx.TrimJS(inner)
			}
		}
	}

	if text == "" {
		return original
	}
	return text
}

// Service answers POST /api/prompt/optimize.
type Service struct {
	DB            func() *sql.DB
	Gen           *toolgen.Service
	FallbackModel func(ctx context.Context, threadID, preferred string) (model string, deferWhy string)
}

// Register adds POST /api/prompt/optimize.
func (s *Service) Register(r *router.Registry) {
	r.Handle(http.MethodPost, "/api/prompt/optimize", Group, true, s.optimize)
}

func (s *Service) resolveModel(ctx context.Context, db *sql.DB, in Input) (providerID, modelID string, deferNode bool) {
	tried := map[string]bool{}
	tryCandidate := func(raw string) (string, string, bool, bool) {
		cand := jsonx.TrimJS(raw)
		if cand == "" || tried[cand] {
			return "", "", false, false
		}
		tried[cand] = true
		pid, mid, ok := embeddings.ParseModelString(cand)
		if !ok {
			return "", "", false, false
		}
		m, err := s.Gen.Model(ctx, pid, mid, toolgen.Usage{Off: true})
		if err != nil {
			// Provider type handled in Node (e.g. plugin provider or ACP).
			return "", "", false, true
		}
		if m == nil {
			return "", "", false, false
		}
		return pid, mid, true, false
	}

	// 1. Effective tool model (configured or auto-detected).
	res, err := toolmodel.Resolve(db, false)
	if err != nil {
		return "", "", true
	}
	if tm := res.Val("model"); jsonx.Truthy(tm) {
		str, isStr := tm.(string)
		if !isStr {
			return "", "", true
		}
		if pid, mid, ok, deferIt := tryCandidate(str); deferIt {
			return "", "", true
		} else if ok {
			return pid, mid, false
		}
	}

	// 2. Request's explicit model.
	if in.Model != "" {
		if pid, mid, ok, deferIt := tryCandidate(in.Model); deferIt {
			return "", "", true
		} else if ok {
			return pid, mid, false
		}
	}

	// 3. Automated turn fallback chain (preferred / thread model / defaultModel / recent / first enabled).
	if s.FallbackModel != nil {
		fb, why := s.FallbackModel(ctx, in.ThreadID, in.Model)
		if why != "" {
			return "", "", true
		}
		if fb != "" {
			if pid, mid, ok, deferIt := tryCandidate(fb); deferIt {
				return "", "", true
			} else if ok {
				return pid, mid, false
			}
		}
	}

	return "", "", false
}

func wantsEventStream(r *http.Request, in Input) bool {
	if in.Stream {
		return true
	}
	return strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/event-stream")
}

func (s *Service) optimize(w http.ResponseWriter, r *http.Request, raw []byte, over bool) error {
	var body *jsonx.Object
	if len(raw) > 0 || over {
		b, ok := httpx.JSONBody(r, raw, over)
		if !ok || loneSurrogate.Match(raw) {
			return httpx.ErrDefer
		}
		body = b
	}
	in, ok := ParseInput(body)
	if !ok {
		return httpx.ErrDefer
	}
	if in.Prompt == "" {
		httpx.Error(w, r, http.StatusBadRequest, "prompt is required")
		return nil
	}
	var db *sql.DB
	if s.DB != nil {
		db = s.DB()
	}
	if db == nil || s.Gen == nil {
		return httpx.ErrDefer
	}

	providerID, modelID, deferNode := s.resolveModel(r.Context(), db, in)
	if deferNode {
		return httpx.ErrDefer
	}
	if providerID == "" || modelID == "" {
		httpx.Error(w, r, http.StatusBadRequest, noModelMessage)
		return nil
	}

	ctx, cancel := context.WithTimeout(r.Context(), optimizeTimeout)
	defer cancel()

	var recentTurns []Turn
	if in.Mode == ModeChat && in.ThreadID != "" {
		recentTurns = loadRecentTurns(ctx, db, in.ThreadID)
	}
	userMsg := BuildUserMessage(in, recentTurns)

	var threadID *string
	if in.ThreadID != "" {
		tid := in.ThreadID
		threadID = &tid
	}
	usage := toolgen.Usage{
		Purpose:      "tool",
		ThreadID:     threadID,
		MinReasoning: true,
	}

	if wantsEventStream(r, in) {
		return s.optimizeStream(w, r, ctx, cancel, providerID, modelID, in, userMsg, usage)
	}

	answer, ok, err := s.Gen.Text(ctx, providerID, modelID, Instructions(in.Mode), userMsg, usage)
	if errors.Is(err, toolgen.ErrNode) {
		return httpx.ErrDefer
	}
	if err != nil {
		if errors.Is(r.Context().Err(), context.Canceled) {
			httpx.Error(w, r, 499, "Request cancelled")
			return nil
		}
		msg := err.Error()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			msg = timeoutMessage
		}
		if msg == "" {
			msg = "Failed to optimize prompt"
		}
		httpx.Error(w, r, http.StatusInternalServerError, msg)
		return nil
	}
	if !ok {
		httpx.Error(w, r, http.StatusBadRequest, noModelMessage)
		return nil
	}

	out := jsonx.NewObject()
	out.Set("prompt", Output(answer, in.Prompt))
	out.Set("model", providerID+":"+modelID)
	httpx.JSON(w, r, http.StatusOK, out)
	return nil
}

func (s *Service) optimizeStream(w http.ResponseWriter, r *http.Request, ctx context.Context, cancel context.CancelFunc, providerID, modelID string, in Input, userMsg string, usage toolgen.Usage) error {
	res, ok, err := s.Gen.Stream(ctx, providerID, modelID, Instructions(in.Mode), userMsg, usage)
	if errors.Is(err, toolgen.ErrNode) {
		return httpx.ErrDefer
	}
	if err != nil {
		if errors.Is(r.Context().Err(), context.Canceled) {
			httpx.Error(w, r, 499, "Request cancelled")
			return nil
		}
		msg := err.Error()
		if msg == "" {
			msg = "Failed to optimize prompt"
		}
		httpx.Error(w, r, http.StatusInternalServerError, msg)
		return nil
	}
	if !ok {
		httpx.Error(w, r, http.StatusBadRequest, noModelMessage)
		return nil
	}

	fl, _ := w.(http.Flusher)
	sseStarted := false
	startSSE := func() {
		if sseStarted {
			return
		}
		sseStarted = true
		h := w.Header()
		httpx.Common(h)
		h.Set("Content-Type", "text/event-stream; charset=utf-8")
		h.Set("Cache-Control", "no-cache")
		h.Set("Connection", "keep-alive")
		w.WriteHeader(http.StatusOK)
		if fl != nil {
			fl.Flush()
		}
	}
	sendEvent := func(obj *jsonx.Object) bool {
		startSSE()
		line := append(append([]byte("data: "), jsonx.Marshal(obj)...), '\n', '\n')
		if _, werr := w.Write(line); werr != nil {
			return false
		}
		if fl != nil {
			fl.Flush()
		}
		return true
	}

	var acc strings.Builder
	var streamErr error
	for part := range res.FullStream() {
		if r.Context().Err() != nil {
			break
		}
		switch part.Type {
		case "text-delta":
			if part.Text == "" {
				continue
			}
			acc.WriteString(part.Text)
			ev := jsonx.NewObject()
			ev.Set("delta", part.Text)
			if !sendEvent(ev) {
				cancel()
				res.Wait()
				return nil
			}
		case "error":
			if streamErr == nil {
				if e, isErr := part.Error.(error); isErr {
					streamErr = e
				} else if part.Error != nil {
					streamErr = fmt.Errorf("%v", part.Error)
				}
			}
		}
	}
	resErr := res.Err()

	if errors.Is(r.Context().Err(), context.Canceled) {
		if !sseStarted {
			httpx.Error(w, r, 499, "Request cancelled")
		}
		return nil
	}

	if streamErr == nil {
		streamErr = resErr
	}
	if streamErr == nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		streamErr = ctx.Err()
	}
	if !sseStarted && errors.Is(streamErr, toolgen.ErrNode) {
		return httpx.ErrDefer
	}

	if streamErr != nil {
		msg := streamErr.Error()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			msg = timeoutMessage
		}
		if msg == "" {
			msg = "Failed to optimize prompt"
		}
		ev := jsonx.NewObject()
		ev.Set("error", msg)
		sendEvent(ev)
		return nil
	}

	done := jsonx.NewObject()
	done.Set("done", true)
	done.Set("prompt", Output(acc.String(), in.Prompt))
	done.Set("model", providerID+":"+modelID)
	sendEvent(done)
	return nil
}
