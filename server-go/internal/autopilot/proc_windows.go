//go:build windows

package autopilot

import (
	"bytes"
	"context"
	"os/exec"
	"strconv"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/windows"
)

func setProcGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

// shellCommand hands the line to cmd as it was written. os/exec writes a " in
// an argument as \", which cmd doesn't know, so a command with quotes in it
// came out broken. With /S, cmd takes away the outer pair and nothing else.
func shellCommand(line string) *exec.Cmd {
	cmd := exec.Command("cmd")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CmdLine: `cmd /S /C "` + line + `"`}
	return cmd
}

// killProcGroup ends the command and everything it started: what cmd runs
// outlives cmd, and keeps its output open, which the caller waits for.
func killProcGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tree := exec.CommandContext(ctx, "taskkill", "/pid", strconv.Itoa(cmd.Process.Pid), "/T", "/F")
	setProcGroup(tree)
	_ = tree.Run()
	_ = cmd.Process.Kill()
}

var procOEMCP = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetOEMCP")

// readableOutput is b as UTF-8. cmd and many Windows programs write in the
// console's code page (936 on a Chinese system); others in the same log write
// UTF-8, so each line is looked at by itself.
func readableOutput(b []byte) []byte {
	if utf8.Valid(b) || procOEMCP.Find() != nil {
		return b
	}
	cp, _, _ := procOEMCP.Call()
	lines := bytes.SplitAfter(b, []byte("\n"))
	for i, l := range lines {
		if !utf8.Valid(l) {
			lines[i] = decodeCodepage(uint32(cp), l)
		}
	}
	return bytes.Join(lines, nil)
}

// decodeCodepage reads b in code page cp; b itself when it is no text there.
func decodeCodepage(cp uint32, b []byte) []byte {
	const invalidChars = 0x8 // MB_ERR_INVALID_CHARS
	if len(b) == 0 {
		return b
	}
	n, err := windows.MultiByteToWideChar(cp, invalidChars, &b[0], int32(len(b)), nil, 0)
	if err != nil || n <= 0 {
		return b
	}
	w := make([]uint16, n)
	n, err = windows.MultiByteToWideChar(cp, invalidChars, &b[0], int32(len(b)), &w[0], n)
	if err != nil || n <= 0 {
		return b
	}
	return []byte(windows.UTF16ToString(w[:n]))
}
