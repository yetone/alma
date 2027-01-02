package herdr

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// offPathHome is a home whose only OpenCode is the one its installer put in
// ~/.opencode/bin, on a computer whose PATH doesn't have it.
func offPathHome(t *testing.T) (home, program string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("a POSIX shell's line")
	}
	home = filepath.Join(t.TempDir(), "a home")
	t.Setenv("HOME", home)
	t.Setenv("PATH", "/usr/bin:/bin")
	old := agentLoginEnv.Load()
	agentLoginEnv.Store(nil)
	t.Cleanup(func() { agentLoginEnv.Store(old) })
	return home, offPathProgram(t, filepath.Join(home, ".opencode", "bin", "opencode"), "#!/bin/sh\necho \"up $*\"\n")
}

func offPathProgram(t *testing.T, file, text string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	return file
}

// The line starts the agent in every shell a tab may have.
func TestOffPathLineRuns(t *testing.T) {
	_, program := offPathHome(t)
	for _, shell := range []string{"sh", "bash", "zsh", "fish", "dash", "ksh"} {
		line := offPathLine(shell, "opencode", "opencode --model 'a b'")
		if want := "env PATH=" + shellQuote(filepath.Dir(program)) + `:"$PATH" opencode --model 'a b'`; line != want {
			t.Fatalf("%s: %q, want %q", shell, line, want)
		}
		sh, err := exec.LookPath(shell)
		if err != nil {
			continue
		}
		out, err := exec.Command(sh, "-c", line).CombinedOutput()
		if string(out) != "up --model a b\n" {
			t.Errorf("%s: %q %v", shell, out, err)
		}
	}
	for _, shell := range []string{"pwsh", "nu", "xonsh"} {
		if line := offPathLine(shell, "opencode", "opencode"); line != "" {
			t.Errorf("%s: %q", shell, line)
		}
	}
	if line := offPathLine("sh", "no-such-agent", "no-such-agent"); line != "" {
		t.Errorf("an agent that isn't here: %q", line)
	}
}

// The login shell's folders count, and a script comes with what runs it.
func TestOffPathLineBringsTheInterpreter(t *testing.T) {
	home, _ := offPathHome(t)
	node := offPathProgram(t, filepath.Join(home, "node22", "bin", "zznode"), "#!/bin/sh\nshift\necho \"node $*\"\n")
	pi := offPathProgram(t, filepath.Join(home, "npm", "bin", "zzpi"), "#!/usr/bin/env zznode\n")
	env := func(context.Context) []string {
		return []string{"PATH=" + filepath.Dir(pi) + ":" + filepath.Dir(node)}
	}
	agentLoginEnv.Store(&env)
	out, err := exec.Command("/bin/sh", "-c", offPathLine("sh", "zzpi", "zzpi now")).CombinedOutput()
	if string(out) != "node now\n" {
		t.Errorf("%q %v", out, err)
	}
}

func TestEnvInterpreter(t *testing.T) {
	dir := t.TempDir()
	for text, want := range map[string]string{
		"#!/usr/bin/env node\n":                     "node",
		"#!/usr/bin/env -S node --no-warnings\nx":   "node",
		"#! /usr/bin/env -S NODE_OPTIONS=a bun run": "bun",
		"#!/bin/sh\nenv node":                       "",
		"\x7fELF\x02\x01":                           "",
		"":                                          "",
	} {
		if got := envInterpreter(offPathProgram(t, filepath.Join(dir, "p"), text)); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// offPathHC is a core whose tab has a shell that finds the agent only when
// the line brings its folder, and never when nowhere is set.
type offPathHC struct {
	*ccall2HC
	nowhere bool
	typed   []string
}

func (h *offPathHC) Type(terminal, data string, cols, rows int, timeout time.Duration) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.typed = append(h.typed, data)
	had := ccStr(asList(h.screens.Val("t1"))[0])
	if strings.HasPrefix(data, "env PATH=") && !h.nowhere {
		term := objOf(h.terminals[0])
		term.Set("status", obj("app", "opencode", "state", "idle"))
		term.Set("foreground", obj("pid", 501.0, "name", "opencode", "argv", []any{"opencode"}, "cwd", "/work"))
		h.screens.Set("t1", []any{had + strings.TrimSpace(data) + "\nOpenCode\n"})
		return nil
	}
	h.screens.Set("t1", []any{had + strings.TrimSpace(data) + "\n/bin/sh: 1: opencode: not found\n$ "})
	return nil
}

// TestStartFindsAnAgentItsTabCannot: a tab that says "opencode: not found"
// is given the folder this computer has it in, once. It was the answer: an
// OpenCode Alma had just listed as installed couldn't be started in a server
// run without $SHELL, whose tabs run /bin/sh (X: @reatlat).
func TestStartFindsAnAgentItsTabCannot(t *testing.T) {
	for _, c := range []struct {
		name          string
		gone, nowhere bool
		typed         int
		err           string
	}{
		{name: "found", typed: 2},
		{name: "found, and still not", nowhere: true, typed: 2, err: "opencode: not found"},
		{name: "not on this computer", gone: true, typed: 1, err: "opencode: not found"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, program := offPathHome(t)
			if c.gone {
				_ = os.Remove(program)
			}
			hc := &offPathHC{nowhere: c.nowhere, ccall2HC: &ccall2HC{
				terminals: []any{leftTerm(t, "", "sh")}, screens: obj("t1", []any{"$ "}), gets: map[string]int{}}}
			src := leftSource(t, hc.ccall2HC, false, "")
			src.client = hc
			_, err := src.Call("agent.start", obj("pane_id", "hc:t1", "kind", "opencode", "timeout_ms", 20000.0), 30*time.Second)
			if (err == nil) != (c.err == "") || err != nil && !strings.Contains(err.Error(), c.err) {
				t.Errorf("err %v, want %q", err, c.err)
			}
			if len(hc.typed) != c.typed || hc.typed[0] != "opencode\r" {
				t.Fatalf("typed %q", hc.typed)
			}
			if c.typed == 2 && (!strings.Contains(hc.typed[1], filepath.Dir(program)) || !strings.HasSuffix(hc.typed[1], " opencode\r")) {
				t.Errorf("second line %q", hc.typed[1])
			}
		})
	}
}
