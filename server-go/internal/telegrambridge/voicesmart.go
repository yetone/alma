package telegrambridge

import (
	"errors"
	"strings"

	"github.com/yetone/alma/server-go/internal/chanops"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/toolgen"
)

// voiceSmart is MessageBridge.shouldSendVoiceSmart (G207): the group's
// last five ledger lines, then tts-utils shouldSendVoiceSmart's tool-model
// VOICE or TEXT. Node is asked ('voice-smart') only where it would decide
// otherwise than Go: the signals kill switch, no ledger in Go, a ledger
// line or excerpt Go reads differently, or a tool model Go cannot build.
func (b *Bot) voiceSmart(text string, chatID int64, isVoiceInput bool) bool {
	node := func() bool {
		v, err := b.call("voice-smart", obj("text", text, "chatId", chatID, "isVoiceInput", isVoiceInput))
		return err == nil && v == true
	}
	if !signalsInGo() {
		return node()
	}
	isGroup := chatID < 0
	var lines []string
	if isGroup {
		l := b.ledger()
		if l == nil {
			return node()
		}
		for _, m := range l.recent(chatID, 5) {
			// `[${message.from}]: ${message.text.substring(0, 100)}`
			from, ok1 := m.Val("from").(string)
			t, ok2 := m.Val("text").(string)
			if !ok1 || !ok2 {
				return node()
			}
			cut, ok := cut16(t, 100)
			if !ok {
				return node()
			}
			lines = append(lines, "["+from+"]: "+cut)
		}
	}
	if isVoiceInput {
		return true
	}
	pid, mid, ok, toNode := b.signalModel()
	if toNode {
		return node()
	}
	if !ok {
		return false
	}
	gen := b.s.cfg.Gen
	lm, err := gen.Model(b.ctx, pid, mid, toolgen.Usage{})
	if err != nil {
		return node()
	}
	if lm == nil {
		return false
	}
	excerpt, ok := cut16(text, 200)
	if !ok {
		return node()
	}
	kind := "Private chat"
	if isGroup {
		kind = "Group chat"
	}
	recent := ""
	if r := strings.Join(lines, "\n"); r != "" {
		recent = "Recent context:\n" + r + "\n\n"
	}
	prompt := kind + ". User sent text.\n" + recent + "Alma's reply: \"" + excerpt + "\"\n\nVOICE or TEXT?"
	maxOut := 8
	out, ok, err := gen.TextMax(b.ctx, pid, mid, chanops.VoiceSmartInstructions, prompt, &maxOut, toolgen.Usage{})
	if errors.Is(err, toolgen.ErrNode) {
		return node()
	}
	if err != nil || !ok {
		return false // the catch: isVoiceInput, false here
	}
	return strings.HasPrefix(strings.ToUpper(jsonx.TrimJS(out)), "VOICE")
}
