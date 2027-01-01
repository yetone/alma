//go:build !darwin && !windows && !js

package app

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/egoist/mygo/audio"
)

// Linux has no system AAC or MP3 decoder to call without cgo: WAV plays
// with mygo's decoder, and an .m4a or .mp3 goes through ffmpeg when it is
// installed (decoded to WAV in memory). Without ffmpeg such a capsule
// shows its play button disabled.
func vcOpen(path string) (*audio.Player, error) {
	b, err := os.ReadFile(path) // read whole: a voice note is small, and no file stays open
	if err != nil {
		return nil, err
	}
	d, _, err := audio.NewDecoder(bytes.NewReader(b))
	if err == nil {
		return audio.NewPlayer(d), nil
	}
	ff := vcFFmpeg()
	if ff == "" {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, xerr := exec.CommandContext(ctx, ff, "-v", "error", "-nostdin", "-i", path, "-vn", "-acodec", "pcm_s16le", "-f", "wav", "-").Output()
	if xerr != nil {
		return nil, xerr
	}
	s, xerr := audio.DecodeSound(out)
	if xerr != nil {
		return nil, xerr
	}
	return s.NewPlayer(), nil
}

var vcFFmpegPath = sync.OnceValue(func() string {
	p, _ := exec.LookPath("ffmpeg")
	return p
})

func vcFFmpeg() string { return vcFFmpegPath() }

func vcCanPlay(ext string) bool {
	return ext == ".wav" || vcFFmpeg() != ""
}
