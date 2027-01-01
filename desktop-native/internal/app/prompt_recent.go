package app

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/lazyre"
	"github.com/yetone/alma/desktop-native/internal/ledger"
)

func (a *App) poThread(key string) *threadState {
	ts := a.states[key]
	if key == "" || ts == nil || ts.id != key || ts.data == nil || ts.data.ID != key || ts.stale || ts.redo != nil || ts.msgCount() == 0 {
		return nil
	}
	// 刚切回聊天时，旧快照还不能用来提交上下文。
	if ts.entryFence > 0 && !ledger.IsFreshThreadEntrySnapshot(ts.data.ID, key, ts.lastApplied, ts.entryFence) {
		return nil
	}
	return ts
}

func (a *App) poRecent(key string) []api.PromptExcerpt {
	ts := a.poThread(key)
	if ts == nil {
		return nil
	}
	// 只读当前已合并的消息。若快照带路径，再排除仍留在本地的其他版本。
	var meta struct {
		ActivePath []string `json:"activePath"`
	}
	if len(ts.data.Metadata) != 0 && json.Unmarshal(ts.data.Metadata, &meta) != nil {
		return nil
	}
	msgs := a.shownMsgs(ts)
	msgs = msgs[ux34SkipCount(ts, len(msgs)):] // 旁聊开头复制的主聊天记录在这里不可见。
	var recent []api.PromptExcerpt
	for i := len(msgs) - 1; i >= max(0, len(msgs)-32) && len(recent) < 6; i-- {
		m := &msgs[i]
		if m.ThreadID != key || m.ID == "" || m.ParentToolCallID != nil || (m.Role() != "user" && m.Role() != "assistant") {
			continue
		}
		if ts.ledger.IsTombstoned(m.ID) || ts.ledger.IsPathDropped(m.ID) || ts.ledger.IsPendingReplacement(m.ID) {
			continue
		}
		if meta.ActivePath != nil && !slices.Contains(meta.ActivePath, m.ID) {
			// 最近一次抓取后才到的实时消息还没有写进快照的路径。
			at, live := ts.ledger.LiveWriteTime(m.ID)
			if !live || ts.lastApplied == nil || at <= *ts.lastApplied {
				continue
			}
		}
		if msgHiddenRow(m) || msgMetaBool(m, "hidden") || msgMetaBool(m, "isHidden") ||
			strings.HasPrefix(m.ID, "genfail-") || strings.HasPrefix(m.Message.ID, "genfail-") {
			continue
		}
		if text := poVisibleText(m); text != "" {
			recent = append(recent, api.PromptExcerpt{Role: m.Role(), Text: text})
		}
	}
	slices.Reverse(recent)
	return recent
}

// 残缺的隐藏块不能截断后当成正文发出。
var poHiddenTag = lazyre.New(`(?i)</?(appshot|picked-element|quote|system-reminder|think|thinking|thought)\b`)

func poVisibleText(m *api.Message) string {
	var b strings.Builder
	for _, p := range m.Message.Parts {
		if p.Type != "text" || p.ToolCallID != "" || p.State == "streaming" {
			continue
		}
		var flags struct {
			Hidden, IsHidden bool
			ParentToolCallID string
		}
		if len(p.Raw) > 0 && (json.Unmarshal(p.Raw, &flags) != nil || flags.Hidden || flags.IsHidden || flags.ParentToolCallID != "") {
			continue
		}
		b.WriteString(cvXmasPlain(p.Text))
		b.WriteByte('\n')
	}
	s := msgStripHidden(b.String())
	s = n3aReQuote.ReplaceAllString(s, " ")
	s = n3aReReminder.ReplaceAllString(s, " ")
	s = n3aReThink.ReplaceAllString(s, " ")
	s = strings.TrimSpace(n3aReMention.ReplaceAllString(s, "@$1"))
	if poHiddenTag.MatchString(s) || strings.HasPrefix(s, "[System:") || strings.HasPrefix(s, relayReportOpen) || strings.HasPrefix(s, relayOpOpen) {
		return ""
	}
	// 优先保留末尾的纠正，省略号明确标出不完整的消息。
	if utf8.RuneCountInString(s) > 600 {
		r := []rune(s)
		s = "…" + string(r[len(r)-599:])
	}
	return s
}
