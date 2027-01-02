package herdr

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// A GUI core can keep a holder from a login session that is no longer the
// current one: an sshd Background session, or the session of a GUI login
// that was later reset by logout or a WindowServer restart — RepairLost-
// Session's two cases. hello and machine.exec describe the core, never the
// shell an agent will inherit. Only consider a retired holder, not ordinary
// upgrade handovers.
//
// A kept shell still runs in that stale login session, so agents started in
// it keep failing to reach the macOS Keychain. Hand it to hc by having the
// idle shell replace itself with a disposable sh: the hangup makes hc reopen
// the same address under the current holder, whose login session is healthy.
//
// Compare launchd audit session ids: the kernel assigns one per login
// session, `ps -o sess` reads a process's id without touching a stale
// session, and a mismatch means the shell's login session differs from the
// current holder's regardless of why. Matching ids mean the old holder only
// lost an upgrade handover and its terminals are healthy, so leave them.
func shellCtx(pid int) (ppid, sess int, ok bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/bin/ps", "-p", strconv.Itoa(pid), "-o", "ppid=", "-o", "sess=").Output()
	if err != nil {
		return 0, 0, false
	}
	fields := strings.Fields(string(out))
	if len(fields) < 2 {
		return 0, 0, false
	}
	ppid, err1 := strconv.Atoi(fields[0])
	sess, err2 := strconv.Atoi(fields[1])
	if err1 != nil || err2 != nil || ppid <= 1 {
		return 0, 0, false
	}
	return ppid, sess, true
}

var launchdAsid = regexp.MustCompile(`(?m)^\s*asid = (\d+)`)

// holderSess reads the audit session id the current holder runs in from
// launchd, in the same domain as a shell's `ps -o sess` value.
var holderSess = func() (float64, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	info, err := exec.CommandContext(ctx, "/bin/launchctl", "print", "gui/"+strconv.Itoa(os.Getuid())).CombinedOutput()
	m := launchdAsid.FindSubmatch(info)
	if err != nil || m == nil {
		return 0, false
	}
	asid, err := strconv.ParseFloat(string(m[1]), 64)
	if err != nil {
		return 0, false
	}
	return asid, true
}

func (s *CoreSource) retiredSession(pane string, t *jsonx.Object, ctxOf func(int) (int, int, bool)) (float64, bool) {
	if MachineOf(pane) != "" || t.Val("state") != "live" || t.Val("keep") != true ||
		fgPid(t) <= 1 || numOf(t, "pid") != float64(fgPid(t)) || !IsShellTerminal(t) || IsRestingTerminal(t) {
		return 0, false
	}
	parent, sess, ok := ctxOf(fgPid(t))
	if !ok {
		return 0, false
	}
	status, err := s.client.Call("server.status", obj(), 2*time.Second)
	if err != nil {
		return 0, false
	}
	holders, _ := val(objOf(status), "holders").([]any)
	for _, entry := range holders {
		h := objOf(entry)
		// The shell must sit under the retired holder, or the handoff line
		// would be typed into a terminal owned by some other holder.
		if val(h, "current") != false || numOf(h, "pid") != float64(parent) {
			continue
		}
		hello, err := s.client.Call("hello", obj(), 2*time.Second)
		if err != nil || val(objOf(val(objOf(hello), "login_session")), "gui") != true {
			return 0, false
		}
		asid, ok := holderSess()
		// A matching session id means the shell is healthy in the current
		// login session and this holder only lost an upgrade handover.
		if !ok || float64(sess) == asid {
			return 0, false
		}
		return asid, true
	}
	return 0, false
}

// Use hc's keep recovery on demand, at the same settled prompt where
// agent.start would type. Never signal a PID from RPC, a running agent,
// a nested shell or a whole holder. The shell only replaces itself while its
// own audit session still differs from the current holder's, re-checking the
// precondition at type time, so an upgrade handover that raced this decision
// is left alone. A hangup of that sh makes hc reopen the same address on its
// GUI holder.
func handoffLine(t *jsonx.Object, asid float64) string {
	pid := fgPid(t)
	argv := restShell(t)
	if len(argv) == 0 {
		return ""
	}
	sess := strconv.FormatFloat(asid, 'f', -1, 64)
	switch programName(argv[0]) {
	case "bash", "sh", "zsh", "dash", "ksh":
		return fmt.Sprintf(` [ "$$" = %d ] && [ "$(/bin/ps -o sess= -p $$ 2>/dev/null)" -ne %s ] && [ -z "$(jobs -p)" ] && exec /bin/sh -c 'kill -HUP $$'`, pid, sess)
	case "fish":
		return fmt.Sprintf(` test "$fish_pid" = %d; and test (/bin/ps -o sess= -p $fish_pid) -ne %s; and not jobs -q; and exec /bin/sh -c 'kill -HUP $$'`, pid, sess)
	}
	return ""
}

func (s *CoreSource) handoffShell(pane string, t *jsonx.Object, ctxOf func(int) (int, int, bool)) (*jsonx.Object, error) {
	asid, stranded := s.retiredSession(pane, t, ctxOf)
	if !stranded {
		return t, nil
	}
	unavailable := &RPCError{Code: "invalid_state", Message: "pane " + coreID(pane) + " is not an available shell: waiting for a macOS desktop terminal"}
	line := handoffLine(t, asid)
	now, err := s.shellNow(pane, false)
	if line == "" || err != nil || fgPid(now) != fgPid(t) || numOf(now, "pid") != float64(fgPid(t)) || now.Val("keep") != true ||
		!IsShellTerminal(now) || IsRestingTerminal(now) || s.Claude.AgentOf(now) != "" {
		return nil, unavailable
	}
	if err := s.typeInto(pane, line+"\r", now); err != nil {
		return nil, err
	}
	for waited := 0; waited < 12_000; waited += 250 {
		s.sleep(250)
		next, err := s.shellNow(pane, false)
		if err != nil || fgPid(next) <= 1 || fgPid(next) == fgPid(t) || numOf(next, "pid") != float64(fgPid(next)) {
			continue
		}
		// The replacement must sit under the current holder, in the current
		// holder's login session, not under any other holder.
		ppid, sess, ok := ctxOf(fgPid(next))
		status, err := s.client.Call("server.status", obj(), 2*time.Second)
		current := objOf(val(objOf(status), "holder"))
		if err != nil || current == nil || numOf(current, "pid") <= 1 || !ok ||
			numOf(current, "pid") != float64(ppid) || float64(sess) != asid ||
			!IsShellTerminal(next) || IsRestingTerminal(next) || s.Claude.AgentOf(next) != "" {
			return nil, unavailable
		}
		if err := s.waitForPrompt(pane, 8_000); err != nil {
			return nil, err
		}
		ready, err := s.shellNow(pane, false)
		if err != nil || fgPid(ready) != fgPid(next) || !IsShellTerminal(ready) || s.Claude.AgentOf(ready) != "" {
			return nil, unavailable
		}
		return ready, nil
	}
	return nil, unavailable
}
