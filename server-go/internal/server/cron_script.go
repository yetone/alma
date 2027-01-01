package server

import (
	"context"
	"errors"
	"log"
	"runtime"

	"github.com/yetone/alma/server-go/internal/cron"
	"github.com/yetone/alma/server-go/internal/turns"
)

// cronScriptShell is cron.Service.ScriptShell: a scheduled task's script
// runs as the Bash tool would run it (the user's shell, its PATH, the alma
// CLI, the stored secrets), in Alma's scratch folder unless the task names
// one.
func (s *Server) cronScriptShell(ctx context.Context, command string) (cron.ScriptShell, error) {
	db := s.DB()
	if db == nil {
		return cron.ScriptShell{}, errors.New("no database")
	}
	win, getenv := runtime.GOOS == "windows", s.nodeGetenv
	if win {
		getenv = s.nodeGetenvFold
	}
	b, why := s.goBashBlockFor(ctx, db, "", win)
	if b == nil {
		return cron.ScriptShell{}, errors.New("no shell for it: " + why)
	}
	// Without them the script still runs, and says itself what it misses.
	if b.Secrets, why = bashSecrets(db, getenv); why != "" {
		log.Printf("[CronService] a script runs without the stored secrets: %s", why)
	}
	file, args, env, text := turns.ScriptSpawn(b, command)
	return cron.ScriptShell{File: file, Args: args, Env: env, Dir: b.ScratchDir, Text: text}, nil
}
