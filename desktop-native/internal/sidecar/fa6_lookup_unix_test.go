//go:build !windows

package sidecar

import (
	"context"
	"testing"
	"time"
)

func TestFa6LookupBlockedInKernel(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	started := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan string, 1)
	go func() {
		done <- fa6BoundedLookup(ctx, func() string {
			close(started)
			<-block
			return "123"
		})
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("scan did not start")
	}
	cancel()
	select {
	case s := <-done:
		if s != "" {
			t.Fatal("cancelled lookup returned a PID")
		}
	case <-time.After(time.Second):
		t.Fatal("caller waited for blocked scan")
	}
	short, stop := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer stop()
	if got := fa6BoundedLookup(short, func() string {
		return "unexpected second scan"
	}); got != "" {
		t.Fatal(got)
	}
}
