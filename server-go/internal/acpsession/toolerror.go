package acpsession

import (
	"maps"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yetone/alma/server-go/internal/lazyre"
	"github.com/yetone/alma/server-go/internal/terminal"
)

// acp-tool-error.ts: the real error of a failed ACP tool call, not "Unknown
// tool error". Before a failed tool_call_update reaches the model, its
// rawOutput becomes one text block built from whatever the agent sent.

func rec(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok && m != nil
}

// blocksText reads ACP content blocks ({type:'content', content:{type:'text'}})
// or MCP ones ({type:'text'}).
func blocksText(blocks any) string {
	arr, ok := blocks.([]any)
	if !ok {
		return ""
	}
	var parts []string
	for _, b := range arr {
		m, ok := rec(b)
		if !ok {
			continue
		}
		var t string
		switch m["type"] {
		case "text":
			t = str(m["text"])
		case "content":
			if c, ok := rec(m["content"]); ok && c["type"] == "text" {
				t = str(c["text"])
			}
		}
		if t != "" {
			parts = append(parts, t)
		}
	}
	return jsTrim(strings.Join(parts, "\n"))
}

func messageOf(v any) string {
	if e, ok := rec(v); ok {
		v = e["message"]
	}
	return jsTrim(str(v))
}

// Codex wraps MCP results in {result, error}. Never stringify the result:
// error_data, arguments and metadata can contain unrelated private values.
func mcpFailure(result map[string]any) string {
	data, _ := rec(result["structuredContent"])
	code := jsTrim(str(data["error_code"]))
	msg := messageOf(data["error"])
	if msg == "" {
		msg = blocksText(result["content"])
	}
	if msg == "" {
		return code
	}
	if code == "" || strings.HasPrefix(msg, code) {
		return msg
	}
	return code + ": " + msg
}

func textOrBlocks(v any) string {
	if s, ok := v.(string); ok {
		return jsTrim(s)
	}
	return blocksText(v)
}

func failureMessage(u, raw map[string]any, streamed bool) string {
	if msg := messageOf(raw["error"]); msg != "" {
		return msg
	}
	if result, ok := rec(raw["result"]); ok {
		if msg := mcpFailure(result); msg != "" {
			return msg
		}
	}
	if msg := jsTrim(str(raw["message"])); msg != "" {
		return msg
	}
	if msg := jsTrim(str(raw["stderr"])); msg != "" {
		return msg
	}
	if streamed {
		return ""
	}
	if msg := textOrBlocks(u["rawOutput"]); msg != "" {
		return msg
	}
	if msg := blocksText(raw["content"]); msg != "" {
		return msg
	}
	return blocksText(u["content"])
}

func exitCodeOf(o any) (float64, bool) {
	m, ok := rec(o)
	if !ok {
		return 0, false
	}
	v, present := m["exit_code"]
	if !present || v == nil {
		v = m["exitCode"]
	}
	n, ok := v.(float64)
	if !ok || math.IsInf(n, 0) || math.IsNaN(n) {
		return 0, false
	}
	return n, true
}

var (
	exitCodeMentionRE = lazyre.New(`(?i)exit code:?\s*-?\d`)
	diagnosticRE      = lazyre.New(`(?i)^\s*(?:(?:error|exception|fatal|fail(?:ed)?)(?:[\s:]|$)|[\w.]+(?:error|exception):|` +
		`[\w.-]+\s*:\s*(?:error\b|command not found\b|permission denied\b|no such file or directory\b))`)
	privateKeyRE  = lazyre.New(`-----BEGIN [^\n]*PRIVATE KEY-----`)
	secretValueRE = lazyre.New(`(?i)(?:authorization|cookie|password|passwd|token|secret|api[_ -]?key)["']?\s*[:=]\s*|` +
		`--[\w-]*(?:password|passwd|token|secret|api[_-]?key|authorization|cookie)\s+`)
	secretLineRE = lazyre.New(`(?i)\b(?:bearer|basic)\s+|\b[A-Za-z0-9+/]{200,}={0,2}|` +
		`://[^\s/@]+:[^\s/@]+@|\b(?:github_pat_|gh[pousr]_|sk-|glpat-|npm_|xox[baprs]-|AIza|BSA)[\w-]{10,}|` +
		`\bAKIA[0-9A-Z]{16}|\bey[\w-]{10,}\.[\w-]{10,}\.[\w-]{10,}`)
)

const maxFailureBytes = 4096

func cleanFailure(text string) string {
	text = strings.ReplaceAll(terminal.StripANSI(text), "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\r':
			return '\n'
		case r == '\t':
			return ' '
		case r != '\n' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)):
			return -1
		}
		return r
	}, text)
}

// Join chunks before masking: both the diagnostic prefix and a secret
// value can straddle notifications. Never surface text on redactor failure.
func redactFailure(text string, redact func(string) string) (safe string) {
	defer func() {
		if recover() != nil {
			safe = "[REDACTED]"
		}
	}()
	text = cleanFailure(text)
	if privateKeyRE.MatchString(text) {
		return "[REDACTED]"
	}
	if redact != nil {
		text = cleanFailure(redact(text))
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if loc := secretValueRE.FindStringIndex(line); loc != nil {
			// A wrapped header or open quote can put the value on later
			// lines. Don't try to infer where a multiline secret ends.
			value := strings.TrimSpace(line[loc[1]:])
			if value == "" || ((value[0] == '"' || value[0] == '\'') && !strings.ContainsRune(value[1:], rune(value[0]))) {
				return "[REDACTED]"
			}
			lines[i] = "[REDACTED]"
		} else if secretLineRE.MatchString(line) {
			lines[i] = "[REDACTED]"
		}
	}
	safe = jsTrim(strings.Join(lines, "\n"))
	if safe == "" {
		return "[REDACTED]"
	}
	return limitFailure(safe, maxFailureBytes)
}

func limitFailure(text string, n int) string {
	if len(text) <= n {
		return text
	}
	for !utf8.RuneStart(text[n]) {
		n--
	}
	return strings.Clone(text[:n])
}

func diagnostics(text string) string {
	var keep []string
	for line := range strings.SplitSeq(cleanFailure(text), "\n") {
		if diagnosticRE.MatchString(line) {
			keep = append(keep, line)
		}
	}
	return strings.Join(keep, "\n")
}

// jsNumber is a finite number as JS prints it, for the integers exit codes are.
func jsNumber(n float64) string {
	return strconv.FormatFloat(n, 'f', -1, 64)
}

// ToolErrorText is acpToolErrorText: the failure text for a failed
// tool_call_update; ok is false when it is not one.
func ToolErrorText(update any) (string, bool) {
	u, ok := rec(update)
	if !ok || (u["sessionUpdate"] != "tool_call_update" && u["sessionUpdate"] != "tool_call") || u["status"] != "failed" {
		return "", false
	}
	return failureText(u, boundedTail(terminalChunk(u)), nil), true
}

func failureText(u map[string]any, stream string, redact func(string) string) string {
	raw, _ := rec(u["rawOutput"])
	code, hasCode := exitCodeOf(raw)
	if !hasCode {
		code, hasCode = exitCodeOf(terminalField(u, "terminal_exit"))
	}
	exit := ""
	if hasCode && code != 0 {
		exit = " (exit code " + jsNumber(code) + ")"
	}
	stream = jsTrim(stream)
	text := failureMessage(u, raw, stream != "")
	if text == "" && stream == "" {
		// Even a one-line command transcript can be echoed input.
		for _, key := range []string{"formatted_output", "aggregated_output", "output", "stdout"} {
			if stream = textOrBlocks(raw[key]); stream != "" {
				break
			}
		}
	}
	if text == "" && stream != "" {
		if text = diagnostics(stream); text == "" {
			return "Command failed" + exit + ". Terminal output omitted."
		}
	}
	if text == "" {
		if exit != "" {
			return "Command failed" + exit + " with no output"
		}
		return "Tool failed with no output"
	}
	text = redactFailure(text, redact)
	suffix := ""
	if exit != "" && !exitCodeMentionRE.MatchString(text) {
		suffix = "\n" + strings.TrimSpace(exit)
	}
	return limitFailure(text, maxFailureBytes-len(suffix)) + suffix
}

// WithReadableToolError is withReadableToolError: a failed tool_call_update's
// rawOutput replaced by its readable error as one text block, in copies; any
// other notification is returned as it is.
func WithReadableToolError(notification map[string]any) map[string]any {
	text, ok := ToolErrorText(notification["update"])
	if !ok {
		return notification
	}
	return withErrorBlock(notification, text)
}

func withErrorBlock(notification map[string]any, text string) map[string]any {
	nu := maps.Clone(notification["update"].(map[string]any))
	nu["rawOutput"] = []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": text}}}
	out := maps.Clone(notification)
	out["update"] = nu
	return out
}
