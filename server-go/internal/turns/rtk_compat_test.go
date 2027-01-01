package turns

import (
	"bytes"
	"context"
	"database/sql"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/nodebridge"
)

func resetRtkCompatForTest(t *testing.T) {
	t.Helper()
	prevIsLinux := rtkIsLinuxAMD64
	prevAVX2 := rtkLinuxAVX2Check
	prevProbe := rtkProbeRun
	prevRewrite := rtkRewriteRun
	t.Cleanup(func() {
		rtkIsLinuxAMD64 = prevIsLinux
		rtkLinuxAVX2Check = prevAVX2
		rtkProbeRun = prevProbe
		rtkRewriteRun = prevRewrite
		rtkCompatMu.Lock()
		clear(rtkBroken)
		clear(rtkWarned)
		clear(rtkProbed)
		rtkCompatMu.Unlock()
		rtkRewriteMu.Lock()
		clear(rtkRewriteCache)
		rtkRewriteOrder = nil
		rtkRewriteMu.Unlock()
	})
	rtkCompatMu.Lock()
	clear(rtkBroken)
	clear(rtkWarned)
	clear(rtkProbed)
	rtkCompatMu.Unlock()
	rtkRewriteMu.Lock()
	clear(rtkRewriteCache)
	rtkRewriteOrder = nil
	rtkRewriteMu.Unlock()
}

func writeFakeRtk(t *testing.T, path string, data []byte, mode os.FileMode, mtime time.Time) {
	t.Helper()
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func TestRtkCPUInfoHasAVX2(t *testing.T) {
	if !cpuinfoHasAVX2("processor\t: 0\nflags\t\t: fpu sse4_2 avx avx2 bmi2\n") {
		t.Fatal("expected avx2 to be detected")
	}
	if cpuinfoHasAVX2("processor\t: 0\nflags\t\t: fpu sse4_2 avx\n") {
		t.Fatal("expected avx-only CPU to report no avx2")
	}
	if cpuinfoHasAVX2("processor\t: 0\nflags\t\t: fpu avx20\n") {
		t.Fatal("expected exact token match for avx2")
	}
	if !cpuinfoHasAVX2("processor\t: 0\nmodel name\t: mystery\n") {
		t.Fatal("expected missing flags line to fail open")
	}
}

func TestRtkCandidateUsableLinuxNoAVX2(t *testing.T) {
	resetRtkCompatForTest(t)
	dir := t.TempDir()
	baseTime := time.Unix(1700000000, 0)
	bundled := filepath.Join(dir, "bundled-rtk")
	system := filepath.Join(dir, "system-rtk")
	nonExec := filepath.Join(dir, "nonexec-rtk")
	writeFakeRtk(t, bundled, []byte("bundled"), 0o755, baseTime)
	writeFakeRtk(t, system, []byte("system-v1"), 0o755, baseTime)
	writeFakeRtk(t, nonExec, []byte("nope"), 0o644, baseTime)

	if runtime.GOOS != "windows" && RtkCandidateUsable(nonExec, false) {
		t.Fatal("expected non-executable binary to be rejected on POSIX")
	}

	var logBuf bytes.Buffer
	prevOut := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(prevOut) })

	rtkIsLinuxAMD64 = func() bool { return true }
	rtkLinuxAVX2Check = func() bool { return false }

	probes := 0
	probeCode := rtkSigillCode
	probeSigill := true
	rtkProbeRun = func(binary string) (int, bool) {
		probes++
		if binary != system {
			t.Fatalf("unexpected probe for %s", binary)
		}
		return probeCode, probeSigill
	}

	// Bundled binary is skipped without spawning and warns once.
	if RtkCandidateUsable(bundled, true) || RtkCandidateUsable(bundled, true) {
		t.Fatal("expected bundled Linux amd64 RTK to be skipped without AVX2")
	}
	if probes != 0 {
		t.Fatalf("expected 0 probes for bundled binary, got %d", probes)
	}
	if got := strings.Count(logBuf.String(), "CPU lacks AVX2 support"); got != 1 {
		t.Fatalf("expected 1 no-AVX2 warning, got %d: %s", got, logBuf.String())
	}

	// Failing system install is probed once and disabled until its file changes.
	if RtkCandidateUsable(system, false) || RtkCandidateUsable(system, false) {
		t.Fatal("expected SIGILL system RTK to be disabled")
	}
	if probes != 1 {
		t.Fatalf("expected 1 probe for failing system RTK, got %d", probes)
	}

	// Replacing the system install updates size/mtime and re-enables probing.
	writeFakeRtk(t, system, []byte("system-v2-fixed"), 0o755, baseTime.Add(time.Minute))
	probeCode, probeSigill = 0, false
	if !RtkCandidateUsable(system, false) || !RtkCandidateUsable(system, false) {
		t.Fatal("expected updated compatible system RTK to be usable")
	}
	if probes != 2 {
		t.Fatalf("expected 2 probes after binary update, got %d", probes)
	}
}

func TestRtkRewriteSigillDisablesAndRecovers(t *testing.T) {
	resetRtkCompatForTest(t)
	dir := t.TempDir()
	baseTime := time.Unix(1700000000, 0)
	bin := filepath.Join(dir, "rtk")
	writeFakeRtk(t, bin, []byte("bad"), 0o755, baseTime)

	calls := 0
	code := rtkSigillCode
	out := ""
	rtkRewriteRun = func(string, string) (int, string) {
		calls++
		return code, out
	}
	cfg := &nodebridge.TurnNativeRtk{Prefix: "'" + bin + "' ", DBPath: "/db", Binary: bin}

	cmd := "git status && echo done"
	if got := rtkApplyFull(cfg, cmd); got != cmd {
		t.Fatalf("expected fallback after SIGILL rewrite, got %q", got)
	}
	if got := rtkApply(cfg, "git status"); got != "git status" {
		t.Fatalf("expected prefix to be disabled after SIGILL, got %q", got)
	}
	if got := rtkApplyFull(cfg, cmd); got != cmd {
		t.Fatalf("expected rewrite to stay disabled, got %q", got)
	}
	if calls != 1 {
		t.Fatalf("expected 1 rewrite call before recovery, got %d", calls)
	}

	// Updating the binary changes identity and confirms SIGILL wasn't cached.
	writeFakeRtk(t, bin, []byte("good-replacement"), 0o755, baseTime.Add(time.Minute))
	code = 0
	out = "rtk git status && echo done\n"
	if got := rtkApplyFull(cfg, cmd); !strings.Contains(got, "rtk() {") {
		t.Fatalf("expected rewrite to recover after binary replacement, got %q", got)
	}
	if calls != 2 {
		t.Fatalf("expected 2 rewrite calls after recovery, got %d", calls)
	}
}

func TestRtkEnabledInDB(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite3", "file:"+filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT)`); err != nil {
		t.Fatal(err)
	}

	if !RtkEnabledInDB(ctx, nil) {
		t.Fatal("nil db should default to enabled")
	}
	if !RtkEnabledInDB(ctx, db) {
		t.Fatal("missing row should default to enabled")
	}

	if _, err := db.Exec(`INSERT INTO app_settings (id, settings_data) VALUES ('default', '{bad json')`); err != nil {
		t.Fatal(err)
	}
	if !RtkEnabledInDB(ctx, db) {
		t.Fatal("unparseable settings should default to enabled")
	}

	if _, err := db.Exec(`UPDATE app_settings SET settings_data = '{"advanced":{"rtkEnabled":false}}' WHERE id = 'default'`); err != nil {
		t.Fatal(err)
	}
	if RtkEnabledInDB(ctx, db) {
		t.Fatal("rtkEnabled=false should disable RTK immediately")
	}

	if _, err := db.Exec(`UPDATE app_settings SET settings_data = '{"advanced":{"rtkEnabled":true}}' WHERE id = 'default'`); err != nil {
		t.Fatal(err)
	}
	if !RtkEnabledInDB(ctx, db) {
		t.Fatal("rtkEnabled=true should enable RTK")
	}
}
