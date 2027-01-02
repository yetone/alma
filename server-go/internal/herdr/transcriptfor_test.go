package herdr

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	tfSession = "0b0f1c2e-3d4a-4b5c-8d6e-7f8091a2b3c4"
	tfOther   = "1c1f2d3e-4e5b-4c6d-9e7f-8091a2b3c4d5"
)

func tfPane(agent, kind, value, cwd string) *jsonx.Object {
	p := jsonx.NewObject()
	p.Set("pane_id", "w1:p1")
	p.Set("agent", agent)
	if cwd != "" {
		p.Set("cwd", cwd)
	}
	if kind != "" || value != "" {
		s := jsonx.NewObject()
		s.Set("agent", agent)
		if kind != "" {
			s.Set("kind", kind)
		}
		if value != "" {
			s.Set("value", value)
		}
		p.Set("agent_session", s)
	}
	return p
}

func tfWrite(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// tfLookup is the lookup over one pane in a temp home, nothing from the
// real environment.
func tfLookup(home string, pane *jsonx.Object, remote string) *PaneTranscripts {
	return NewPaneTranscripts(PaneTranscriptsOptions{
		PaneSession: func(id string) *jsonx.Object {
			if pane != nil && id == "w1:p1" {
				return pane
			}
			return nil
		},
		Remote: func(string) string { return remote },
		Home:   home,
		Getenv: func(string) string { return "" },
	})
}

func TestTranscriptForLocal(t *testing.T) {
	home := t.TempDir()

	if got := tfLookup(home, nil, "").For("w1:p1"); got.Code != "pane_not_found" {
		t.Fatalf("no pane = %+v", got)
	}
	if got := tfLookup(home, tfPane("claude", "", "", ""), "").For("w1:p1"); got.Code != "no_agent_session" || got.Detail != nil {
		t.Fatalf("no session = %+v", got)
	}

	// A Codex pane without a session says what was looked at.
	miss := &herdrtranscript.CodexSessionMiss{Cwd: "/w"}
	l := tfLookup(home, tfPane("codex", "", "", ""), "")
	var asked string
	l.o.Explain = func(id string) *herdrtranscript.CodexSessionMiss { asked = id; return miss }
	if got := l.For("w1:p1"); got.Code != "no_agent_session" || got.Detail != miss || asked != "w1:p1" {
		t.Fatalf("codex miss = %+v (asked %q)", got, asked)
	}

	// Claude: the cwd's project folder, else any project, else the
	// folders running Claudes use.
	cwd := "/work/app"
	claude := tfWrite(t, filepath.Join(home, ".claude", "projects", "-work-app", tfSession+".jsonl"))
	got := tfLookup(home, tfPane("claude", "id", tfSession, cwd), "").For("w1:p1")
	if got.Code != "" || got.Path != claude || got.Format != herdrtranscript.Claude || got.SessionID != tfSession {
		t.Fatalf("claude = %+v", got)
	}
	extra := t.TempDir()
	other := tfWrite(t, filepath.Join(extra, "projects", "-elsewhere", tfOther+".jsonl"))
	l = tfLookup(home, tfPane("claude", "id", tfOther, cwd), "")
	if got := l.For("w1:p1"); got.Code != "transcript_not_found" {
		t.Fatalf("claude without the running folders = %+v", got)
	}
	l.o.ClaudeDirs = func() []string { return []string{extra} }
	if got := l.For("w1:p1"); got.Path != other {
		t.Fatalf("claude in a running folder = %+v", got)
	}
	if r := got.Reader(nil); r == nil || r.Path != claude || r.Format != herdrtranscript.Claude {
		t.Fatalf("reader = %+v", r)
	}

	// Codex: the rollout in the home's sessions.
	codex := tfWrite(t, filepath.Join(home, ".codex", "sessions", "2026", "12", "09", "rollout-2026-12-09T10-00-00-"+tfSession+".jsonl"))
	got = tfLookup(home, tfPane("codex", "id", tfSession, ""), "").For("w1:p1")
	if got.Path != codex || got.Format != herdrtranscript.Codex {
		t.Fatalf("codex = %+v", got)
	}

	// pi: by id in its sessions, or a path inside them.
	pi := tfWrite(t, filepath.Join(home, ".pi", "agent", "sessions", "--work--", "2026-12-09_"+tfSession+".jsonl"))
	got = tfLookup(home, tfPane("pi", "id", tfSession, ""), "").For("w1:p1")
	if got.Path != pi || got.Format != herdrtranscript.Pi {
		t.Fatalf("pi = %+v", got)
	}
	resolved, _ := filepath.EvalSymlinks(pi)
	got = tfLookup(home, tfPane("omp", "path", pi, ""), "").For("w1:p1")
	if got.Path != resolved || got.Format != herdrtranscript.Pi || got.SessionID != pi {
		t.Fatalf("pi by path = %+v", got)
	}

	// Not an id, an agent Alma can't read, files that aren't there.
	if got := tfLookup(home, tfPane("claude", "name", "x", ""), "").For("w1:p1"); got.Code != "no_agent_session" {
		t.Fatalf("by name = %+v", got)
	}
	if got := tfLookup(home, tfPane("aider", "id", tfSession, ""), "").For("w1:p1"); got.Code != "unsupported_agent" {
		t.Fatalf("aider = %+v", got)
	}
	for _, agent := range []string{"agy", "opencode", "grok", "codex"} {
		got := tfLookup(home, tfPane(agent, "id", tfOther, ""), "").For("w1:p1")
		if got.Code != "transcript_not_found" || got.Reader(nil) != nil {
			t.Fatalf("%s missing = %+v", agent, got)
		}
	}
	if home := tfLookup(home, nil, "").HomeFor("w1:p1"); home == "" {
		t.Fatal("home")
	}
}

func TestTranscriptForRemote(t *testing.T) {
	home := t.TempDir()
	pane := tfPane("codex", "id", tfSession, "")
	l := tfLookup(home, pane, "mac2/7")
	var asked []string
	l.o.RemoteTranscript = func(address, agent, id string) (string, string, error) {
		asked = append(asked, address+" "+agent+" "+id)
		return "/copies/" + id + ".jsonl", "/Users/far", nil
	}

	// Nothing prepared yet.
	if got := l.For("w1:p1"); got.Code != "transcript_not_found" {
		t.Fatalf("unprepared = %+v", got)
	}
	if got := l.HomeFor("w1:p1"); got != home {
		t.Fatalf("home before = %q", got)
	}
	l.Prepare("w1:p1")
	if len(asked) != 1 || asked[0] != "mac2/7 codex "+tfSession {
		t.Fatalf("asked %v", asked)
	}
	got := l.For("w1:p1")
	if got.Path != "/copies/"+tfSession+".jsonl" || got.Format != herdrtranscript.Codex || got.SessionID != tfSession {
		t.Fatalf("remote codex = %+v", got)
	}
	if got := l.HomeFor("w1:p1"); got != "/Users/far" {
		t.Fatalf("remote home = %q", got)
	}

	// Another session in the pane: the copy is of the old one.
	pane.Val("agent_session").(*jsonx.Object).Set("value", tfOther)
	if got := l.For("w1:p1"); got.Code != "transcript_not_found" {
		t.Fatalf("stale copy = %+v", got)
	}

	// The machine can't be read.
	l.o.RemoteTranscript = func(string, string, string) (string, string, error) { return "", "", ErrRemoteUnavailable }
	l.Prepare("w1:p1")
	if got := l.For("w1:p1"); got.Code != "remote_unavailable" {
		t.Fatalf("unreadable = %+v", got)
	}
	l.o.RemoteTranscript = func(string, string, string) (string, string, error) { return "", "", errors.New("x") }
	l.Prepare("w1:p1")
	if got := l.For("w1:p1"); got.Code != "transcript_not_found" {
		t.Fatalf("not found = %+v", got)
	}

	// Formats by agent; Claude has none of its own.
	for agent, want := range map[string]string{"claude": herdrtranscript.Claude, "agy": "agy", "pi": herdrtranscript.Pi} {
		l := tfLookup(home, tfPane(agent, "id", tfSession, ""), "mac2/7")
		l.o.RemoteTranscript = func(string, string, string) (string, string, error) { return "/c.jsonl", "", nil }
		l.Prepare("w1:p1")
		if got := l.For("w1:p1"); got.Format != want || got.Path != "/c.jsonl" {
			t.Fatalf("%s = %+v", agent, got)
		}
		if got := l.HomeFor("w1:p1"); got != home {
			t.Fatalf("%s home unknown = %q", agent, got)
		}
	}

	// An agent herdr-core doesn't copy, and one without a session.
	l = tfLookup(home, tfPane("opencode", "id", tfSession, ""), "mac2/7")
	l.o.RemoteTranscript = func(string, string, string) (string, string, error) {
		t.Fatal("opencode is not copied")
		return "", "", nil
	}
	l.Prepare("w1:p1")
	if got := l.For("w1:p1"); got.Code != "remote_unavailable" {
		t.Fatalf("remote opencode = %+v", got)
	}
	if got := tfLookup(home, tfPane("codex", "", "", ""), "mac2/7").For("w1:p1"); got.Code != "no_agent_session" {
		t.Fatalf("remote no session = %+v", got)
	}

	// Prepare forgets a copy once the pane has no session to copy.
	l = tfLookup(home, pane, "mac2/7")
	l.o.RemoteTranscript = func(string, string, string) (string, string, error) { return "/c.jsonl", "/h", nil }
	l.Prepare("w1:p1")
	pane.Set("agent_session", nil)
	l.Prepare("w1:p1")
	l.mu.Lock()
	_, kept := l.remote["w1:p1"]
	l.mu.Unlock()
	if kept {
		t.Fatal("copy kept")
	}
}

func TestTranscriptForMirrorsNode(t *testing.T) {
	src := readNodeSource(t, "index.ts")
	for _, line := range []string{
		"this.images = new HerdrImageStore(path.join(options.dataDir, 'images'));",
		"private remoteFiles = new Map<string, { key: string; file: string | null; error: string | null; home: string | null }>();",
		"if (s?.agent === 'opencode' && s.kind === 'id' && s.value) opencodeHistoryCopy(s.value);",
		"if (s?.agent === 'grok' && s.kind === 'id' && s.value) grokHistoryCopy(s.value);",
		"if (!s?.value || s.kind !== 'id' || (s.agent !== 'codex' && s.agent !== 'claude' && s.agent !== 'agy' && s.agent !== 'grok' && !isPiAgent(s.agent))) {",
		"const key = `${s.agent}:${s.value}`;",
		"return (this.remoteAddress(paneId) && this.remoteFiles.get(paneId)?.home) || os.homedir();",
		"if (!s?.value || !s.kind) return { error: this.core?.machineUnreadable(address) ? 'remote_unavailable' : 'no_agent_session' };",
		"if (!known || known.key !== `${s.agent}:${s.value}`) return { error: 'transcript_not_found' };",
		"if (!p) return { error: 'pane_not_found' };",
		"const detail = p.agent !== 'codex' ? null : isCoreId(paneId) ? (this.core?.explainCodex(fromCoreId(paneId)) ?? null) : this.codexSessions.explain(paneId);",
		"const file = findPiTranscript(s.kind, s.value);",
		"if (s.kind !== 'id') return { error: 'no_agent_session' };",
		"const file = findAgyTranscript(s.value) ?? agyHistoryCopy(s.value, agyDataDirs());",
		"const file = opencodeHistoryCopy(s.value);",
		"const file = grokHistoryCopy(s.value);",
		"const file = findCodexTranscript(s.value);",
		"if (s.agent !== 'claude') return { error: 'unsupported_agent' };",
		"findClaudeTranscript(s.value, p.cwd ?? undefined) ?? findClaudeTranscript(s.value, p.cwd ?? undefined, undefined, this.claudeConfigDirsNow());",
		"const format = s.agent === 'codex' ? 'codex' : s.agent === 'agy' ? 'agy' : s.agent === 'grok' ? 'grok' : isPiAgent(s.agent) ? 'pi' : undefined;",
		"const found = this.transcriptFor(paneId);",
		"const st = fs.statSync(found.transcript.path);",
	} {
		if !strings.Contains(src, line) {
			t.Errorf("index.ts no longer has %q", line)
		}
	}
}
