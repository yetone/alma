//go:build windows

package sidecar

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// TestFa6EnsureUserPath adds a folder to the real user's PATH and puts the
// value (and its type) back afterwards.
func TestFa6EnsureUserPath(t *testing.T) {
	k, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	old, typ, err := k.GetStringValue("Path")
	had := err == nil
	t.Cleanup(func() { // after the deferred Close: its own key
		k, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.SET_VALUE)
		if err != nil {
			t.Errorf("PATH not restored: %v", err)
			return
		}
		defer k.Close()
		switch {
		case !had:
			_ = k.DeleteValue("Path")
		case typ == registry.SZ:
			_ = k.SetStringValue("Path", old)
		default:
			_ = k.SetExpandStringValue("Path", old)
		}
	})
	dir := filepath.Join(t.TempDir(), "Alma", "bin")
	fa6EnsureUserPath(dir)
	fa6EnsureUserPath(dir + `\`) // already there: no second entry
	v, typ2, err := k.GetStringValue("Path")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(strings.ToLower(v), strings.ToLower(dir)); n != 1 {
		t.Fatalf("PATH has %s %d times: %q", dir, n, v)
	}
	if had && (!strings.HasPrefix(v, strings.TrimRight(old, ";")+";") || typ2 != typ) {
		t.Fatalf("PATH %q (type %d), was %q (type %d)", v, typ2, old, typ)
	}
}

// TestFa6CLIWrapperRuns runs the alma.cmd wrapper with a real bun and a
// stand-in CLI, from a bundle path with spaces.
func TestFa6CLIWrapperRuns(t *testing.T) {
	bunExe, err := exec.LookPath("bun.exe")
	if err != nil {
		t.Skip("no bun on PATH")
	}
	bundle := filepath.Join(t.TempDir(), "Program Files", "Alma", "alma-server")
	res := filepath.Join(bundle, "resources")
	for _, d := range []string{"cli", "bun"} {
		if err := os.MkdirAll(filepath.Join(res, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(bunExe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(res, "bun", "bun.exe"), b, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(res, "cli", "alma"), []byte("console.log('args:' + JSON.stringify(process.argv.slice(2)))\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	local := t.TempDir()
	path, content, ok := fa6CLIWrapper(bundle, `C:\nohome`, local, "windows", "")
	if !ok || path != filepath.Join(local, "Alma", "bin", "alma.cmd") {
		t.Fatalf("wrapper %q %v", path, ok)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("cmd", "/c", path, "capture", "--json", "two words").CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != `args:["capture","--json","two words"]` {
		t.Fatalf("output %q", got)
	}
}

// alma.exe is put beside alma.cmd, replaced while it runs, and left alone
// when it is the same.
func TestFa6InstallExe(t *testing.T) {
	bundle, dir := t.TempDir(), t.TempDir()
	if err := fa6InstallExe(bundle, dir); err != nil {
		t.Fatal(err) // a bundle without one
	}
	src := filepath.Join(bundle, "resources", "cli", "bin", "alma.exe")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	// Any program that stays for a moment stands in for the first alma.exe.
	ping, err := os.ReadFile(filepath.Join(os.Getenv("SystemRoot"), "System32", "PING.EXE"))
	if err != nil {
		t.Skip(err)
	}
	if err := os.WriteFile(src, ping, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := fa6InstallExe(bundle, dir); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "alma.exe")
	want := filepath.Join(bundle, "resources", "bun", "bun.exe") + "\r\n" + filepath.Join(bundle, "resources", "cli", "alma") + "\r\n"
	if b, _ := os.ReadFile(filepath.Join(dir, "alma.target")); string(b) != want {
		t.Fatalf("alma.target %q", b)
	}
	running := exec.Command(exe, "-n", "30", "127.0.0.1")
	if err := running.Start(); err != nil {
		t.Skip(err)
	}
	defer running.Wait()
	defer running.Process.Kill()
	if err := os.WriteFile(src, []byte("newer"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := fa6InstallExe(bundle, dir); err != nil {
		t.Fatalf("over a running one: %v", err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "newer" {
		t.Fatal("the old alma.exe stayed")
	}
	_ = running.Process.Kill()
	_ = running.Wait()
	before, _ := os.Stat(exe)
	if err := fa6InstallExe(bundle, dir); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.Stat(exe); !after.ModTime().Equal(before.ModTime()) {
		t.Error("the same alma.exe was written again")
	}
	left, _ := filepath.Glob(filepath.Join(dir, "*.???.*"))
	if len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}
