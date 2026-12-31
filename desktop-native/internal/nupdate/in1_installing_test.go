package nupdate

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// An Alma opened while the installer works asks the helper to open it
// again, and goes; every other start goes on.
func TestIn1JoinInstall(t *testing.T) {
	old := in1Alive
	defer func() { in1Alive = old }()
	in1Alive = func(pid int) bool { return pid == 42 }
	cache := filepath.Join(t.TempDir(), "[cache]")
	target := filepath.Join(t.TempDir(), "Alma")
	work := filepath.Join(cache, ".Alma.update-7")
	mark := filepath.Join(work, in1File)
	must(t, os.MkdirAll(work, 0o755))
	put := func(s string) {
		t.Helper()
		os.Remove(filepath.Join(work, "relaunch"))
		must(t, os.WriteFile(mark, []byte(s), 0o644))
	}
	check := func(what string, want bool) {
		t.Helper()
		if got := JoinInstall(cache, target); got != want {
			t.Fatalf("%s: JoinInstall = %v", what, got)
		}
		if _, err := os.Stat(filepath.Join(work, "relaunch")); (err == nil) != want {
			t.Fatalf("%s: relaunch marker: %v", what, err)
		}
	}
	check("staged, not installing", false)
	put("42|" + target)
	check("installing", true)
	put("41|" + target)
	check("the helper is gone", false)
	put("42|" + target + "-2")
	check("another Alma's install", false)
	put("")
	check("an unfinished marker", false)
	put("42|" + target)
	must(t, os.Chtimes(mark, time.Now(), time.Now().Add(-time.Hour)))
	check("a marker from before a power cut", false)
	put("42|" + target)
	t.Setenv(in1DoneEnv, "1")
	check("opened by the helper", false)
	if os.Getenv(in1DoneEnv) != "" {
		t.Fatal("the variable reaches the server")
	}
	check("the next start", true)
}

// The real helper: Alma is opened by hand while the installer runs. It
// goes, the installer finishes, and Alma comes up once, by itself.
func TestIn1HelperOpensAfterInstall(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("PowerShell helper")
	}
	self, err := os.Executable()
	must(t, err)
	bin, err := os.ReadFile(self)
	must(t, err)
	dir := t.TempDir()
	target, work := filepath.Join(dir, "Alma"), filepath.Join(dir, ".Alma.update-1")
	must(t, os.MkdirAll(filepath.Join(target, "alma-server", "go"), 0o755))
	must(t, os.MkdirAll(work, 0o755))
	// The new server is read by another program for a moment after the
	// install; Alma opens once it is free.
	srv, err := os.OpenFile(filepath.Join(target, "alma-server", "go", "alma-server.exe"), os.O_CREATE|os.O_RDWR, 0o755)
	must(t, err)
	defer srv.Close()
	marker, exe := filepath.Join(dir, "reopened"), filepath.Join(target, "Alma.bat")
	must(t, os.WriteFile(exe, []byte("@echo [%ALMA_AFTER_UPDATE%]>>\""+marker+"\"\r\n"), 0o644))
	inst := filepath.Join(work, "alma-next.exe")
	must(t, os.WriteFile(inst, bin, 0o755))
	must(t, os.WriteFile(filepath.Join(work, ge1GateFile), nil, 0o644))
	must(t, os.WriteFile(filepath.Join(work, ge1QuitFile), nil, 0o644)) // quit, not "Restart to update"
	script := filepath.Join(work, "install.ps1")
	must(t, os.WriteFile(script, []byte(k2NSISHelper), 0o644))
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script,
		fmt.Sprint(ge1DeadPid(t)), target, inst, work, exe)
	cmd.Env = append(os.Environ(), "K2_FAKE_INSTALLER=1.1.0")
	must(t, cmd.Start())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	joined := false
	for i := 0; i < 200 && !joined; i++ {
		joined = JoinInstall(dir, target)
		time.Sleep(50 * time.Millisecond)
	}
	if !joined {
		t.Fatal("an Alma opened during the install went on")
	}
	for i := 0; i < 200 && ge1Read(filepath.Join(target, "VERSION")) != "1.1.0"; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(1500 * time.Millisecond)
	if got := ge1Read(marker); got != "" {
		t.Fatalf("Alma opened while its server was in use: %q", got)
	}
	srv.Close()
	select {
	case err := <-done:
		must(t, err)
	case <-time.After(40 * time.Second):
		t.Fatal("the helper did not end")
	}
	for i := 0; i < 60 && ge1Read(marker) == ""; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if got := ge1Read(marker); got != "[1]" {
		t.Fatalf("opened: %q, want once, marked as after an update", got)
	}
	if _, err := os.Stat(work); err == nil {
		t.Error("the work folder is still there")
	}
}
