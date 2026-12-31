/**
 * [INPUT]: 读取录音开始时的语言、16 kHz WAV 和已校验的本地资源。
 * [OUTPUT]: 为桌面听写和设置测试提供 TinyASR 转写。
 * [POS]: 复用 spWorker。识别请求不经过语音服务端。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/sidecar"
	"github.com/yetone/alma/desktop-native/internal/tinyasr"
)

const spTinyID = "tinyasr"
const spTinyLanguageKey = "whisper.tinyasrLanguage"

func spTinyDir() string {
	return filepath.Join(sidecar.Gd1DataDir(), "models", "tinyasr")
}

func spTinyLanguage(choice string) string {
	if _, ok := tinyasr.ForLanguage(choice); ok {
		return choice
	}
	switch lang := i18n.Catalog(); lang {
	case "zh":
		return "zh-Hans"
	case "zh-TW":
		return "zh-Hant"
	default:
		if _, ok := tinyasr.ForLanguage(lang); ok {
			return lang
		}
		return "en"
	}
}

type spTinyASR struct {
	spWorker
	ctx context.Context
	dir string
}

func (a *App) spTinyWorker() *spTinyASR {
	if a.sp.tiny == nil {
		a.sp.tiny = &spTinyASR{ctx: a.ctx, dir: spTinyDir()}
	}
	return a.sp.tiny
}

func (t *spTinyASR) command() (*exec.Cmd, error) {
	node := "node"
	if bundled, err := sidecar.Gd1ResolveNode(); err == nil {
		node = bundled.Name
	}
	return exec.CommandContext(t.ctx, node, "-e", tinyasr.Worker), nil
}

func (t *spTinyASR) Init(language string) error {
	_, err := t.request(language, nil)
	return err
}

func (t *spTinyASR) Transcribe(wav []byte, language string) (string, error) {
	if len(wav) <= 44 || len(wav)%2 != 0 {
		return "", errors.New(i18n.T("speech.noAudioData", "No audio data captured"))
	}
	return t.request(language, wav)
}

// 每次请求都带上语言包。测试切换模型后，录音仍按开始时的语言解码。
func (t *spTinyASR) request(language string, wav []byte) (string, error) {
	pack, ok := tinyasr.ForLanguage(language)
	if !ok || !pack.Installed(t.dir) {
		return "", errors.New(i18n.T("speech.modelNotDownloaded", "Speech model not downloaded. Go to Settings > Speech to download."))
	}
	req := map[string]any{"type": "init", "dir": t.dir, "language": language, "files": pack.Files()}
	timeout := time.Minute
	if wav != nil {
		req["type"] = "transcribe"
		req["wav"] = base64.StdEncoding.EncodeToString(wav)
		timeout = spTranscribeTimeout(wav)
	}
	v, err := t.call(t.command, req, timeout)
	if err != nil {
		return "", err
	}
	var text string
	if err := json.Unmarshal(v, &text); err != nil {
		return "", err
	}
	return text, nil
}
