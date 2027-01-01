package herdrtranscript

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// holders starts n processes that each hold files open on fds 3 and up,
// and returns their pids; the files are kept open by the test too.
func holders(tb testing.TB, n int, files []string) []string {
	tb.Helper()
	var open []*os.File
	for _, f := range files {
		h, err := os.Open(f)
		if err != nil {
			tb.Fatal(err)
		}
		open = append(open, h)
	}
	var pids []string
	for range n {
		cmd := exec.Command("/bin/sleep", "60")
		cmd.ExtraFiles = open
		if err := cmd.Start(); err != nil {
			tb.Fatal(err)
		}
		tb.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
		pids = append(pids, strconv.Itoa(cmd.Process.Pid))
	}
	tb.Cleanup(func() {
		for _, h := range open {
			h.Close()
		}
	})
	return pids
}

// lsofFiles is lsof's -F output as pid → "fd name" lines, only the
// descriptors that are files (by lsof's t field) and only processes with
// one.
func lsofFiles(text string, files map[string]bool) map[string][]string {
	out := map[string][]string{}
	pid, fd, typ := "", "", ""
	for _, line := range strings.Split(text, "\n") {
		if line == "" {
			continue
		}
		switch line[0] {
		case 'p':
			pid = line[1:]
		case 'f':
			fd, typ = line[1:], ""
		case 't':
			typ = line[1:]
		case 'n':
			if files == nil || files[typ] {
				out[pid] = append(out[pid], fd+" "+line[1:])
			}
		}
	}
	return out
}

// TestLsofOpenFilesLikeLsof: what libproc gives is what lsof prints of
// the same processes' files, and the agy and Codex scans read the same
// from both: rollouts, presence locks, a folder, a device; a process gone
// and one not the user's give nothing.
func TestLsofOpenFilesLikeLsof(t *testing.T) {
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skip("no lsof")
	}
	root := t.TempDir()
	var files []string
	mk := func(rel string) string {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		files = append(files, p)
		return p
	}
	mk(".codex/sessions/2026/12/20/rollout-2026-12-20T10-00-00-0199aaaa-0000-7000-8000-000000000001.jsonl")
	mk(".codex/sessions/2026/12/20/rollout-2026-12-20T11-00-00-0199aaaa-0000-7000-8000-000000000002.jsonl")
	mk(".gemini/antigravity-cli/presence/3F2504E0-4F89-11D3-9A0C-0305E82C3301.lock")
	mk(".gemini/antigravity-cli/conversation_summaries.db")
	mk("with space/and,comma.txt")
	mk(".pi/agent/sessions/--work-p--/2026-12-20T10-00-00-000Z_0199aaaa-0000-7000-8000-000000000003.jsonl")
	files = append(files, filepath.Join(root, ".codex/sessions"), "/dev/null")
	pids := holders(t, 3, files)
	gone := exec.Command("/usr/bin/true")
	gone.Run()
	all := append(append([]string{}, pids...), strconv.Itoa(os.Getpid()), strconv.Itoa(gone.Process.Pid), "1")
	list := strings.Join(all, ",")

	ours, ok := LsofOpenFiles([]string{"-a", "-p", list, "-d", "0-999", "-Fpn"})
	if !ok {
		t.Fatal("libproc read failed")
	}
	raw, _ := exec.Command("lsof", "-a", "-p", list, "-d", "0-999", "-Fpftn").Output()
	want := lsofFiles(string(raw), map[string]bool{"REG": true, "DIR": true, "CHR": true, "BLK": true, "FIFO": true, "LINK": true})
	got := lsofFiles(ours, nil)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("libproc:\n%v\nlsof:\n%v", got, want)
	}
	for _, p := range pids {
		if len(got[p]) < len(files) {
			t.Fatalf("pid %s: %d files", p, len(got[p]))
		}
	}
	if len(got["1"]) > 0 || len(got[strconv.Itoa(gone.Process.Pid)]) > 0 {
		t.Fatal("files of launchd or a gone process")
	}

	// The scans' reading of the two.
	plain, _ := exec.Command("lsof", "-a", "-p", list, "-d", "0-999", "-Fpn").Output()
	at := func(string) float64 { return 0 }
	if a, b := ParseLsofPresence(ours, at), ParseLsofPresence(string(plain), at); !reflect.DeepEqual(a, b) || len(a) != len(pids)+1 {
		t.Fatalf("presence: %v vs lsof %v", a, b)
	}
	if a, b := ParseLsofRollouts(ours, nil), ParseLsofRollouts(string(plain), nil); !reflect.DeepEqual(a, b) || len(a) != len(pids)+1 {
		t.Fatalf("rollouts: %v vs lsof %v", a, b)
	}

	// The held Pi session's form: every numbered descriptor, after lsof's
	// cwd and txt lines.
	piArgs := []string{"-nP", "-Fpn", "-p", list}
	oursPi, ok := LsofOpenFiles(piArgs)
	if !ok {
		t.Fatal("libproc read failed")
	}
	rawPi, _ := exec.Command("lsof", "-nP", "-Fpftn", "-p", list).Output()
	wantPi := lsofFiles(string(rawPi), map[string]bool{"REG": true, "DIR": true, "CHR": true, "BLK": true, "FIFO": true, "LINK": true})
	for pid, lines := range wantPi {
		var numbered []string
		for _, l := range lines {
			if fd, _, _ := strings.Cut(l, " "); fd != "" && fd[0] >= '0' && fd[0] <= '9' {
				numbered = append(numbered, l)
			}
		}
		if numbered == nil {
			delete(wantPi, pid)
		} else {
			wantPi[pid] = numbered
		}
	}
	if got := lsofFiles(oursPi, nil); !reflect.DeepEqual(got, wantPi) {
		t.Fatalf("libproc:\n%v\nlsof:\n%v", got, wantPi)
	}
	plainPi, _ := exec.Command("lsof", piArgs...).Output()
	home, _ := filepath.EvalSymlinks(root)
	for _, p := range all {
		pid, _ := strconv.ParseFloat(p, 64)
		a1, a2, a3 := HeldPiSession(ParseLsofFiles(oursPi).Files(pid), home)
		b1, b2, b3 := HeldPiSession(ParseLsofFiles(string(plainPi)).Files(pid), home)
		if a1 != b1 || a2 != b2 || a3 != b3 {
			t.Fatalf("pid %s held Pi: %q %q %v vs lsof %q %q %v", p, a1, a2, a3, b1, b2, b3)
		}
		if isHolder := p != all[len(all)-1] && p != all[len(all)-2]; isHolder && !a3 {
			t.Fatalf("pid %s: no held Pi session", p)
		}
	}

	for _, args := range [][]string{
		{"-Fpn", "--", files[0]},
		{"-a", "-p", list, "-d", "0-999", "-Fpftn"},
		{"-a", "-p", "x", "-d", "0-999", "-Fpn"},
		{"-a", "-p", list, "-d", "0-99", "-Fpn"},
	} {
		if _, ok := LsofOpenFiles(args); ok {
			t.Errorf("LsofOpenFiles(%q) answered for lsof", args)
		}
	}
}

// TestLsofOpenFilesHighFdPresenceLock verifies that the agy scan form
// (`lsof -nP -Fpn -p <pids>`) discovers presence lock files opened at FD >= 1000
// (e.g. when agy watches thousands of plugin files before starting a new
// conversation), whereas the legacy `-d 0-999` form misses them.
func TestLsofOpenFilesHighFdPresenceLock(t *testing.T) {
	const convID = "4a5b6c7d-1111-4222-8333-444455556666"
	var rl syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl); err == nil && rl.Cur <= 1050 {
		if rl.Max <= 1050 {
			t.Skipf("RLIMIT_NOFILE hard limit %d too low for high-fd test", rl.Max)
		}
		rl.Cur = min(rl.Max, 2048)
		if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &rl); err != nil {
			t.Skipf("cannot raise RLIMIT_NOFILE: %v", err)
		}
	}

	root := t.TempDir()
	lockPath := filepath.Join(root, ".gemini", "antigravity-cli", "presence", convID+".lock")
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lockPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	r1, _, errno := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), syscall.F_DUPFD, 1024)
	_ = f.Close()
	if errno != 0 {
		t.Fatalf("F_DUPFD >= 1024 failed: %v", errno)
	}
	highFd := int(r1)
	syscall.CloseOnExec(highFd)
	t.Cleanup(func() { _ = syscall.Close(highFd) })
	if highFd < 1000 {
		t.Fatalf("expected duplicated fd >= 1000, got %d", highFd)
	}

	pid := strconv.Itoa(os.Getpid())
	at := func(string) float64 { return 0 }

	// The agy scan form must find the lock even at FD >= 1000.
	ours, ok := LsofOpenFiles([]string{"-nP", "-Fpn", "-p", pid})
	if !ok {
		t.Fatal("libproc read failed")
	}
	got := ParseLsofPresence(ours, at)
	if id, found := agyPairGet(got, pid); !found || id != convID {
		t.Fatalf("high-fd presence lock (fd %d) not found by -nP -Fpn -p: got %v, want %s", highFd, got, convID)
	}

	// Confirm the legacy 0-999 form indeed misses this lock (proving the lock only lives at FD >= 1000).
	capped, ok := LsofOpenFiles([]string{"-a", "-p", pid, "-d", "0-999", "-Fpn"})
	if !ok {
		t.Fatal("libproc capped read failed")
	}
	if id, found := agyPairGet(ParseLsofPresence(capped, at), pid); found && id == convID {
		t.Fatalf("expected 0-999 form to miss lock at fd %d, but it found %s", highFd, id)
	}

	// Parity with real lsof when installed.
	if _, err := exec.LookPath("lsof"); err == nil {
		plain, _ := exec.Command("lsof", "-nP", "-Fpn", "-p", pid).Output()
		if want := ParseLsofPresence(string(plain), at); !reflect.DeepEqual(got, want) {
			t.Fatalf("libproc presence %v vs lsof %v", got, want)
		}
	}
}

// BenchmarkAgyLsof is the agy scan's look at a dozen agy processes' files
// (HQ: 13 processes, 1,519 descriptors): lsof run, against libproc. cpu-ms
// is the CPU it costs, lsof's own included.
func BenchmarkAgyLsof(b *testing.B) {
	root := b.TempDir()
	var files []string
	for i := range 100 {
		p := filepath.Join(root, ".gemini", "antigravity-cli", fmt.Sprintf("f%03d.db", i))
		if i == 0 {
			p = filepath.Join(root, ".gemini", "antigravity-cli", "presence", "3f2504e0-4f89-11d3-9a0c-0305e82c3301.lock")
		}
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, nil, 0o644)
		files = append(files, p)
	}
	list := strings.Join(holders(b, 13, files), ",")
	args := []string{"-nP", "-Fpn", "-p", list}
	cpu := func() time.Duration {
		var self, kids syscall.Rusage
		syscall.Getrusage(syscall.RUSAGE_SELF, &self)
		syscall.Getrusage(syscall.RUSAGE_CHILDREN, &kids)
		return time.Duration(self.Utime.Nano() + self.Stime.Nano() + kids.Utime.Nano() + kids.Stime.Nano())
	}
	run := func(b *testing.B, look func() string) {
		if n := len(ParseLsofPresence(look(), nil)); n != 13 {
			b.Fatalf("found %d", n)
		}
		b.ReportAllocs()
		b.ResetTimer()
		start := cpu()
		for b.Loop() {
			look()
		}
		b.ReportMetric(float64(cpu()-start)/float64(b.N)/1e6, "cpu-ms/op")
	}
	b.Run("lsof", func(b *testing.B) {
		run(b, func() string {
			out, _ := exec.Command("lsof", args...).Output()
			return string(out)
		})
	})
	b.Run("libproc", func(b *testing.B) {
		run(b, func() string {
			out, _ := LsofOpenFiles(args)
			return out
		})
	})
}
