package acproutes

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"time"
)

// ReadKiroUsage asks the Kiro CLI what is left on its login: the text of its
// /usage command, which spends no credits. "" with no error is no Kiro CLI on
// this computer.
func (s *Service) ReadKiroUsage(ctx context.Context) (string, error) {
	bin := s.Host.FindCommand("kiro-cli")
	if bin == "" {
		return "", nil
	}
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var environ []string
	if s.Host.Environ != nil {
		environ = s.Host.Environ()
	}
	win := s.Host.GOOS == "windows"
	key, value := s.Host.AugmentedAcpPath()
	// A folder of its own: no project's hooks or MCP servers have a part in
	// this, and the session the CLI saves for it can be told from the rest.
	dir, err := os.MkdirTemp("", "alma-kiro-usage-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	kiro := func(ctx context.Context, args ...string) *exec.Cmd {
		run := s.Host.ResolveSpawnable(bin, args)
		cmd := exec.CommandContext(ctx, run.Command, run.Args...)
		cmd.Env = withEnv(environ, key, value, win)
		cmd.Dir = dir
		cmd.WaitDelay = 2 * time.Second
		hideWindow(cmd)
		return cmd
	}
	out, err := kiro(ctx, "chat", "--no-interactive", "/usage").CombinedOutput()
	forgetKiroSessions(kiro)
	if err != nil {
		return "", errors.Join(errors.New("kiro-cli /usage failed"), err)
	}
	return string(out), nil
}

// forgetKiroSessions deletes the empty session /usage leaves behind: asked
// every few minutes, they would fill the person's list. Only those of the
// query's own folder with no message in them go.
func forgetKiroSessions(kiro func(ctx context.Context, args ...string) *exec.Cmd) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := kiro(ctx, "chat", "--list-sessions", "--format", "json").Output()
	if err != nil {
		return
	}
	var folders []struct {
		Sessions []struct {
			ID       string `json:"sessionId"`
			Messages *int   `json:"messageCount"`
		} `json:"sessions"`
	}
	if json.Unmarshal(out, &folders) != nil {
		return
	}
	for _, f := range folders {
		for _, x := range f.Sessions {
			if x.ID != "" && x.Messages != nil && *x.Messages == 0 {
				_ = kiro(ctx, "chat", "--delete-session", x.ID).Run()
			}
		}
	}
}
