package turns

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

const rtkSigillCode = 132

var (
	rtkCompatMu sync.Mutex
	rtkBroken   = map[string]string{}
	rtkWarned   = map[string]bool{}
	rtkProbed   = map[string]bool{}

	rtkLinuxAVX2Once sync.Once
	rtkLinuxAVX2Val  bool

	rtkIsLinuxAMD64   = func() bool { return runtime.GOOS == "linux" && runtime.GOARCH == "amd64" }
	rtkLinuxAVX2Check func() bool
	rtkProbeRun       = func(binary string) (int, bool) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, "--version")
		rtkHideWindow(cmd)
		cmd.WaitDelay = 500 * time.Millisecond
		err := cmd.Run()
		if err == nil {
			return 0, false
		}
		if rtkIsSigillErr(err) {
			return rtkSigillCode, true
		}
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode(), false
		}
		return -1, false
	}
)

func cpuinfoHasAVX2(data string) bool {
	sawFlags := false
	for _, line := range strings.Split(data, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(strings.ToLower(k)) != "flags" {
			continue
		}
		sawFlags = true
		for _, tok := range strings.Fields(v) {
			if tok == "avx2" {
				return true
			}
		}
	}
	return !sawFlags
}

func rtkLinuxAVX2() bool {
	if rtkLinuxAVX2Check != nil {
		return rtkLinuxAVX2Check()
	}
	rtkLinuxAVX2Once.Do(func() {
		b, err := os.ReadFile("/proc/cpuinfo")
		if err != nil {
			rtkLinuxAVX2Val = true
			return
		}
		rtkLinuxAVX2Val = cpuinfoHasAVX2(string(b))
	})
	return rtkLinuxAVX2Val
}

func rtkBinaryIdentity(binary string) string {
	st, err := os.Stat(binary)
	if err != nil {
		return binary
	}
	return fmt.Sprintf("%s\x00%d\x00%d", binary, st.Size(), st.ModTime().UnixNano())
}

func rtkWarnOnce(identity, reason, msg string) {
	key := identity + "\x00" + reason
	rtkCompatMu.Lock()
	already := rtkWarned[key]
	if !already {
		rtkWarned[key] = true
	}
	rtkCompatMu.Unlock()
	if !already {
		log.Print(msg)
	}
}

// MarkRtkBinaryBroken disables binary (keyed by path, size, and mtime) so
// subsequent Bash calls skip RTK until the binary is replaced or updated.
func MarkRtkBinaryBroken(binary, reason string) {
	if binary == "" {
		return
	}
	id := rtkBinaryIdentity(binary)
	rtkCompatMu.Lock()
	rtkBroken[id] = reason
	delete(rtkProbed, id)
	rtkCompatMu.Unlock()

	rtkRewriteMu.Lock()
	clear(rtkRewriteCache)
	rtkRewriteOrder = nil
	rtkRewriteMu.Unlock()

	rtkWarnOnce(id, reason, fmt.Sprintf("[rtk] Disabling RTK binary (%s) after %s; falling back to original commands until the binary changes.", binary, reason))
}

// RtkBinaryDisabled reports whether binary has already failed probing or
// exited with SIGILL for its current path, size, and mtime.
func RtkBinaryDisabled(binary string) bool {
	if binary == "" {
		return false
	}
	id := rtkBinaryIdentity(binary)
	rtkCompatMu.Lock()
	_, disabled := rtkBroken[id]
	rtkCompatMu.Unlock()
	return disabled
}

// RtkCandidateUsable checks whether an RTK candidate exists, is executable,
// has not been disabled, and is compatible with the host CPU on Linux x86_64.
// Bundled Linux x86_64 builds are skipped without spawning when AVX2 is absent;
// system installs are probed once with `--version` per binary identity.
func RtkCandidateUsable(binary string, bundled bool) bool {
	st, err := os.Stat(binary)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	if runtime.GOOS != "windows" && st.Mode()&0o111 == 0 {
		return false
	}
	if RtkBinaryDisabled(binary) {
		return false
	}
	if rtkIsLinuxAMD64() && !rtkLinuxAVX2() {
		id := rtkBinaryIdentity(binary)
		if bundled {
			rtkWarnOnce(id, "no-avx2", fmt.Sprintf("[rtk] Skipping bundled Linux x86_64 RTK (%s): CPU lacks AVX2 support; falling back to compatible system RTK or original commands.", binary))
			return false
		}
		rtkCompatMu.Lock()
		probed, seen := rtkProbed[id]
		rtkCompatMu.Unlock()
		if seen {
			return probed
		}
		code, sigill := rtkProbeRun(binary)
		if sigill || code != 0 {
			reason := "probe failed"
			if sigill {
				reason = "SIGILL"
			}
			MarkRtkBinaryBroken(binary, reason)
			return false
		}
		rtkCompatMu.Lock()
		rtkProbed[id] = true
		rtkCompatMu.Unlock()
	}
	return true
}

// RtkEnabledInDB matches server.ts's live check: settings.advanced.rtkEnabled !== false
// (no row, or an unreadable/unparseable row: enabled).
func RtkEnabledInDB(ctx context.Context, db *sql.DB) bool {
	if db == nil {
		return true
	}
	var raw sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT settings_data FROM app_settings WHERE id = 'default'`).Scan(&raw); err != nil || !raw.Valid || raw.String == "" {
		return true
	}
	v, err := jsonx.Parse([]byte(raw.String))
	if err != nil {
		return true
	}
	o, _ := jsonx.AsObject(v)
	if o == nil {
		return true
	}
	adv, _ := jsonx.AsObject(o.Val("advanced"))
	if adv == nil {
		return true
	}
	return adv.Val("rtkEnabled") != false
}
