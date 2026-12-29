//go:build darwin

package chatpic

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// extractWithPlatform falls back to macOS's built-in QuickLook thumbnailer
// when ffmpeg is not installed. The temporary directory is removed as soon
// as the single PNG is read, leaving nothing on disk.
func extractWithPlatform(ctx context.Context, file string, tall int) ([]byte, error) {
	const ql = "/usr/bin/qlmanage"
	if _, err := os.Stat(ql); err != nil {
		return nil, errNoVideoExtractor
	}
	dir, err := os.MkdirTemp("", "alma-vthumb-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	size := min(widest, max(least, tall*2))
	vctx, cancel := context.WithTimeout(ctx, videoTimeout)
	defer cancel()
	cmd := exec.CommandContext(vctx, ql, "-t", "-s", strconv.Itoa(size), "-o", dir, file)
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".png") {
			continue
		}
		info, err := e.Info()
		if err != nil || info.Size() <= 0 || info.Size() > maxFrameBytes {
			continue
		}
		return os.ReadFile(filepath.Join(dir, e.Name()))
	}
	return nil, errNoVideoExtractor
}
