package sidecar

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// bz1Server points the launch at a copy of the test binary (the fake
// server) and returns it held open for writing, as an installer holds it.
func bz1Server(t *testing.T) *os.File {
	t.Helper()
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("a program open for writing starts here")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	name := "alma-server"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	exe := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(exe, b, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(exe, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	t.Setenv("ALMA_SERVER_CMD", exe)
	t.Setenv("SIDECAR_FAKE_SERVER", "1")
	t.Setenv("ALMA_DATA_DIR", t.TempDir())
	return f
}

// The server's program is still being written when Alma starts: Alma waits
// for it instead of giving up (X: @hydracide).
func TestBz1StartWaitsForABusyProgram(t *testing.T) {
	f := bz1Server(t)
	freed := make(chan time.Time, 1)
	time.AfterFunc(1200*time.Millisecond, func() {
		f.Close()
		freed <- time.Now()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, err := StartWith(ctx, Options{Port: fa6FreePort(24310)})
	if err != nil {
		t.Fatalf("the start gave up on a file in use: %v", err)
	}
	defer s.Stop()
	select {
	case <-freed:
	default:
		t.Fatal("the server started from a file still being written")
	}
	if !Healthy(ctx, s.BaseURL) {
		t.Fatal("not healthy")
	}
}

// A file that stays in use is reported, with the system's reason.
func TestBz1StartGivesUp(t *testing.T) {
	bz1Server(t)
	old := bz1Wait
	bz1Wait = 600 * time.Millisecond
	defer func() { bz1Wait = old }()
	_, err := StartWith(context.Background(), Options{Port: fa6FreePort(24330)})
	if !bz1Busy(err) || !strings.Contains(err.Error(), "start alma-server") {
		t.Fatalf("err = %v", err)
	}
	if bz1Busy(errors.New("x")) || bz1Busy(os.ErrNotExist) {
		t.Fatal("not every failure is a busy file")
	}
}
