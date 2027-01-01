package herdr

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/inbox"
)

// InboxPR is the pull request of the branch an agent works on, when it waits
// for the user. pending is one whose checks still run. ok is false when it
// could not be asked for: what was known of it stands.
func (s *Service) InboxPR(ctx context.Context, pane, cwd string) (pr *inbox.PR, pending, ok bool) {
	if cwd == "" || !PRsEnabled() {
		return nil, false, true
	}
	var p *herdrPR
	if name := (&InboxPane{ID: pane}).Computer(); name != "" {
		// The folder is that computer's: one of the same name here is another.
		if p, ok = s.farPRs.of(name, cwd, s.ExecOn); !ok {
			return nil, false, false
		}
	} else {
		p = s.prs.forFolder(ctx, cwd)
	}
	if p == nil || p.state != "OPEN" || p.draft {
		return nil, false, true
	}
	need := prNeed(p)
	if need == "" {
		return nil, true, true
	}
	return &inbox.PR{Number: p.number, URL: p.url, Title: p.title, Need: need, Head: p.head}, false, true
}

// farPRs is the pull requests of folders on other computers, each asked for
// once for the chats that share it.
type farPRs struct {
	mu   sync.Mutex
	seen map[string]*farPREntry
}

type farPREntry struct {
	at   time.Time
	done chan struct{}
	pr   *herdrPR
	ok   bool
}

const farPRKeep = 45 * time.Second

func (f *farPRs) of(machine, cwd string, exec func(machine, line string, timeoutS int) ([]byte, error)) (*herdrPR, bool) {
	key := machine + "\x00" + cwd
	f.mu.Lock()
	for k, e := range f.seen {
		if time.Since(e.at) > farPRKeep {
			delete(f.seen, k)
		}
	}
	e := f.seen[key]
	if e != nil {
		f.mu.Unlock()
		<-e.done
		return e.pr, e.ok
	}
	e = &farPREntry{at: time.Now(), done: make(chan struct{})}
	if f.seen == nil {
		f.seen = map[string]*farPREntry{}
	}
	f.seen[key] = e
	f.mu.Unlock()
	defer close(e.done)
	if out, err := exec(machine, farPRScript(cwd), 25); err == nil {
		e.pr, e.ok = readFarPR(out)
	}
	return e.pr, e.ok
}

// farPRScript prints "PR <branch>" and gh's answer, or "PR" alone where the
// folder has none: gone, no repository, or on its main branch, as branchOfGit
// has it.
func farPRScript(cwd string) string {
	return `PATH="$PATH:$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin"; export PATH
b=; m=
if cd ` + machineShq(cwd) + ` 2>/dev/null; then
b=$(git rev-parse --abbrev-ref HEAD 2>/dev/null)
m=$(git symbolic-ref --short -q refs/remotes/origin/HEAD 2>/dev/null); m=${m#origin/}
fi
[ -n "$m" ] || case "$b" in main|master) b=;; esac
if [ -z "$b" ] || [ "$b" = HEAD ] || [ "$b" = "$m" ]; then echo PR
else echo "PR $b"; GH_PROMPT_DISABLED=1 gh pr view "$b" --json ` + prFields + ` 2>&1; fi
exit 0`
}

func readFarPR(out []byte) (*herdrPR, bool) {
	// A login shell may have said something first.
	text := append([]byte("\n"), out...)
	at := bytes.Index(text, []byte("\nPR"))
	if at < 0 {
		return nil, false
	}
	line, body, _ := strings.Cut(string(text[at+1:]), "\n")
	branch := strings.TrimSpace(strings.TrimPrefix(line, "PR"))
	if branch == "" {
		return nil, true
	}
	for _, l := range strings.Split(body, "\n") {
		if strings.HasPrefix(l, "{") {
			pr := parsePR(l, branch)
			return pr, pr != nil
		}
	}
	return nil, ghPlainRe.MatchString(body) || ghAuthRe.MatchString(body) || strings.Contains(body, "not found")
}

func prNeed(p *herdrPR) string {
	switch {
	case p.checks == "failure":
		return "fail"
	case p.mergeable == "CONFLICTING":
		return "conflict"
	case p.review == "CHANGES_REQUESTED":
		return "changes"
	case p.checks == "pending":
		return ""
	case p.review == "APPROVED":
		return "merge"
	}
	return "review"
}
