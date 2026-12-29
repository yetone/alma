package herdr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
)

type fakeCmdCore struct {
	exec MachineExec
}

func (f *fakeCmdCore) Call(string, *jsonx.Object, time.Duration) (any, error) { return nil, nil }
func (f *fakeCmdCore) HasAgent(string) bool                                   { return false }
func (f *fakeCmdCore) MachineExec() MachineExec                               { return f.exec }

// shExecWith runs the POSIX shell script against a fake remote home dir using
// shellBin (e.g. /bin/sh or /bin/dash) so tests validate the actual remote
// script end-to-end.
func shExecWith(t *testing.T, shellBin, remoteHome string, extraEnv ...string) MachineExec {
	t.Helper()
	return func(machine, line string, timeoutS int) (MachineResult, error) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(max(timeoutS, 5))*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, shellBin, "-c", line)
		cmd.Env = append([]string{
			"PATH=/usr/bin:/bin:/usr/local/bin",
			"HOME=" + remoteHome,
		}, extraEnv...)
		out, err := cmd.Output()
		code := 0
		if err != nil {
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				code = ee.ExitCode()
			} else {
				return MachineResult{Code: -1}, err
			}
		}
		return MachineResult{Code: code, Stdout: out}, nil
	}
}

func shExecWithHome(t *testing.T, remoteHome string, extraEnv ...string) MachineExec {
	return shExecWith(t, "/bin/sh", remoteHome, extraEnv...)
}

type decodedCmd struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Hint        string `json:"hint"`
	Source      string `json:"source"`
}

func decodeCmds(t *testing.T, body string) []decodedCmd {
	t.Helper()
	var resp struct {
		Commands []decodedCmd `json:"commands"`
	}
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatalf("unmarshal commands %q: %v", body, err)
	}
	return resp.Commands
}

func cmdNames(cmds []decodedCmd) []string {
	out := make([]string, len(cmds))
	for i, c := range cmds {
		out[i] = c.Name
	}
	return out
}

func TestRemoteMachineOmpSkillsAndCommands(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses /bin/sh to simulate POSIX SSH remote machine")
	}

	localHome := t.TempDir()
	remoteHome := t.TempDir()
	// Special characters in remote project directory to verify POSIX shell quoting.
	remoteProj := filepath.Join(t.TempDir(), "proj with 'quotes' & $HOME")
	symlinkTarget := filepath.Join(t.TempDir(), "linked-skill-target")

	t.Setenv("HOME", localHome)
	t.Setenv("USERPROFILE", localHome)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")

	// Local machine has a distinct skill that must NEVER leak into remote results.
	write(t, filepath.Join(localHome, ".omp/agent/skills/local-only/SKILL.md"), "---\ndescription: Local skill\n---\n")

	// Remote machine omp skills across all omp search roots + symlinks + dedup.
	write(t, filepath.Join(remoteProj, ".omp/commands/ship.md"), "---\ndescription: Ship remote\nargument-hint: <env>\n---\n")
	write(t, filepath.Join(remoteProj, ".omp/skills/deploy/SKILL.md"), "---\nname: deploy\ndescription: Project deploy\n---\n")
	write(t, filepath.Join(remoteHome, ".omp/agent/prompts/fix.md"), "Fix remote bug")
	write(t, filepath.Join(remoteHome, ".omp/agent/skills/deploy/SKILL.md"), "---\nname: deploy\ndescription: Home deploy (should be shadowed)\n---\n")
	write(t, filepath.Join(remoteHome, ".omp/agent/skills/omp-own/SKILL.md"), "---\ndescription: From ~/.omp/agent/skills\n---\n")
	write(t, filepath.Join(remoteHome, ".agents/skills/shared-one/SKILL.md"), "---\nname: shared-alias\ndescription: From ~/.agents/skills\n---\n")
	write(t, filepath.Join(remoteHome, ".agent/skills/legacy-agent/SKILL.md"), "---\ndescription: From ~/.agent/skills\n---\n")
	write(t, filepath.Join(remoteHome, ".claude/skills/claude-compat/SKILL.md"), "---\ndescription: From ~/.claude/skills\n---\n")
	write(t, filepath.Join(remoteHome, ".claude/commands/ops/check.MD"), "---\ndescription: Nested claude command\n---\n")
	write(t, filepath.Join(symlinkTarget, "SKILL.md"), "---\ndescription: Symlinked skill\n---\n")
	if err := os.Symlink(symlinkTarget, filepath.Join(remoteHome, ".agents/skills/linked")); err != nil {
		t.Fatal(err)
	}
	// Hidden skill folder and folder without SKILL.md must be ignored.
	write(t, filepath.Join(remoteHome, ".agents/skills/.hidden/SKILL.md"), "Hidden")
	if err := os.MkdirAll(filepath.Join(remoteHome, ".agents/skills/empty"), 0o755); err != nil {
		t.Fatal(err)
	}

	var execCalls atomic.Int32
	var seenMachine atomic.Value
	rawExec := shExecWithHome(t, remoteHome)
	wrappedExec := func(machine, line string, timeoutS int) (MachineResult, error) {
		execCalls.Add(1)
		seenMachine.Store(machine)
		return rawExec(machine, line, timeoutS)
	}

	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	var nowMu sync.Mutex
	s := &Service{
		PaneCwd: func(_ context.Context, pane string) (string, bool, error) {
			switch pane {
			case "hc:ubuntu/t1":
				return remoteProj, true, nil
			case "hc:t1":
				return "", true, nil
			default:
				return "", true, nil
			}
		},
		Runtime: &Runtime{
			Router: &CallRouter{Core: &fakeCmdCore{exec: wrappedExec}},
		},
		now: func() time.Time {
			nowMu.Lock()
			defer nowMu.Unlock()
			return now
		},
	}
	reg := router.New("")
	s.Register(reg)

	// 1. Remote SSH pane: hc:ubuntu/t1 (also with herdr: prefix normalization).
	w := want(t, reg, "GET", "/api/herdr/commands?agent=omp&pane="+url.QueryEscape("hc:ubuntu/t1"), "", "", 200)
	cmds := decodeCmds(t, w.Body.String())
	if got := seenMachine.Load(); got != "ubuntu" {
		t.Fatalf("expected machineExec on ubuntu, got %v (calls=%d)", got, execCalls.Load())
	}
	byName := map[string]decodedCmd{}
	for _, c := range cmds {
		byName[c.Name] = c
	}
	for _, wantName := range []string{
		"ship",
		"skill:deploy",
		"fix",
		"skill:omp-own",
		"skill:shared-alias",
		"skill:linked",
		"skill:legacy-agent",
		"ops:check",
		"skill:claude-compat",
	} {
		if _, ok := byName[wantName]; !ok {
			t.Fatalf("missing remote omp command %q in %v", wantName, cmdNames(cmds))
		}
	}
	if byName["skill:deploy"].Description != "Project deploy" {
		t.Fatalf("project skill did not shadow home skill: %+v", byName["skill:deploy"])
	}
	if byName["ship"].Hint != "<env>" || byName["ship"].Source != "command" {
		t.Fatalf("unexpected ship command: %+v", byName["ship"])
	}
	if _, leaked := byName["skill:local-only"]; leaked {
		t.Fatalf("local host skill leaked into remote pane response: %v", cmdNames(cmds))
	}
	if _, hidden := byName["skill:.hidden"]; hidden {
		t.Fatalf("hidden skill leaked: %v", cmdNames(cmds))
	}

	// Verify short TTL cache serves a repeat request without extra exec.
	beforeCache := execCalls.Load()
	w2 := want(t, reg, "GET", "/api/herdr/commands?agent=omp&pane="+url.QueryEscape("herdr:hc:ubuntu/t1"), "", "", 200)
	if execCalls.Load() != beforeCache {
		t.Fatalf("expected cache hit for repeat remote pane request, calls %d -> %d", beforeCache, execCalls.Load())
	}
	if w2.Body.String() != w.Body.String() {
		t.Fatalf("cached response mismatch: %s vs %s", w2.Body.String(), w.Body.String())
	}

	// Advance clock past TTL and verify cache refreshes.
	nowMu.Lock()
	now = now.Add(20 * time.Second)
	nowMu.Unlock()
	_ = want(t, reg, "GET", "/api/herdr/commands?agent=omp&pane="+url.QueryEscape("hc:ubuntu/t1"), "", "", 200)
	if execCalls.Load() != beforeCache+1 {
		t.Fatalf("expected cache refresh after TTL, calls=%d want=%d", execCalls.Load(), beforeCache+1)
	}

	// 2. Lazy remote chat tab: empty pane with explicit machine= and cwd=.
	wLazy := want(t, reg, "GET", "/api/herdr/commands?agent=omp&pane=&machine=ubuntu&cwd="+url.QueryEscape(remoteProj), "", "", 200)
	lazyCmds := decodeCmds(t, wLazy.Body.String())
	lazyNames := map[string]bool{}
	for _, c := range lazyCmds {
		lazyNames[c.Name] = true
	}
	if !lazyNames["skill:omp-own"] || !lazyNames["skill:deploy"] || !lazyNames["skill:shared-alias"] {
		t.Fatalf("lazy remote tab missing omp skills: %v", cmdNames(lazyCmds))
	}

	// 3. Local pane must NOT invoke machineExec and must return local-only skill,
	// even if a stale machine= query parameter is supplied.
	beforeLocal := execCalls.Load()
	wLocal := want(t, reg, "GET", "/api/herdr/commands?agent=omp&pane=hc:t1&machine=ubuntu", "", "", 200)
	if execCalls.Load() != beforeLocal {
		t.Fatalf("local pane must not invoke machineExec (calls %d -> %d)", beforeLocal, execCalls.Load())
	}
	localCmds := decodeCmds(t, wLocal.Body.String())
	if got := cmdNames(localCmds); len(got) != 1 || got[0] != "skill:local-only" {
		t.Fatalf("local pane got %v, want [skill:local-only]", got)
	}
}

func TestRemoteMachineShellPortabilityAndEdgeCases(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX sh/dash to simulate remote machine")
	}

	shells := []string{"/bin/sh"}
	if dash, err := exec.LookPath("dash"); err == nil {
		shells = append(shells, dash)
	}

	for _, shellBin := range shells {
		t.Run(filepath.Base(shellBin), func(t *testing.T) {
			remoteHome := t.TempDir()
			remoteProj := filepath.Join(remoteHome, "proj [glob] * ? 'q'")
			customClaude := filepath.Join(t.TempDir(), "custom-claude")

			// Skill inside remote ~/proj with tricky filenames: leading dash, printf specifiers,
			// embedded NUL bytes, skill named ALMA_CMDS_END, broken symlink, dir named SKILL.md.
			write(t, filepath.Join(remoteProj, ".omp/commands/-n.md"), "---\ndescription: Dash command\n---\n")
			write(t, filepath.Join(remoteProj, ".omp/commands/%s%d.md"), "---\ndescription: Percent command\n---\n")
			write(t, filepath.Join(remoteProj, ".omp/skills/nul-skill/SKILL.md"), "---\ndescription: Before\x00After\n---\n")
			write(t, filepath.Join(remoteProj, ".omp/skills/ALMA_CMDS_END/SKILL.md"), "---\ndescription: Sentinel name\n---\n")
			if err := os.Symlink("/nonexistent/target/dir", filepath.Join(remoteProj, ".omp/skills/broken-link")); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(remoteProj, ".omp/skills/dir-as-skill/SKILL.md"), 0o755); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(remoteHome, ".omp/agent/skills/home-skill/SKILL.md"), "---\ndescription: Remote home\n---\n")
			// Claude agents in home + custom config dir; HOME has trailing slash to test normalization.
			write(t, filepath.Join(remoteHome, ".claude/agents/home-agent.md"), "---\nname: home-agent\ndescription: From home\n---\n")
			write(t, filepath.Join(customClaude, "agents/custom-agent.md"), "---\nname: custom-agent\ndescription: From custom\n---\n")
			write(t, filepath.Join(remoteHome, ".codex/prompts/home-prompt.md"), "---\ndescription: Home codex prompt\n---\n")

			s := &Service{
				PaneCwd: func(context.Context, string) (string, bool, error) { return "", true, nil },
				Runtime: &Runtime{
					Router: &CallRouter{Core: &fakeCmdCore{
						exec: shExecWith(t, shellBin, remoteHome+"/",
							"CLAUDE_CONFIG_DIR="+customClaude+"/",
							"CODEX_HOME=relative/ignored",
						),
					}},
				},
			}
			reg := router.New("")
			s.Register(reg)

			// 1. Tilde-relative remote cwd (~/proj ...) resolves against remote $HOME.
			tildeCwd := "~/proj [glob] * ? 'q'"
			w := want(t, reg, "GET", "/api/herdr/commands?agent=omp&machine=ubuntu&cwd="+url.QueryEscape(tildeCwd), "", "", 200)
			byName := map[string]decodedCmd{}
			for _, c := range decodeCmds(t, w.Body.String()) {
				byName[c.Name] = c
			}
			for _, wantName := range []string{"-n", "%s%d", "skill:nul-skill", "skill:ALMA_CMDS_END", "skill:home-skill"} {
				if _, ok := byName[wantName]; !ok {
					t.Fatalf("missing %q in %v", wantName, byName)
				}
			}
			if byName["skill:nul-skill"].Description != "Before After" {
				t.Fatalf("NUL replacement mismatch: %+v", byName["skill:nul-skill"])
			}
			if _, bad := byName["skill:broken-link"]; bad {
				t.Fatalf("broken symlink leaked: %+v", byName)
			}
			if _, bad := byName["skill:dir-as-skill"]; bad {
				t.Fatalf("directory named SKILL.md leaked: %+v", byName)
			}

			// 2. Relative CODEX_HOME on remote machine is ignored and falls back to ~/.codex.
			wCodex := want(t, reg, "GET", "/api/herdr/commands?agent=codex&machine=ubuntu", "", "", 200)
			codexCmds := decodeCmds(t, wCodex.Body.String())
			if len(codexCmds) != 1 || codexCmds[0].Name != "prompts:home-prompt" {
				t.Fatalf("relative CODEX_HOME fallback = %+v", codexCmds)
			}

			// 3. Trailing slash in HOME and CLAUDE_CONFIG_DIR works for claude mentions.
			wClaude := want(t, reg, "GET", "/api/herdr/commands?kind=mentions&agent=claude&machine=ubuntu&cwd=~", "", "", 200)
			clNames := strings.Join(cmdNames(decodeCmds(t, wClaude.Body.String())), ",")
			if !strings.Contains(clNames, "custom-agent") || !strings.Contains(clNames, "home-agent") {
				t.Fatalf("claude mentions with trailing slashes = %q", clNames)
			}

			// 4. Non-POSIX cwd (e.g. Windows path) safely falls back to remote $HOME only.
			wWinCwd := want(t, reg, "GET", "/api/herdr/commands?agent=omp&machine=ubuntu&cwd="+url.QueryEscape(`C:\Users\me\proj`), "", "", 200)
			winNames := strings.Join(cmdNames(decodeCmds(t, wWinCwd.Body.String())), ",")
			if !strings.Contains(winNames, "skill:home-skill") {
				t.Fatalf("non-POSIX cwd should still return remote home skills, got %q", winNames)
			}
		})
	}
}

func TestRemoteMachineValidationAndSecurity(t *testing.T) {
	localHome := t.TempDir()
	t.Setenv("HOME", localHome)
	t.Setenv("USERPROFILE", localHome)
	write(t, filepath.Join(localHome, ".omp/agent/skills/local-secret/SKILL.md"), "Local secret")

	var execCalls atomic.Int32
	var seenMachine atomic.Value
	s := &Service{
		PaneCwd: func(context.Context, string) (string, bool, error) { return "", true, nil },
		Runtime: &Runtime{
			Router: &CallRouter{Core: &fakeCmdCore{exec: func(machine, line string, timeoutS int) (MachineResult, error) {
				execCalls.Add(1)
				seenMachine.Store(machine)
				return MachineResult{
					Code:   0,
					Stdout: []byte("ALMA_CMDS_V1\x00s\x00ok-skill\x00---\ndescription: OK\n---\n\x00ALMA_CMDS_END\x00"),
				}, nil
			}}},
		},
	}
	reg := router.New("")
	s.Register(reg)

	// Injection payloads in machine= or pane= must never invoke machineExec and never leak local skills.
	badQueries := []string{
		"/api/herdr/commands?agent=omp&machine=" + url.QueryEscape("ubuntu;id"),
		"/api/herdr/commands?agent=omp&machine=" + url.QueryEscape("$(whoami)"),
		"/api/herdr/commands?agent=omp&machine=" + url.QueryEscape("`id`"),
		"/api/herdr/commands?agent=omp&machine=" + url.QueryEscape("-oProxyCommand=id"),
		"/api/herdr/commands?agent=omp&machine=" + url.QueryEscape("box/evil"),
		"/api/herdr/commands?agent=omp&machine=" + url.QueryEscape("box\nevil"),
		"/api/herdr/commands?agent=omp&machine=" + url.QueryEscape(".."),
		"/api/herdr/commands?agent=omp&pane=" + url.QueryEscape("hc:bad;id/t1"),
		"/api/herdr/commands?agent=omp&pane=hc:t1&machine=" + url.QueryEscape("bad;id"),
	}
	for _, target := range badQueries {
		w := want(t, reg, "GET", target, "", "", 200)
		if got := strings.TrimSpace(w.Body.String()); got != `{"commands":[]}` {
			t.Fatalf("%s returned %s, want empty commands", target, got)
		}
	}
	if execCalls.Load() != 0 {
		t.Fatalf("invalid machine payloads invoked machineExec %d times", execCalls.Load())
	}

	// Valid machine names with dots, hyphens, underscores, @ and : must succeed.
	validMachine := "dev.box_1@host:22"
	w := want(t, reg, "GET", "/api/herdr/commands?agent=omp&machine="+url.QueryEscape(validMachine), "", "", 200)
	cmds := decodeCmds(t, w.Body.String())
	if len(cmds) != 1 || cmds[0].Name != "skill:ok-skill" || seenMachine.Load() != validMachine {
		t.Fatalf("valid machine %q got cmds=%+v seen=%v", validMachine, cmds, seenMachine.Load())
	}
}

func TestRemoteMachineOfflineTruncatedAndNonZeroDegradeGracefully(t *testing.T) {
	localHome := t.TempDir()
	t.Setenv("HOME", localHome)
	t.Setenv("USERPROFILE", localHome)
	write(t, filepath.Join(localHome, ".omp/agent/skills/local-only/SKILL.md"), "Local only")

	var mode atomic.Int32 // 0=err, 1=truncated, 2=nonzero, 3=ok-with-banner
	var calls atomic.Int32

	s := &Service{
		PaneCwd: func(context.Context, string) (string, bool, error) { return "/home/u/app", true, nil },
		Runtime: &Runtime{
			Router: &CallRouter{Core: &fakeCmdCore{exec: func(machine, line string, timeoutS int) (MachineResult, error) {
				calls.Add(1)
				switch mode.Load() {
				case 0:
					return MachineResult{Code: -1}, errors.New("ssh: connection refused")
				case 1:
					// Has start marker and one item, but truncated before ALMA_CMDS_END\0.
					return MachineResult{
						Code:   0,
						Stdout: []byte("ALMA_CMDS_V1\x00s\x00partial\x00---\ndescription: Truncated\n---\n\x00"),
					}, nil
				case 2:
					// Non-zero exit code (e.g. killed/timeout) must not be trusted or cached.
					return MachineResult{
						Code:   124,
						Stdout: []byte("ALMA_CMDS_V1\x00s\x00partial\x00---\ndescription: Timed out\n---\n\x00ALMA_CMDS_END\x00"),
					}, nil
				default:
					return MachineResult{
						Code:   0,
						Stdout: []byte("banner noise\nALMA_CMDS_V1\x00s\x00recovered\x00---\ndescription: Back online\n---\n\x00ALMA_CMDS_END\x00trailing"),
					}, nil
				}
			}}},
		},
	}
	reg := router.New("")
	s.Register(reg)

	// Offline, truncated, and non-zero exits all degrade to empty and are NEVER cached.
	for _, m := range []int32{0, 1, 2} {
		mode.Store(m)
		w := want(t, reg, "GET", "/api/herdr/commands?agent=omp&pane="+url.QueryEscape("hc:box/t2"), "", "", 200)
		if got := strings.TrimSpace(w.Body.String()); got != `{"commands":[]}` {
			t.Fatalf("mode=%d returned %s, want empty commands", m, got)
		}
	}

	// Machine comes back online immediately: previous failures must not be cached.
	mode.Store(3)
	w2 := want(t, reg, "GET", "/api/herdr/commands?agent=omp&pane="+url.QueryEscape("hc:box/t2"), "", "", 200)
	cmds := decodeCmds(t, w2.Body.String())
	if len(cmds) != 1 || cmds[0].Name != "skill:recovered" || cmds[0].Description != "Back online" {
		t.Fatalf("expected recovery after errors, got %+v (calls=%d)", cmds, calls.Load())
	}
	if calls.Load() != 4 {
		t.Fatalf("expected 4 exec calls (3 uncached failures + 1 success), got %d", calls.Load())
	}

	// Nil machineExec (herdr-core not running) also degrades gracefully to empty commands.
	sNoCore := &Service{
		PaneCwd: func(context.Context, string) (string, bool, error) { return "/home/u/app", true, nil },
	}
	regNoCore := router.New("")
	sNoCore.Register(regNoCore)
	w3 := want(t, regNoCore, "GET", "/api/herdr/commands?agent=omp&pane="+url.QueryEscape("hc:box/t2"), "", "", 200)
	if got := strings.TrimSpace(w3.Body.String()); got != `{"commands":[]}` {
		t.Fatalf("nil machineExec returned %s, want empty commands", got)
	}
}

func TestRemoteMachineSingleFlightCancellationAndTTL(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var execCalls atomic.Int32

	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	var nowMu sync.Mutex
	s := &Service{
		PaneCwd: func(context.Context, string) (string, bool, error) { return "/home/u/app", true, nil },
		Runtime: &Runtime{
			Router: &CallRouter{Core: &fakeCmdCore{exec: func(machine, line string, timeoutS int) (MachineResult, error) {
				execCalls.Add(1)
				close(started)
				<-release
				// Simulate a slow SSH exec taking 12s (> remoteCommandsTTL): completion time
				// must anchor the TTL so the immediately following request hits cache.
				nowMu.Lock()
				now = now.Add(12 * time.Second)
				nowMu.Unlock()
				return MachineResult{
					Code:   0,
					Stdout: []byte("ALMA_CMDS_V1\x00s\x00shared\x00---\ndescription: Shared flight\n---\n\x00ALMA_CMDS_END\x00"),
				}, nil
			}}},
		},
		now: func() time.Time {
			nowMu.Lock()
			defer nowMu.Unlock()
			return now
		},
	}
	reg := router.New("")
	s.Register(reg)

	// Caller 1 starts the single-flight request, then cancels its context mid-flight.
	ctx1, cancel1 := context.WithCancel(context.Background())
	done1 := make(chan []decodedCmd, 1)
	go func() {
		req := httptest.NewRequest(http.MethodGet, "/api/herdr/commands?agent=omp&pane="+url.QueryEscape("hc:slow/t1"), nil).WithContext(ctx1)
		rt := reg.Lookup(req)
		rw := httptest.NewRecorder()
		if err := rt.Handler(rw, req, nil, false); err != nil {
			t.Errorf("caller 1 err: %v", err)
		}
		done1 <- decodeCmds(t, rw.Body.String())
	}()

	<-started

	// Caller 2 joins the same in-flight request.
	done2 := make(chan []decodedCmd, 1)
	go func() {
		req := httptest.NewRequest(http.MethodGet, "/api/herdr/commands?agent=omp&pane="+url.QueryEscape("hc:slow/t1"), nil)
		rt := reg.Lookup(req)
		rw := httptest.NewRecorder()
		if err := rt.Handler(rw, req, nil, false); err != nil {
			t.Errorf("caller 2 err: %v", err)
		}
		done2 <- decodeCmds(t, rw.Body.String())
	}()

	// Let caller 2 register on the shared flight, then cancel caller 1.
	time.Sleep(20 * time.Millisecond)
	cancel1()

	select {
	case cmds1 := <-done1:
		if len(cmds1) != 0 {
			t.Fatalf("cancelled caller 1 got %+v, want empty", cmds1)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled caller 1 did not unblock promptly")
	}

	// Release the single-flight exec: caller 2 must still receive the result.
	close(release)
	select {
	case cmds2 := <-done2:
		if len(cmds2) != 1 || cmds2[0].Name != "skill:shared" {
			t.Fatalf("caller 2 got %+v, want [skill:shared]", cmds2)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("caller 2 did not finish")
	}

	// Immediate follow-up (even after the 12s slow exec) must hit cache (only 1 exec total).
	w3 := want(t, reg, "GET", "/api/herdr/commands?agent=omp&pane="+url.QueryEscape("hc:slow/t1"), "", "", 200)
	if cmds3 := decodeCmds(t, w3.Body.String()); len(cmds3) != 1 || cmds3[0].Name != "skill:shared" {
		t.Fatalf("cached follow-up got %+v", cmds3)
	}
	if execCalls.Load() != 1 {
		t.Fatalf("expected 1 single-flight exec call, got %d", execCalls.Load())
	}
}

func TestRemoteMachineCacheEvictionBounded(t *testing.T) {
	s := &Service{
		PaneCwd: func(context.Context, string) (string, bool, error) { return "", true, nil },
		Runtime: &Runtime{
			Router: &CallRouter{Core: &fakeCmdCore{exec: func(machine, line string, timeoutS int) (MachineResult, error) {
				return MachineResult{
					Code:   0,
					Stdout: []byte("ALMA_CMDS_V1\x00ALMA_CMDS_END\x00"),
				}, nil
			}}},
		},
	}
	reg := router.New("")
	s.Register(reg)

	for i := 0; i < remoteCommandsMaxCache+20; i++ {
		target := fmt.Sprintf("/api/herdr/commands?agent=omp&machine=box%d", i)
		_ = want(t, reg, "GET", target, "", "", 200)
	}
	s.remoteCommands.mu.Lock()
	size := len(s.remoteCommands.runs)
	s.remoteCommands.mu.Unlock()
	if size > remoteCommandsMaxCache {
		t.Fatalf("remoteCommands cache grew to %d, want <= %d", size, remoteCommandsMaxCache)
	}
}

func TestRemoteMachineOtherAgentsAndConcurrency(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses /bin/sh to simulate POSIX SSH remote machine")
	}

	remoteHome := t.TempDir()
	repo := filepath.Join(t.TempDir(), "repo")
	sub := filepath.Join(repo, "pkg", "app")
	write(t, filepath.Join(repo, ".git/HEAD"), "ref: refs/heads/main\n")
	write(t, filepath.Join(repo, ".agents/skills/repo-wide/SKILL.md"), "---\ndescription: Repo skill\n---\n")
	write(t, filepath.Join(sub, ".agents/skills/sub-skill/SKILL.md"), "---\ndescription: Sub skill\n---\n")
	write(t, filepath.Join(remoteHome, ".pi/agent/skills/pi-own/SKILL.md"), "---\ndescription: Pi skill\n---\n")
	write(t, filepath.Join(remoteHome, ".codex/prompts/plan.md"), "---\ndescription: Make a plan\n---\n")
	write(t, filepath.Join(remoteHome, ".codex/skills/lint/SKILL.md"), "---\ndescription: Codex lint\n---\n")
	write(t, filepath.Join(sub, ".claude/agents/rev.md"), "---\nname: code-reviewer\ndescription: Reviews code\n---\n")
	write(t, filepath.Join(remoteHome, ".gemini/config/skills/agy-s/SKILL.md"), "---\ndescription: Agy skill\n---\n")

	s := &Service{
		PaneCwd: func(context.Context, string) (string, bool, error) { return sub, true, nil },
		Runtime: &Runtime{
			Router: &CallRouter{Core: &fakeCmdCore{exec: shExecWithHome(t, remoteHome)}},
		},
	}
	reg := router.New("")
	s.Register(reg)

	// pi: discovers own + ancestors up to .git.
	piCmds := decodeCmds(t, want(t, reg, "GET", "/api/herdr/commands?agent=pi&pane="+url.QueryEscape("hc:linux/t1"), "", "", 200).Body.String())
	piNames := strings.Join(cmdNames(piCmds), ",")
	if !strings.Contains(piNames, "skill:pi-own") || !strings.Contains(piNames, "skill:sub-skill") || !strings.Contains(piNames, "skill:repo-wide") {
		t.Fatalf("remote pi skills = %q", piNames)
	}

	// codex prompts + mentions skills.
	codexPrompts := decodeCmds(t, want(t, reg, "GET", "/api/herdr/commands?agent=codex&pane="+url.QueryEscape("hc:linux/t1"), "", "", 200).Body.String())
	if len(codexPrompts) != 1 || codexPrompts[0].Name != "prompts:plan" {
		t.Fatalf("remote codex prompts = %+v", codexPrompts)
	}
	codexMentions := decodeCmds(t, want(t, reg, "GET", "/api/herdr/commands?kind=mentions&agent=codex&pane="+url.QueryEscape("hc:linux/t1"), "", "", 200).Body.String())
	cmNames := strings.Join(cmdNames(codexMentions), ",")
	if !strings.Contains(cmNames, "sub-skill") || !strings.Contains(cmNames, "repo-wide") || !strings.Contains(cmNames, "lint") {
		t.Fatalf("remote codex mention skills = %q", cmNames)
	}

	// claude mentions: project agent + builtins.
	claudeMentions := decodeCmds(t, want(t, reg, "GET", "/api/herdr/commands?kind=mentions&agent=claude&pane="+url.QueryEscape("hc:linux/t1"), "", "", 200).Body.String())
	clNames := strings.Join(cmdNames(claudeMentions), ",")
	if !strings.Contains(clNames, "code-reviewer") || !strings.Contains(clNames, "Explore") {
		t.Fatalf("remote claude agents = %q", clNames)
	}

	// agy: global skills + project .agents skills.
	agyCmds := decodeCmds(t, want(t, reg, "GET", "/api/herdr/commands?agent=agy&pane="+url.QueryEscape("hc:linux/t1"), "", "", 200).Body.String())
	agyNames := strings.Join(cmdNames(agyCmds), ",")
	if !strings.Contains(agyNames, "agy-s") || !strings.Contains(agyNames, "repo-wide") {
		t.Fatalf("remote agy commands = %q", agyNames)
	}

	// Concurrent -race check across multiple remote requests.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = want(t, reg, "GET", "/api/herdr/commands?agent=pi&pane="+url.QueryEscape("hc:linux/t1"), "", "", 200)
		}()
	}
	wg.Wait()
}
