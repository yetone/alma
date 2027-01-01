package fileface

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// Not web pages: drawing one would load what it links to. Nor plain text:
// Quick Look writes it on black in a dark theme, and the clients draw it
// themselves, as text.
var kinds = set("pdf doc docx xls xlsx ppt pptx key pages numbers rtf rtfd odt csv tsv epub psd ai eps mp4 mov m4v")

// drawFace asks Quick Look, as the Finder does.
func drawFace(ctx context.Context, file, dir string) (string, error) {
	if !sound(file) {
		return "", ErrNone // it waits for ever on a PDF that isn't one
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/qlmanage", "-t", "-s", strconv.Itoa(drawn), "-o", dir, file)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		return "", err
	}
	out := filepath.Join(dir, filepath.Base(file)+".png")
	if _, err := os.Stat(out); err != nil {
		return "", ErrNone // it says "No thumbnail created" and exits 0
	}
	return out, nil
}

// away: the file is in iCloud only; reading it would fetch it.
func away(st os.FileInfo) bool {
	s, ok := st.Sys().(*syscall.Stat_t)
	const dataless = 0x40000000 // SF_DATALESS
	return ok && s.Flags&dataless != 0
}
