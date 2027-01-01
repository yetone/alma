package server

// G292: the Windows shell (electron/shellDetector.ts getShellInfo) in Go,
// so an idle Windows turn's prompt body carries turn-prompt.ts shellFact()
// instead of waking Node for it (every send on Windows did). Kill switch
// ALMA_NODE_WIN_SHELL=1: the prompt body is Node's, as before.

import (
	"context"
	"database/sql"
	"os"
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/winshell"
)

// nodeGetenvFold is process.env[k] of the Node child on Windows, whose
// variable names are case-insensitive (PATH reads Path).
func (s *Server) nodeGetenvFold(k string) string {
	for i := len(s.nodeEnv) - 1; i >= 0; i-- {
		name, v, ok := strings.Cut(s.nodeEnv[i], "=")
		if ok && strings.EqualFold(name, k) {
			return v
		}
	}
	return ""
}

// Both the prompt and the Bash block read the current saved settings. The
// interactive terminal only uses the original general.windowsShell choice.
func winShellSettings(ctx context.Context, db *sql.DB) (*jsonx.Object, bool) {
	if db == nil {
		return nil, false
	}
	var raw string
	switch err := db.QueryRowContext(ctx, `SELECT settings_data FROM app_settings WHERE id = 'default'`).Scan(&raw); {
	case err == sql.ErrNoRows:
		return nil, true
	case err != nil:
		return nil, false
	}
	v, err := jsonx.Parse([]byte(raw))
	o, _ := jsonx.AsObject(v)
	g, _ := jsonx.AsObject(o.Val("general"))
	return g, err == nil
}

func winToolShell(ctx context.Context, db *sql.DB, env winshell.Env, exists winshell.Exists) (winshell.Info, string) {
	g, ok := winShellSettings(ctx, db)
	if !ok {
		return winshell.Info{}, "the shell on Windows: settings unreadable"
	}
	custom, _ := jsonx.AsObject(g.Val("customAgentShell"))
	if custom.Val("enabled") != true {
		return winshell.Resolve(winshell.Pref(g.Val("windowsShell")), env, exists), ""
	}
	name, _ := custom.Val("path").(string)
	kind, _ := custom.Val("type").(string)
	args, _ := custom.Val("args").([]any)
	file := resolveTerminalShell(&orderedEnv{m: map[string]string{
		"PATH": env("PATH"), "PATHEXT": env("PATHEXT"), "HOME": env("HOME"), "USERPROFILE": env("USERPROFILE"),
	}}, name)
	return winshell.Custom(file, kind, args)
}

// An invalid override still has a prompt fact: chat can explain why Bash
// is unavailable. Only an unreadable settings row needs Node's help.
func (s *Server) winShellFact(ctx context.Context, db *sql.DB, exists winshell.Exists) (*jsonx.Object, string) {
	if os.Getenv("ALMA_NODE_WIN_SHELL") == "1" {
		return nil, "the shell fact on Windows (ALMA_NODE_WIN_SHELL)"
	}
	sh, why := winToolShell(ctx, db, s.nodeGetenvFold, exists)
	if why != "" && sh.Type != "invalid" {
		return nil, why
	}
	o := jsonx.NewObject()
	o.Set("type", sh.Type)
	o.Set("path", sh.Path)
	o.Set("pwsh", winshell.IsPwsh(sh.Path))
	if sh.Custom {
		o.Set("custom", true)
	}
	return o, ""
}

// winShellInfo is getShellInfo() on Windows for the subagent prompt (G298).
func (s *Server) winShellInfo(ctx context.Context) (winshell.Info, bool) {
	if os.Getenv("ALMA_NODE_WIN_SHELL") == "1" {
		return winshell.Info{}, false
	}
	sh, why := winToolShell(ctx, s.DB(), s.nodeGetenvFold, winshell.FileExists)
	return sh, why == "" || sh.Type == "invalid"
}
