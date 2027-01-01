package personal

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/xmas"
)

// G11: the personal-host ops whose Node lambdas are plain database reads
// (threadModel, defaultModel, messageText) are answered here.
// ALMA_NODE_GEN_PERSONAL_HOST=1 (or OWNER / REGISTRY) sends them to Node.

// HostReadsInGo reports whether the G11 reads are Go's.
func HostReadsInGo() bool {
	return os.Getenv("ALMA_NODE_GEN_PERSONAL_HOST") != "1" && os.Getenv("ALMA_NODE_GEN_OWNER") != "1" &&
		os.Getenv("ALMA_NODE_GEN_REGISTRY") != "1"
}

func (h *NodeHost) readDB() *sql.DB {
	if h.DB == nil || !HostReadsInGo() {
		return nil
	}
	return h.DB()
}

// threadModelGo is `getThreadById(id)?.model || null`; ok false asks Node.
func (h *NodeHost) threadModelGo(ctx context.Context, id string) (string, bool) {
	db := h.readDB()
	if db == nil {
		return "", false
	}
	var model sql.NullString
	err := db.QueryRowContext(ctx, `SELECT model FROM chat_threads WHERE id = ?`, id).Scan(&model)
	if errors.Is(err, sql.ErrNoRows) {
		return "", true
	}
	if err != nil {
		return "", false
	}
	return model.String, true
}

// defaultModelGo is `parseStoredSettings(getSettings())?.chat?.defaultModel
// || null` inside Node's try/catch: anything unreadable is null. A truthy
// non-string comes back as "" (NodeHost.str), as from Node.
func (h *NodeHost) defaultModelGo(ctx context.Context) (string, bool) {
	db := h.readDB()
	if db == nil {
		return "", false
	}
	var raw string
	err := db.QueryRowContext(ctx, `SELECT settings_data FROM app_settings WHERE id = 'default'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", true
	}
	if err != nil {
		return "", false
	}
	v, err := jsonx.Parse([]byte(raw))
	if err != nil {
		return "", true
	}
	o, _ := jsonx.AsObject(v)
	if o == nil {
		return "", true
	}
	chat, _ := jsonx.AsObject(o.Val("chat"))
	if chat == nil {
		return "", true
	}
	s, _ := chat.Val("defaultModel").(string)
	return s, true
}

// CompanionPersonaOff is Settings → Chat → Companion persona off, as
// turn-prompt reads it (chat.companionEnabled exactly false); a failed read
// is on.
func CompanionPersonaOff(ctx context.Context, db *sql.DB) bool {
	if db == nil {
		return false
	}
	var raw string
	if db.QueryRowContext(ctx, `SELECT settings_data FROM app_settings WHERE id = 'default'`).Scan(&raw) != nil {
		return false
	}
	v, err := jsonx.Parse([]byte(raw))
	if err != nil {
		return false
	}
	o, ok := jsonx.AsObject(v)
	if !ok {
		return false
	}
	chat, ok := jsonx.AsObject(o.Val("chat"))
	if !ok {
		return false
	}
	on, isBool := chat.Val("companionEnabled").(bool)
	return isBool && !on
}

// messageTextGo is `finalReplyText(getMessageById(id)?.message?.parts)`,
// null when parts is not an array; ok false asks Node (a read error, a
// message column that is not JSON: drizzle throws there).
func (h *NodeHost) messageTextGo(ctx context.Context, id string) (string, bool) {
	parts, ok := h.messagePartsGo(ctx, id)
	if !ok {
		return "", false
	}
	return FinalReplyText(parts), true
}

// EndedOnCompletion is endedOnCompletion for a stored reply: whether it
// handed its answer over through AttemptCompletion.
func (h *NodeHost) EndedOnCompletion(ctx context.Context, id string) bool {
	if parts, ok := h.messagePartsGo(ctx, id); ok {
		return EndedOnCompletion(parts)
	}
	return h.quick(ctx, "endedOnCompletion", "messageId", id) == true
}

// messagePartsGo is a stored message's parts (nil for none), ok false when
// the database can't be read here.
func (h *NodeHost) messagePartsGo(ctx context.Context, id string) ([]any, bool) {
	db := h.readDB()
	if db == nil {
		return nil, false
	}
	var msg sql.NullString
	err := db.QueryRowContext(ctx, `SELECT message FROM chat_messages WHERE id = ?`, id).Scan(&msg)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, true
	}
	if err != nil {
		return nil, false
	}
	if !msg.Valid {
		return nil, true
	}
	v, err := jsonx.Parse([]byte(msg.String))
	if err != nil {
		return nil, false
	}
	o, _ := jsonx.AsObject(v)
	if o == nil {
		return nil, true
	}
	parts, _ := o.Val("parts").([]any)
	return parts, true
}

// EndedOnCompletion is endedOnCompletion: whether a reply's last tool part
// is an AttemptCompletion with a result. Its last step then reports
// tool_calls (the completion is a tool call), which TurnEndFailure took for
// a run left on a tool call: a Gemini run's finished report was dropped as
// "stopped on a tool call" (Discord: iamguantik).
func EndedOnCompletion(parts []any) bool {
	var last *jsonx.Object
	for _, p := range parts {
		o, ok := jsonx.AsObject(p)
		if !ok {
			continue
		}
		if t, _ := o.Val("type").(string); t == "dynamic-tool" || strings.HasPrefix(t, "tool-") {
			last = o
		}
	}
	return last != nil && last.Val("type") == "tool-AttemptCompletion" && attemptCompletionResult(last) != ""
}

// FinalReplyText ports policy.ts finalReplyText (getFinalResponseText): the
// text parts after the last tool part, joined by "\n" and trimmed, where an
// AttemptCompletion part counts as its result rather than as a tool call —
// a run that ends through AttemptCompletion reports that result, not the
// opening line before its tools (X: Xezn_w). When nothing follows the last
// tool, all the text plus the completion result (getAssistantResponseText).
func FinalReplyText(parts []any) string {
	var after, texts []string
	completion := ""
	for _, p := range parts {
		o, ok := jsonx.AsObject(p)
		if !ok {
			continue
		}
		t, _ := o.Val("type").(string)
		switch {
		case t == "text":
			if s, ok := o.Val("text").(string); ok {
				after = append(after, s)
				texts = append(texts, s)
			}
		case t == "tool-AttemptCompletion":
			if r := attemptCompletionResult(o); r != "" {
				after = []string{r}
				completion = r
			} else {
				after = nil
			}
		case t == "dynamic-tool" || strings.HasPrefix(t, "tool-"):
			after = nil
		}
	}
	if s := jsonx.TrimJS(xmas.Strip(strings.Join(after, "\n"))); s != "" {
		return s
	}
	text := jsonx.TrimJS(xmas.Strip(strings.Join(texts, "\n")))
	if completion == "" || strings.Contains(text, completion) {
		return text
	}
	if text != "" {
		return text + "\n\n" + completion
	}
	return completion
}

// CompletionResult is what a tool-AttemptCompletion part says ("" for any
// other part): a Gemini-type model writes its answer there, not in a text part.
func CompletionResult(p *jsonx.Object) string {
	if p == nil || p.Val("type") != "tool-AttemptCompletion" {
		return ""
	}
	return attemptCompletionResult(p)
}

// attemptCompletionResult is an AttemptCompletion part's result (output,
// else input), trimmed; "" when neither is a non-empty string.
func attemptCompletionResult(p *jsonx.Object) string {
	pick := func(v any) string {
		o, ok := jsonx.AsObject(v)
		if !ok {
			return ""
		}
		s, _ := o.Val("result").(string)
		return jsonx.TrimJS(s)
	}
	if r := pick(p.Val("output")); r != "" {
		return r
	}
	return pick(p.Val("input"))
}

// BackgroundTasks is how many background Task agents the thread started are
// still running: a run is not done while they work (Discord: jujuxia).
func (h *NodeHost) BackgroundTasks(threadID string) int {
	if h.GoBackgroundTasks == nil {
		return 0
	}
	n, ok := h.GoBackgroundTasks(threadID)
	if !ok {
		return 0
	}
	return n
}
