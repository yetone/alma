//go:build !windows

package acpsession

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/ai/acp"
)

// The parts of a shell agent. Its $1 is a file of the test's; got reads one
// request and adds it to $1.got.
const (
	shGot         = `f=$1; got() { read -r l; printf '%s\n' "$l" >> "$f.got"; }; `
	shInitialized = `got; echo '{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":1,"agentCapabilities":{}}}'; `
	shOffersAuth  = `got; echo '{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":1,"agentCapabilities":{},"authMethods":[{"id":"key"}]}}'; `
	shStubborn    = "trap '' TERM; " // before the child starts, which then ignores it too
	shChild       = `/bin/sleep 60 >/dev/null 2>&1 & echo $$ $! > "$f"; `
	shHang        = "got; wait; /bin/sleep 60"
)

func shAgent(t *testing.T, script, file string) *ModelAgent {
	t.Helper()
	a, err := ModelSpawn(ModelSpawnOptions{})(SpawnRequest{Command: "/bin/sh", Args: []string{"-c", shGot + script, "agent", file},
		Cwd: t.TempDir(), Config: SessionConfig{AuthMethodID: "key"}})
	if err != nil {
		t.Fatal(err)
	}
	agent := a.(*ModelAgent)
	t.Cleanup(func() { DisposeAgent(agent.Pid(), agent.Close, DisposeDeps{Immediate: true}) })
	return agent
}

// shPids is what shChild wrote: the agent's pid and its child's.
func shPids(t *testing.T, file string) map[string]int {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	tree := map[string]int{}
	for i, f := range strings.Fields(string(b)) {
		pid, err := strconv.Atoi(f)
		if err != nil || pid <= 1 {
			t.Fatalf("pids %q", b)
		}
		tree[[]string{"the agent", "its child"}[i]] = pid
	}
	t.Cleanup(func() {
		for _, pid := range tree {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	if len(tree) != 2 {
		t.Fatalf("pids %q", b)
	}
	return tree
}

// waitGone waits for the end of tree, longer than the grace of 2 s.
func waitGone(t *testing.T, tree map[string]int) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		for who, pid := range tree {
			if syscall.Kill(pid, 0) == syscall.ESRCH {
				delete(tree, who)
			}
		}
		if len(tree) == 0 {
			return
		}
	}
	t.Errorf("still running: %v", tree)
}

// An agent that fails its start leaves nothing running, as one that got
// further does not. Nobody disposes the first: the thread keeps its session,
// and its next call starts another agent.
func TestFailedStartEndsTree(t *testing.T) {
	timedOut := func(err error) bool { return errors.Is(err, context.DeadlineExceeded) }
	refused := func(err error) bool {
		var re *acp.RequestError
		return errors.As(err, &re) && re.Code == -32000
	}
	exited := func(err error) bool {
		var ex *acp.ExitedError
		return errors.As(err, &ex) && ex.Code == 3
	}
	const (
		refuse0 = `got; echo '{"jsonrpc":"2.0","id":0,"error":{"code":-32000,"message":"no"}}'; wait; /bin/sleep 60`
		refuse1 = `got; echo '{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"no"}}'; wait; /bin/sleep 60`
	)
	for _, c := range []struct {
		name, script, method string // method: the request it fails at
		failed               func(error) bool
	}{
		{"both ignore SIGTERM, hangs in session/new", shStubborn + shChild + shInitialized + shHang, acp.MethodSessionNew, timedOut},
		{"both ignore SIGTERM, hangs in initialize", shStubborn + shChild + shHang, acp.MethodInitialize, timedOut},
		{"both ignore SIGTERM, refuses initialize", shStubborn + shChild + refuse0, acp.MethodInitialize, refused},
		{"both ignore SIGTERM, hangs in authenticate", shStubborn + shChild + shOffersAuth + shHang, acp.MethodAuthenticate, timedOut},
		{"both ignore SIGTERM, refuses authenticate", shStubborn + shChild + shOffersAuth + refuse1, acp.MethodAuthenticate, refused},
		{"ends on SIGTERM, hangs in session/new", shChild + shInitialized + shHang, acp.MethodSessionNew, timedOut},
		{"ends on SIGTERM, hangs in initialize", shChild + shHang, acp.MethodInitialize, timedOut},
		{"ends on SIGTERM, hangs in authenticate", shChild + shOffersAuth + shHang, acp.MethodAuthenticate, timedOut},
		{"exits in initialize", shChild + "got; exit 3", acp.MethodInitialize, exited},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			file := filepath.Join(t.TempDir(), "pids")
			agent := shAgent(t, c.script, file)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_, err := agent.Model().InitSession(ctx, nil)
			tree := shPids(t, file)
			if !c.failed(err) {
				t.Errorf("error %v", err)
			}
			got, _ := os.ReadFile(file + ".got")
			requests := strings.Split(strings.TrimSpace(string(got)), "\n")
			if last := requests[len(requests)-1]; !strings.Contains(last, `"method":"`+c.method+`"`) {
				t.Errorf("last request %s, want %s", last, c.method)
			}
			if c.method == acp.MethodSessionNew {
				NewManager(ManagerDeps{}).DisposeLoose(agent)
			}
			waitGone(t, tree)
		})
	}
}

// After a failed start the same model starts another agent, which outlives
// the end of the first.
func TestFailedStartConnectsAgain(t *testing.T) {
	file := filepath.Join(t.TempDir(), "pids")
	agent := shAgent(t, `if [ ! -e "$f" ]; then `+shStubborn+shChild+shHang+"; fi; "+shInitialized+
		`got; echo '{"jsonrpc":"2.0","id":1,"result":{"sessionId":"second"}}'; got; echo '{"jsonrpc":"2.0","id":2,"result":{}}'; got`, file)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := agent.Model().InitSession(ctx, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("first start: %v", err)
	}
	first := shPids(t, file)
	ctx, cancel = context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := agent.Model().InitSession(ctx, nil); err != nil || agent.AgentSessionID() != "second" {
		t.Fatalf("second start: session %q, %v", agent.AgentSessionID(), err)
	}
	waitGone(t, first)
	time.Sleep(200 * time.Millisecond) // what else the first one's end does
	if err := agent.Model().SetMode(ctx, "any"); err != nil {
		t.Errorf("the second agent does not answer: %v", err)
	}
}

// The pid of an agent that has ended can be another process's: that one, its
// group and its children are not signalled, at once or after the grace, and
// on Windows it is not given to taskkill.
func TestFailedStartSparesReusedPid(t *testing.T) {
	notReused := func(int) []ProcessInfo { return []ProcessInfo{{Pid: 1}} }
	reused := func(pid int) []ProcessInfo {
		return []ProcessInfo{{Pid: pid, Ppid: 1, Pgid: pid}, {Pid: pid + 1, Ppid: pid, Pgid: pid}}
	}
	const holdsStderr = "/bin/sleep 2 & exit 3" // Exited waits for that
	for _, c := range []struct {
		name, goos, script string
		table              func(pid int) []ProcessInfo
	}{
		{"reused after the list", "linux", "exit 3", notReused},
		{"reused before the list", "linux", "exit 3", reused},
		{"reused before the list, stderr open", "linux", holdsStderr, reused},
		{"windows", "windows", "exit 3", notReused},
		{"windows, stderr open", "windows", holdsStderr, notReused},
	} {
		p, err := acp.SpawnProcess("/bin/sh", []string{"-c", c.script}, t.TempDir(), os.Environ(), io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			p.Stdin.Close()
			p.Stdout.Close()
			<-p.Exited
		})
		waitGone(t, map[string]int{"the agent": p.PID})
		if c.script == holdsStderr {
			select {
			case <-p.Exited:
				t.Fatalf("%s: stderr is closed", c.name)
			default:
			}
		} else {
			<-p.Exited
		}
		var signalled []int
		var ran [][]string
		var later []func()
		cleanups := 0
		endFailedStart(p, func() { cleanups++ }, DisposeDeps{GOOS: c.goos,
			ListProcesses: func() []ProcessInfo { return c.table(p.PID) },
			Run:           func(argv []string) { ran = append(ran, argv) },
			KillDeps: KillDeps{
				Signal: func(pid int, _ Signal) error { signalled = append(signalled, pid); return nil },
				After:  func(_ time.Duration, f func()) { later = append(later, f) },
			}})
		if cleanups != 1 { // the next start does not wait for the grace
			t.Errorf("%s: %d cleanups on return", c.name, cleanups)
		}
		for _, f := range later {
			f()
		}
		if cleanups != 1 { // a second one would end the next start's agent
			t.Errorf("%s: %d cleanups after the grace", c.name, cleanups)
		}
		if len(signalled) > 0 || len(ran) > 0 {
			t.Errorf("%s: pid %d is gone; signalled %v, ran %v", c.name, p.PID, signalled, ran)
		}
	}
}

// Without a process list, so without its group, an agent that ignores SIGTERM
// is still killed.
func TestFailedStartKillsAgentWithoutList(t *testing.T) {
	p, err := acp.SpawnProcess("/bin/sh", []string{"-c", "trap '' TERM; echo; exec /bin/sleep 60"}, t.TempDir(), os.Environ(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = p.Process.Kill()
		p.Stdin.Close()
		p.Stdout.Close()
	})
	if _, err := p.Stdout.Read(make([]byte, 1)); err != nil { // it ignores SIGTERM now
		t.Fatal(err)
	}
	endFailedStart(p, func() { _ = p.Kill() }, DisposeDeps{GOOS: "linux",
		ListProcesses: func() []ProcessInfo { return nil },
		KillDeps:      KillDeps{Signal: osSignal, After: func(_ time.Duration, f func()) { f() }}})
	waitGone(t, map[string]int{"the agent": p.PID})
}
