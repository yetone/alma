package qq

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/yetone/alma/server-go/internal/cloudstt"
)

// SILKTranscriber implements AudioTranscriber by converting inbound audio to
// 16kHz mono WAV via ffmpeg (when installed) and delegating transcription to
// Alma's cloudstt.Service.
type SILKTranscriber struct {
	STT  *cloudstt.Service
	Logf func(string, ...any)
}

func (t *SILKTranscriber) Transcribe(ctx context.Context, filePath string) (string, error) {
	if t == nil || t.STT == nil {
		return "", errors.New("qq audio: cloudstt service not configured")
	}
	src := filePath
	mime := "audio/wav"
	var cleanup string

	ext := strings.ToLower(filepath.Ext(filePath))
	if ext != ".wav" && ext != ".mp3" && ext != ".ogg" && ext != ".m4a" {
		if ffmpeg, err := exec.LookPath("ffmpeg"); err == nil {
			wavPath := filePath + ".wav"
			cmd := exec.CommandContext(ctx, ffmpeg, "-y", "-i", filePath, "-ar", "16000", "-ac", "1", "-f", "wav", wavPath)
			if err := cmd.Run(); err == nil {
				src = wavPath
				cleanup = wavPath
			}
		}
	}
	if cleanup != "" {
		defer os.Remove(cleanup)
	}

	raw, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	res, err := t.STT.Transcribe(ctx, raw, mime, filepath.Base(src))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(res.Text), nil
}
