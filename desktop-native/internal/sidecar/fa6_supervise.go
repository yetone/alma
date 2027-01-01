package sidecar

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"time"
)

// Origin runs the server inside its main process: it lives and dies with the
// app, an uncaught exception is logged and survived, and quitting stops it.
// The sidecar is a process of its own, so:
//
//   - a server that dies while the app runs is started again (with backoff;
//     the app's sockets reconnect to the same port);
//   - on Windows it runs in a job object that kills it when the app's last
//     handle closes (quit, crash, Task Manager), and Stop ends it at once
//     (os.Interrupt is not supported there: every quit waited 5 s);
//   - on Linux the kernel sends it SIGTERM when the app dies
//     (fa6_tie_linux.go);
//   - on macOS and Linux its pid is kept in userData; a server left by a
//     crashed app is stopped at the next launch instead of being attached to
//     as someone else's (it would never be stopped, and can be a version
//     older than the app after an update).

// fa6Proc is the state of the running process.
type fa6Proc struct {
	done chan struct{} // closed when the process exits
	err  error         // its exit, once done is closed
	job  uintptr       // Windows: the job object
	// fa6_tail.go: the log file the process writes and its size at spawn
	logPath string
	logFrom int64
}

// fa6Spawn starts the server process for l and returns its exit channel.
func (s *Server) fa6Spawn(l *Launch, opts Options) (<-chan struct{}, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping {
		return nil, errors.New("alma-server: stopped")
	}
	cmd := command(l, s.Port, opts)
	logPath, logFrom := fa6OutputFile(cmd)
	done := make(chan struct{})
	if err := fa6StartTied(cmd, done); err != nil {
		close(done)
		return nil, fmt.Errorf("start alma-server (%s): %w", l.Source, err)
	}
	s.cmd = cmd
	s.fa6 = fa6Proc{done: done}
	s.fa6.logPath, s.fa6.logFrom = logPath, logFrom
	s.fa6.job = fa6Contain(cmd.Process.Pid)
	fa6WritePid(s.Port, cmd.Process.Pid, l.Name, os.Getpid())
	p := &s.fa6
	go func() {
		err := cmd.Wait()
		s.mu.Lock()
		p.err = err
		s.mu.Unlock()
		close(done)
	}()
	return done, nil
}

func (s *Server) fa6ExitErr() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fa6.err
}

// fa6ExitOutput is what the process wrote before it exited (fa6_tail.go).
func (s *Server) fa6ExitOutput() string {
	s.mu.Lock()
	path, from := s.fa6.logPath, s.fa6.logFrom
	s.mu.Unlock()
	return fa6OutputSince(path, from)
}

// fa6Stop ends the process; s.mu is held.
func (s *Server) fa6Stop() {
	cmd := s.cmd
	done := s.fa6.done
	job := s.fa6.job
	s.cmd = nil
	s.fa6.job = 0
	s.fa6.done = nil
	if job != 0 {
		fa6TerminateJob(job)
	} else if cmd != nil && cmd.Process != nil {
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			_ = cmd.Process.Kill()
		}
	}
	if done != nil {
		s.mu.Unlock() // the wait goroutine records the exit under s.mu
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			if cmd != nil && cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			select {
			case <-done:
			case <-time.After(2 * time.Second):
			}
		}
		s.mu.Lock()
	}
	fa6CloseJob(job)
	fa6RemovePid(s.Port)
}

// fa6Restarts is how long fa6Supervise waits before each attempt in a row.
var fa6Restarts = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second}

// fa6Supervise starts the server again whenever it exits until Stop.
func (s *Server) fa6Supervise(l *Launch, opts Options, exited <-chan struct{}) {
	attempt := 0
	started := time.Now()
	for {
		<-exited
		s.mu.Lock()
		stopping := s.stopping
		s.mu.Unlock()
		if stopping {
			return
		}
		if time.Since(started) > 5*time.Minute {
			attempt = 0 // it ran for a while: not a crash loop
		}
		wait := fa6Restarts[min(attempt, len(fa6Restarts)-1)]
		attempt++
		log.Printf("alma-server exited (%v); starting it again in %v", s.fa6ExitErr(), wait)
		time.Sleep(wait)
		started = time.Now()
		next, err := s.fa6Spawn(l, opts)
		if err != nil {
			s.mu.Lock()
			stopping := s.stopping
			s.mu.Unlock()
			if stopping {
				return
			}
			log.Printf("alma-server: %v", err)
			closed := make(chan struct{})
			close(closed)
			exited = closed
			continue
		}
		exited = next
		if s.fa6Healthy(next, 60*time.Second) {
			log.Printf("alma-server is back on %s", s.BaseURL)
		}
	}
}

// fa6Healthy waits until the server answers, or exits, or timeout passes
// (then it is killed and so exits).
func (s *Server) fa6Healthy(exited <-chan struct{}, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-exited:
			return false
		case <-time.After(150 * time.Millisecond):
		}
		if Healthy(context.Background(), s.base()) {
			return true
		}
	}
	s.mu.Lock()
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	s.mu.Unlock()
	return false
}
