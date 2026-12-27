package herdrtranscript

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// openCodex is a Codex process a test's scan sees.
type openCodex struct {
	argv, env string
	open      []string
	started   time.Time
}

// scanOpenCodexes is ScanCodexProcesses over these processes, all started at
// started.
func scanOpenCodexes(t *testing.T, goos string, started time.Time, procs []openCodex) []CodexProcess {
	t.Helper()
	proc := filepath.Join(t.TempDir(), "proc")
	write := func(rel, text string) {
		p := filepath.Join(proc, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("stat", "btime "+strconv.FormatInt(started.Unix(), 10)+"\n")
	var pids, lsof, ps strings.Builder
	for i, c := range procs {
		pid := strconv.Itoa(100 + i)
		at := c.started
		if at.IsZero() {
			at = started
		}
		pids.WriteString(pid + "\n")
		lsof.WriteString("p" + pid + "\n")
		ps.WriteString("  " + pid + " " + at.UTC().Format("Mon Jan _2 15:04:05 2006") + "     " + c.argv + " " + c.env + "\n")
		write(pid+"/cmdline", strings.ReplaceAll(c.argv, " ", "\x00")+"\x00")
		write(pid+"/environ", c.env+"\x00")
		write(pid+"/stat", procStat(pid, "codex", strconv.FormatInt(at.Sub(started).Milliseconds()/10, 10)))
		for n, file := range c.open {
			lsof.WriteString("n" + file + "\n")
			fd := filepath.Join(proc, pid, "fd", strconv.Itoa(n))
			if err := os.MkdirAll(filepath.Dir(fd), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(file, fd); err != nil {
				t.Fatal(err)
			}
		}
	}
	return ScanCodexProcesses(CodexScan{GOOS: goos, Proc: proc, Zone: time.UTC, Run: func(name string, _ ...string) string {
		return map[string]string{"pgrep": pids.String(), "lsof": lsof.String(), "ps": ps.String()}[name]
	}})
}

// A Codex pane whose rollout the managed daemon holds open, beside Codex
// Desktop at work in the same folder (issue #170).
func TestCodexPaneBesideExternalCodex(t *testing.T) {
	const (
		ownID   = "01a18dc8-bc13-7761-8ba1-d864c3c68b4c"
		otherID = "01a18dc8-bc13-7761-8ba1-d864c3c68b4d"
		tui     = "/opt/homebrew/bin/codex resume " + ownID
		daemon  = "/u/.codex/bin/codex app-server --listen unix:// --managed-daemon"
		desktop = "/Applications/Codex.app/Contents/Resources/codex app-server"
		pane    = "HERDR_PANE_ID=w1:a"
	)
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	started := now.Add(-20 * time.Minute)
	for _, c := range []struct {
		name string
		// otherBegan is when the folder's other thread began.
		otherBegan time.Time
		procs      func(own, other, elsewhere string) []openCodex
		moves      bool
	}{
		{"older thread Codex Desktop has open", now.Add(-time.Hour), func(own, other, elsewhere string) []openCodex {
			// Desktop's newest open rollout is another folder's.
			return []openCodex{{argv: tui, env: pane}, {argv: daemon, env: pane, open: []string{own}}, {argv: desktop, env: "HOME=/u", open: []string{other, elsewhere}}}
		}, false},
		{"thread Codex Desktop began since", now.Add(-5 * time.Minute), func(own, other, elsewhere string) []openCodex {
			return []openCodex{{argv: tui, env: pane}, {argv: daemon, env: pane, open: []string{own}}, {argv: desktop, env: "HOME=/u", open: []string{other, elsewhere}}}
		}, false},
		{"thread the pane's daemon has open", now.Add(-time.Hour), func(own, other, _ string) []openCodex {
			return []openCodex{{argv: tui, env: pane}, {argv: daemon, env: pane, open: []string{own, other}}}
		}, true},
		{"thread a daemon started outside herdr has open", now.Add(-time.Hour), func(own, other, _ string) []openCodex {
			return []openCodex{{argv: tui, env: pane}, {argv: daemon, env: "HOME=/u", open: []string{own, other}}}
		}, true},
		{"thread the pane's own process has open too", now.Add(-time.Hour), func(_, other, _ string) []openCodex {
			return []openCodex{{argv: tui, env: pane, open: []string{other}}, {argv: desktop, env: "HOME=/u", open: []string{other}}}
		}, true},
	} {
		for _, goos := range []string{"darwin", "linux"} {
			t.Run(c.name+"/"+goos, func(t *testing.T) {
				keepSeenHomes(t)
				home := t.TempDir()
				rollout := func(id, cwd string, began, written time.Time) string {
					dir := filepath.Join(home, ".codex", "sessions", began.Format("2006"), began.Format("01"), began.Format("02"))
					if err := os.MkdirAll(dir, 0o755); err != nil {
						t.Fatal(err)
					}
					file := filepath.Join(dir, "rollout-"+began.Format("2006-01-02T15-04-05")+"-"+id+".jsonl")
					meta := `{"type":"session_meta","payload":{"id":"` + id + `","cwd":"` + cwd + `","timestamp":"` + began.Format(time.RFC3339) + `","originator":"codex-tui","source":"vscode"}}` + "\n"
					if err := os.WriteFile(file, []byte(meta), 0o644); err != nil {
						t.Fatal(err)
					}
					if err := os.Chtimes(file, written, written); err != nil {
						t.Fatal(err)
					}
					return file
				}
				own := rollout(ownID, "/w", now.Add(-2*time.Hour), now.Add(-10*time.Minute))
				other := rollout(otherID, "/w", c.otherBegan, now.Add(-time.Second))
				elsewhere := rollout("elsewhere", "/else", now.Add(-time.Minute), now.Add(-time.Minute))
				procs := scanOpenCodexes(t, goos, started, c.procs(own, other, elsewhere))
				f := NewCodexSessionFinder(CodexSessionFinderDeps{
					Home:      home,
					Now:       func() float64 { return float64(now.UnixMilli()) },
					Processes: func() ([]CodexProcess, error) { return procs, nil },
					Threads:   func() ([]CodexThread, error) { return nil, nil },
					Zone:      time.UTC,
				})
				// The message was just sent: the pane works, its rollout not yet written.
				got := f.Find([]CodexPane{{PaneID: "w1:a", Agent: "codex", Cwd: "/w", Status: "working", Session: &CodexPaneSession{Agent: "codex", Value: ownID}}}, nil, nil, nil)
				var want []Named
				if c.moves {
					want = []Named{{PaneID: "w1:a", SessionID: otherID}}
				}
				if len(got) != len(want) || (len(want) > 0 && !reflect.DeepEqual(got, want)) {
					t.Fatalf("got %+v, want %+v", got, want)
				}
			})
		}
	}
}

// A new, still empty Codex tab beside another client's active session in the
// same folder stays unbound (issue #373). The other client's rollout is held
// open by a Codex outside herdr (Paseo's app-server) or by another pane's
// Codex; a plain new process must not take it just because it was written
// since the tab's Codex started.
func TestCodexNewEmptyPaneBesideHeldRollout(t *testing.T) {
	const (
		otherID = "01a18dc8-bc13-7761-8ba1-d864c3c68b4d"
		tui     = "/opt/homebrew/bin/codex --no-daemon"
		paseo   = "/opt/homebrew/bin/codex app-server"
		tab     = "HERDR_PANE_ID=w1:b"
		other   = "HERDR_PANE_ID=w1:a"
	)
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	base := now.Add(-12 * time.Hour)
	tabStarted := now.Add(-time.Minute)
	for _, c := range []struct {
		name       string
		otherBegan time.Time
		panes      []CodexPane
		procs      func(otherRollout, elsewhereRollout string) []openCodex
		want       []Named
	}{
		{
			name:       "external client holds the active rollout",
			otherBegan: now.Add(-11 * time.Hour),
			panes:      []CodexPane{{PaneID: "w1:b", Agent: "codex", Cwd: "/w"}},
			procs: func(otherRollout, _ string) []openCodex {
				return []openCodex{
					{argv: tui, env: tab, started: tabStarted},
					{argv: paseo, env: "HOME=/u", open: []string{otherRollout}, started: base},
				}
			},
			want: nil,
		},
		{
			name:       "external client holds a rollout begun after the empty tab",
			otherBegan: now.Add(-30 * time.Second),
			panes:      []CodexPane{{PaneID: "w1:b", Agent: "codex", Cwd: "/w"}},
			procs: func(otherRollout, _ string) []openCodex {
				return []openCodex{
					{argv: tui, env: tab, started: tabStarted},
					{argv: paseo, env: "HOME=/u", open: []string{otherRollout}, started: base},
				}
			},
			want: nil,
		},
		{
			name:       "another pane's Codex holds the rollout",
			otherBegan: now.Add(-11 * time.Hour),
			panes: []CodexPane{
				{PaneID: "w1:a", Agent: "codex", Cwd: "/w"},
				{PaneID: "w1:b", Agent: "codex", Cwd: "/w"},
			},
			procs: func(otherRollout, _ string) []openCodex {
				return []openCodex{
					{argv: tui, env: other, open: []string{otherRollout}, started: now.Add(-2 * time.Hour)},
					{argv: tui, env: tab, started: tabStarted},
				}
			},
			want: []Named{{PaneID: "w1:a", SessionID: otherID}},
		},
		{
			name:       "another pane's Codex not in the tab list holds the rollout",
			otherBegan: now.Add(-11 * time.Hour),
			panes:      []CodexPane{{PaneID: "w1:b", Agent: "codex", Cwd: "/w"}},
			procs: func(otherRollout, _ string) []openCodex {
				return []openCodex{
					{argv: tui, env: other, open: []string{otherRollout}, started: now.Add(-2 * time.Hour)},
					{argv: tui, env: tab, started: tabStarted},
				}
			},
			want: nil,
		},
		{
			name:       "an unheld old rollout is still a picker resume",
			otherBegan: now.Add(-11 * time.Hour),
			panes:      []CodexPane{{PaneID: "w1:b", Agent: "codex", Cwd: "/w"}},
			procs: func(_, elsewhereRollout string) []openCodex {
				return []openCodex{
					{argv: tui, env: tab, started: tabStarted},
					{argv: paseo, env: "HOME=/u", open: []string{elsewhereRollout}, started: base},
				}
			},
			want: []Named{{PaneID: "w1:b", SessionID: otherID}},
		},
	} {
		for _, goos := range []string{"darwin", "linux"} {
			t.Run(c.name+"/"+goos, func(t *testing.T) {
				keepSeenHomes(t)
				home := t.TempDir()
				rollout := func(id, cwd string, began, written time.Time) string {
					dir := filepath.Join(home, ".codex", "sessions", began.Format("2006"), began.Format("01"), began.Format("02"))
					if err := os.MkdirAll(dir, 0o755); err != nil {
						t.Fatal(err)
					}
					file := filepath.Join(dir, "rollout-"+began.Format("2006-01-02T15-04-05")+"-"+id+".jsonl")
					meta := `{"type":"session_meta","payload":{"id":"` + id + `","cwd":"` + cwd + `","timestamp":"` + began.Format(time.RFC3339) + `","originator":"codex-tui","source":"vscode"}}` + "\n"
					if err := os.WriteFile(file, []byte(meta), 0o644); err != nil {
						t.Fatal(err)
					}
					if err := os.Chtimes(file, written, written); err != nil {
						t.Fatal(err)
					}
					return file
				}
				otherRollout := rollout(otherID, "/w", c.otherBegan, now.Add(-time.Second))
				elsewhereRollout := rollout("elsewhere", "/else", now.Add(-time.Minute), now.Add(-time.Minute))
				procs := scanOpenCodexes(t, goos, base, c.procs(otherRollout, elsewhereRollout))
				f := NewCodexSessionFinder(CodexSessionFinderDeps{
					Home:      home,
					Now:       func() float64 { return float64(now.UnixMilli()) },
					Processes: func() ([]CodexProcess, error) { return procs, nil },
					Threads:   func() ([]CodexThread, error) { return nil, nil },
					Zone:      time.UTC,
				})
				got := f.Find(c.panes, nil, nil, nil)
				if len(got) != len(c.want) || (len(c.want) > 0 && !reflect.DeepEqual(got, c.want)) {
					t.Fatalf("got %+v, want %+v", got, c.want)
				}
			})
		}
	}
}
