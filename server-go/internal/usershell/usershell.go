// Package usershell is which shell this user's terminals, agents and probes
// run: one answer for all of them. A server started by Docker or by some
// service managers has no $SHELL, and every place used to guess by itself:
// the probe asked bash and found OpenCode, Herdr Core's tabs ran /bin/sh,
// which never read the line that puts it on the PATH (X: @reatlat).
// Node's twin is electron/user-shell.ts.
package usershell

import (
	"context"
	"os"
	"os/exec"
	osuser "os/user"
	"path"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Login is the shell env's SHELL names when a person can use it, else the
// account's, else the system's usual one.
func Login(env string) string { return pick(env, runtime.GOOS, Account, Runs) }

// Repair gives this process, and all it starts, a $SHELL when it has none
// that works. Windows has no such thing.
func Repair() {
	if runtime.GOOS == "windows" {
		return
	}
	was := os.Getenv("SHELL")
	if sh := Login(was); sh != was {
		_ = os.Setenv("SHELL", sh)
	}
}

func pick(env, goos string, account func() string, runs func(string) bool) string {
	if sh := strings.TrimSpace(env); usable(sh) && runs(sh) {
		return sh
	}
	if sh := account(); usable(sh) && runs(sh) {
		return sh
	}
	usual := []string{"/bin/bash", "/usr/bin/bash", "/usr/local/bin/bash"}
	if goos == "darwin" {
		usual = append([]string{"/bin/zsh"}, usual...)
	}
	for _, sh := range usual {
		if runs(sh) {
			return sh
		}
	}
	return "/bin/sh"
}

// usable: a path, and not what a service's account has so that nobody signs
// in with it.
func usable(sh string) bool {
	if !path.IsAbs(sh) {
		return false
	}
	switch path.Base(sh) {
	case "nologin", "false", "true":
		return false
	}
	return true
}

// Runs: file is a program this computer can run.
func Runs(file string) bool {
	fi, err := os.Stat(file)
	return err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0
}

// Account is the login shell the account database holds ("" unknown).
func Account() string { return account() }

var account = sync.OnceValue(func() string {
	u, err := osuser.Current()
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if runtime.GOOS == "darwin" { // os.userInfo().shell: the directory's UserShell
		out, err := exec.CommandContext(ctx, "/usr/bin/dscl", ".", "-read", "/Users/"+u.Username, "UserShell").Output()
		if err != nil {
			return ""
		}
		if f := strings.Fields(string(out)); len(f) == 2 && f[0] == "UserShell:" && path.IsAbs(f[1]) {
			return f[1]
		}
		return ""
	}
	if b, err := os.ReadFile("/etc/passwd"); err == nil {
		if sh := passwdShell(string(b), u.Uid); sh != "" {
			return sh
		}
	}
	// An account of the company's directory is not in the file.
	out, err := exec.CommandContext(ctx, "getent", "passwd", u.Uid).Output()
	if err != nil {
		return ""
	}
	return passwdShell(string(out), u.Uid)
})

// passwdShell is the shell field of uid's /etc/passwd line.
func passwdShell(passwd, uid string) string {
	for _, line := range strings.Split(passwd, "\n") {
		f := strings.Split(strings.TrimSpace(line), ":")
		if len(f) == 7 && f[2] == uid && path.IsAbs(f[6]) {
			return f[6]
		}
	}
	return ""
}
