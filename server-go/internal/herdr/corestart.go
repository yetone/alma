package herdr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// CoreStartTimeout is startWith's 30 s per command.
const CoreStartTimeout = 30 * time.Second

// Run is core-setup.ts Run: one command, its stdout, an error carrying
// its last stderr line.
type Run func(ctx context.Context, file string, args []string, env []string, noTerminal bool) error

// StartCore is HerdrCoreSetup.startWith: `herdr-core server start` through
// the login shell (so it gets the user's PATH and variables), or straight
// when the shell fails; straight on Windows. env is Node's process.env.
func StartCore(ctx context.Context, bin string, env []string, goos string, run Run) error {
	return startCoreVerb(ctx, bin, env, goos, "start", run)
}

// startCoreVerb is startWith with its verb: start, or restart
// (repairLostSession).
func startCoreVerb(ctx context.Context, bin string, env []string, goos, verb string, run Run) error {
	if run == nil {
		run = runCommand
	}
	if goos == "windows" {
		return run(ctx, bin, []string{"server", verb}, env, false)
	}
	shell := lookup(env, "SHELL")
	if !filepath.IsAbs(shell) {
		shell = "/bin/zsh"
	}
	quoted := "'" + strings.ReplaceAll(bin, "'", `'\''`) + "'"
	err := run(ctx, shell, []string{"-ilc", "exec " + quoted + " server " + verb}, env, true)
	if err == nil {
		return nil
	}
	// A login shell that fails (a broken rc file, no such shell) shouldn't keep herdr down.
	if run(ctx, bin, []string{"server", verb}, env, false) == nil {
		return nil
	}
	return err
}

func lookup(env []string, k string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(env[i], k+"="); ok {
			return v
		}
	}
	return ""
}

// runCommand is core-setup.ts defaultRun: killed with SIGKILL at the
// timeout, in a session of its own with noTerminal (off Windows).
func runCommand(ctx context.Context, file string, args []string, env []string, noTerminal bool) error {
	_, err := runOutput(ctx, file, args, env, noTerminal, CoreStartTimeout)
	return err
}

// runOutput is defaultRun with its stdout.
func runOutput(ctx context.Context, file string, args []string, env []string, noTerminal bool, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, file, args...)
	cmd.Env = env
	if runtime.GOOS == "windows" {
		// Core and its consoles outlive Alma. Inheriting Scoop's current
		// directory would keep Windows from unlinking it during an update.
		cmd.Dir, _ = os.UserHomeDir()
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = time.Second
	procAttr(cmd, noTerminal)
	err := cmd.Run()
	if err == nil {
		return stdout.String(), nil
	}
	why := ""
	for _, l := range strings.Split(strings.TrimSpace(stderr.String()), "\n") {
		if l != "" {
			why = l
		}
	}
	if why == "" {
		why = err.Error()
	}
	return "", errors.New(readableError(why))
}

// readableError is core-setup.ts readableError: hc reports a failure as
// JSON, and the message is what the user reads.
func readableError(line string) string {
	var v struct {
		Error *struct {
			Message any `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(line), &v) == nil && v.Error != nil {
		if m, ok := v.Error.Message.(string); ok && m != "" {
			return m
		}
	}
	return line
}
