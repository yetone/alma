package sidecar

import (
	"context"
	"errors"
	"log"
	"runtime"
	"syscall"
	"time"
)

// bz1Wait is how long a server's program held by another process is waited
// for: an installer still writing it, or an antivirus reading the new file
// (X: @hydracide). One refused start used to be the end: "The Alma server
// didn't start" until Alma was opened again.
var bz1Wait = 30 * time.Second

// bz1Busy reports whether a start failed only because the file is in use.
func bz1Busy(err error) bool {
	var e syscall.Errno
	if !errors.As(err, &e) {
		return false
	}
	if runtime.GOOS == "windows" {
		return e == 32 || e == 33 // ERROR_SHARING_VIOLATION, ERROR_LOCK_VIOLATION
	}
	return e == 26 // ETXTBSY; syscall has no name for it in the wasm build
}

// bz1Spawn is fa6Spawn that waits for a program in use.
func (s *Server) bz1Spawn(ctx context.Context, l *Launch, opts Options) (<-chan struct{}, error) {
	var until time.Time
	for {
		exited, err := s.fa6Spawn(l, opts)
		if err == nil || !bz1Busy(err) {
			return exited, err
		}
		switch now := time.Now(); {
		case until.IsZero():
			log.Printf("backend: %v; waiting for the file", err)
			until = now.Add(bz1Wait)
		case now.After(until):
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}
