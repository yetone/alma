package telegrambridge

import (
	"bytes"
	"context"
	"errors"
	"mime/multipart"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/cloudstt"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/providers"
	"github.com/yetone/alma/server-go/internal/speechcfg"
)

// G39c: TelegramBot.transcribeGroupVoice for Go's own bot. Node's local
// whisper (@fugood/whisper.node) is the one part kept there: with the
// settings' model downloaded under <userData>/whisper_models, or without
// a userData path to look in, Node transcribes (goTranscribeGroupVoice,
// which starts it). Otherwise the remote fallback runs here: OpenAI's
// whisper-1 with the first OpenAI provider that has a real key and no base
// URL, then updateGroupVoiceTranscription (the ledger's voice line and the
// chat log's 🎤 line).

// groupWhisperURL is a var for the tests.
var groupWhisperURL = "https://api.openai.com/v1/audio/transcriptions"

// groupVoice transcribes a group voice note Go's own bot saved.
func (b *Bot) groupVoice(chatID int64, audioPath, senderName string, messageID int64) {
	skipCloud := false // Go already asked the cloud speech provider
	node := func() {
		args := []any{chatID, audioPath, senderName, messageID}
		if skipCloud {
			args = append(args, true)
		}
		if _, err := b.botCall("goTranscribeGroupVoice", args...); err != nil {
			b.logf("group voice transcription failed: %v", err)
		}
	}
	if _, err := os.Stat(audioPath); err != nil {
		return
	}
	if b.s.cfg.Settings == nil || b.s.cfg.DataDir == "" || !chatLogInGo() {
		node()
		return
	}
	ctx, cancel := b.opCtx()
	st, err := b.s.cfg.Settings(ctx)
	cancel()
	if err != nil || st == nil {
		return
	}
	whisper := get(st, "whisper")
	if get(whisper, "enabled") == false {
		return
	}
	if speechcfg.CloudSTT(st) != "" {
		// The cloud speech provider picked in Settings → Speech Input comes first.
		if b.s.cfg.STT == nil {
			node()
			return
		}
		ctx, cancel := context.WithTimeout(b.ctx, 5*time.Minute)
		out, err := b.s.cfg.STT.TranscribeFile(ctx, audioPath)
		cancel()
		switch {
		case errors.Is(err, cloudstt.ErrDefer):
			node()
			return
		case err != nil:
			b.logf("Speech provider failed, falling back: %v", err)
		case out != nil && out.Text != "":
			b.groupVoiceText(chatID, senderName, out.Text, messageID)
			return
		}
		skipCloud = true
	}
	model := "base"
	if m := get(whisper, "model"); jsTruthy(m) {
		model = jsonx.ToString(m)
	}
	if _, err := os.Stat(filepath.Join(b.s.cfg.DataDir, "whisper_models", "ggml-"+model+".bin")); err == nil {
		node() // local whisper first, as in Node
		return
	}
	text, err := b.remoteWhisper(audioPath)
	if errors.Is(err, providers.ErrUnportedFetch) {
		node()
		return
	}
	if err != nil {
		b.logf("Group voice transcription error: %v", err)
		return
	}
	if text == "" {
		return
	}
	b.groupVoiceText(chatID, senderName, text, messageID)
}

// groupOpenAIKey is transcribeGroupVoice's key: the first provider (newest
// first) of type openai with a key that is not "dummy" and no base URL.
func (b *Bot) groupOpenAIKey() string {
	db, err := b.db()
	if err != nil {
		return ""
	}
	ctx, cancel := b.opCtx()
	defer cancel()
	rows, err := providers.AllRows(ctx, db)
	if err != nil {
		return ""
	}
	for _, p := range rows {
		key, _ := p.Val("apiKey").(string)
		if p.Val("type") == "openai" && key != "" && key != "dummy" && !jsTruthy(p.Val("baseURL")) {
			return key
		}
	}
	return ""
}

// remoteWhisper posts the file to whisper-1: its text, trimmed ("" when
// there is no key or no answer).
func (b *Bot) remoteWhisper(audioPath string) (string, error) {
	key := b.groupOpenAIKey()
	if key == "" {
		return "", nil
	}
	data, err := os.ReadFile(audioPath)
	if err != nil {
		return "", err
	}
	// audioPath.split('.').pop() || 'ogg'
	ext := audioPath
	if i := strings.LastIndex(audioPath, "."); i >= 0 {
		ext = audioPath[i+1:]
	}
	if ext == "" {
		ext = "ogg"
	}
	mime := "audio/ogg"
	if ext == "mp3" {
		mime = "audio/mpeg"
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="file"; filename="voice.`+escapeQuotes(ext)+`"`)
	h.Set("Content-Type", mime)
	part, err := w.CreatePart(h)
	if err != nil {
		return "", err
	}
	_, _ = part.Write(data)
	_ = w.WriteField("model", "whisper-1")
	_ = w.Close()
	ctx, cancel := context.WithTimeout(b.ctx, 5*time.Minute)
	defer cancel()
	res, err := providers.NetForward(ctx, b.s.cfg.DB, "POST", groupWhisperURL,
		[]providers.Header{{Name: "Authorization", Value: "Bearer " + key}, {Name: "Content-Type", Value: w.FormDataContentType()}}, buf.Bytes())
	if err != nil {
		return "", err
	}
	if res.Status < 200 || res.Status > 299 {
		return "", nil
	}
	v, err := jsonx.Parse(res.Body)
	if err != nil {
		return "", err
	}
	t, _ := get(v, "text").(string)
	return jsonx.TrimJS(t), nil
}

// escapeQuotes is FormData's filename escaping of " and newlines.
func escapeQuotes(s string) string {
	return strings.NewReplacer("\"", "%22", "\r", "%0D", "\n", "%0A").Replace(s)
}

// groupVoiceText is updateGroupVoiceTranscription: the sender's last audio
// line in the history becomes the transcription, and the chat log gets it.
func (b *Bot) groupVoiceText(chatID int64, senderName, text string, messageID int64) {
	if l := b.ledger(); l != nil {
		l.op(obj("call", "voice", "chatId", float64(chatID), "from", senderName, "text", text))
	}
	b.chatLog(obj("chatId", float64(chatID), "from", senderName, "text", "🎤 \""+text+"\"", "isBot", false,
		"timestamp", float64(nowMS()), "messageId", optF(messageID)))
	b.logf("Group voice transcribed: %s: \"%s\"", senderName, u16cut(text, 50))
}
