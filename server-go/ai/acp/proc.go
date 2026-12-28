package acp

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// MergeEnv is {...process.env, ...env}: base with overrides applied in
// place (keys compared case-insensitively on Windows), new keys after in
// sorted order.
func MergeEnv(base []string, overrides map[string]string) []string {
	norm := func(k string) string {
		if runtime.GOOS == "windows" {
			return strings.ToUpper(k)
		}
		return k
	}
	byNorm := map[string]string{}
	for k := range overrides {
		byNorm[norm(k)] = k
	}
	out := make([]string, 0, len(base)+len(overrides))
	seen := map[string]bool{}
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if ok, has := byNorm[norm(k)]; has {
			if !seen[norm(k)] {
				out = append(out, k+"="+overrides[ok])
				seen[norm(k)] = true
			}
			continue
		}
		out = append(out, kv)
	}
	keys := make([]string, 0, len(overrides))
	for k := range overrides {
		if !seen[norm(k)] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, k+"="+overrides[k])
	}
	return out
}

func envValue(env []string, key string) string {
	for i := len(env) - 1; i >= 0; i-- {
		k, v, _ := strings.Cut(env[i], "=")
		if k == key || (runtime.GOOS == "windows" && strings.EqualFold(k, key)) {
			return v
		}
	}
	return ""
}

// LookPath finds command as spawn does: a name with a path separator is
// used as is, else each directory of the child's PATH is tried (on Windows
// with .com and .exe too).
func LookPath(command string, env []string) (string, error) {
	if strings.ContainsAny(command, `/\`) {
		return command, nil
	}
	exts := []string{""}
	if runtime.GOOS == "windows" && filepath.Ext(command) == "" {
		exts = []string{".com", ".exe"}
	}
	for _, dir := range filepath.SplitList(envValue(env, "PATH")) {
		if dir == "" {
			dir = "."
		}
		for _, ext := range exts {
			p := filepath.Join(dir, command+ext)
			if st, err := os.Stat(p); err == nil && !st.IsDir() && isExecutable(st) {
				return p, nil
			}
		}
	}
	return "", &exec.Error{Name: command, Err: exec.ErrNotFound}
}

// SpawnProcess is the default SpawnFunc: the agent with piped stdin and
// stdout, stderr passed through, and no console window on Windows.
func SpawnProcess(command string, args []string, cwd string, env []string, stderr io.Writer) (*AgentProcess, error) {
	path, err := LookPath(command, env)
	if err != nil {
		return nil, err
	}
	// WaitDelay: a child the agent left behind holding its stderr open must
	// not keep the exit unreported.
	cmd := &exec.Cmd{Path: path, Args: append([]string{command}, args...), Dir: cwd, Env: env, Stderr: stderr, WaitDelay: 2 * time.Second}
	cmd.SysProcAttr = sysProcAttr()
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		inR.Close()
		inW.Close()
		return nil, err
	}
	cmd.Stdin, cmd.Stdout = inR, outW
	if err := cmd.Start(); err != nil {
		inR.Close()
		inW.Close()
		outR.Close()
		outW.Close()
		return nil, err
	}
	inR.Close()
	outW.Close()
	exited := make(chan struct{})
	code, signal := -1, ""
	go func() {
		_ = cmd.Wait()
		if ps := cmd.ProcessState; ps != nil {
			if code = ps.ExitCode(); code < 0 {
				signal = strings.TrimPrefix(ps.String(), "signal: ")
			}
		}
		close(exited)
	}()
	proc := cmd.Process
	return &AgentProcess{
		Stdout: outR,
		Stdin:  inW,
		PID:    proc.Pid,
		Exited: exited,
		ExitStatus: func() (int, string) {
			<-exited
			return code, signal
		},
		Kill: func() error {
			if err := terminate(proc); err != nil && !errors.Is(err, os.ErrProcessDone) {
				return err
			}
			return nil
		},
		Process: proc,
	}, nil
}
