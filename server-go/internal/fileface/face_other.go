//go:build !darwin && !windows

package fileface

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

var kinds = set("pdf")

// drawFace asks poppler, which a desktop with a PDF viewer has; without it
// a file has no face.
func drawFace(ctx context.Context, file, dir string) (string, error) {
	tool, err := exec.LookPath("pdftoppm")
	if err != nil {
		return "", ErrNone
	}
	out := filepath.Join(dir, "face")
	cmd := exec.CommandContext(ctx, tool, "-png", "-f", "1", "-l", "1", "-singlefile", "-scale-to", strconv.Itoa(drawn), file, out)
	cmd.WaitDelay = time.Second
	return out + ".png", cmd.Run()
}

func away(os.FileInfo) bool { return false }
