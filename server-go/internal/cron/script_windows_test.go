//go:build windows

package cron

import (
	"context"
	"testing"
	"time"
)

func pidAlive(int) bool { return false }

func TestWindowsScriptCodesAndTimeLimit(t *testing.T) {
	s := &Service{}
	if r := s.runScript(context.Background(), jobScript{command: "Write-Output hi", timeout: 60}); r.output != "hi" {
		t.Fatalf("%+v", r)
	}
	if r := s.runScript(context.Background(), jobScript{command: "exit 2", timeout: 60}); !r.skip {
		t.Fatalf("%+v", r)
	}
	began := time.Now()
	r := s.runScript(context.Background(), jobScript{command: "cmd /c ping -n 60 127.0.0.1", timeout: 3})
	if r.failure == "" || time.Since(began) > 30*time.Second {
		t.Fatalf("%+v after %v", r, time.Since(began))
	}
}
