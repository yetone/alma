package herdr

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// What a server's agents keep in the folders open on it is read by a real
// shell there, and comes back as its past chats.
func TestFarPastReadsTheSessionsThere(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("run by the sh of the computer asked")
	}
	home := t.TempDir()
	app := filepath.Join(home, "it's an app")
	linked := filepath.Join(home, "linked")
	real, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{app, filepath.Join(home, "data")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(home, "data"), linked); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	put := func(path string, ago time.Duration, lines ...string) {
		t.Helper()
		path = filepath.Join(home, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, now.Add(-ago), now.Add(-ago)); err != nil {
			t.Fatal(err)
		}
	}
	name := strings.NewReplacer("/", "-", "'", "-", " ", "-", ".", "-", "_", "-")
	claude := func(folder, id string) string {
		return ".claude/projects/" + name.Replace(folder) + "/" + id + ".jsonl"
	}
	ask := func(s string) string {
		return `{"parentUuid":null,"type":"user","message":{"role":"user","content":` + jsonx.MarshalString(s) + `},"uuid":"u"}`
	}
	id := func(n string) string { return "00000000-0000-4000-8000-00000000000" + n }
	long := strings.Repeat("很长的一段话。\"\\ ", 800)
	put(claude(app, id("1")), time.Hour, `{"type":"user","isMeta":true,"message":{"role":"user","content":"a note"}}`, ask("Fix the build"))
	put(claude(app, id("2")), 2*time.Hour, `{"type":"user","entrypoint":"sdk-cli","message":{"role":"user","content":"a program's"}}`)
	put(claude(app, id("3")), 3*time.Hour, ask(long))
	put(claude(app, id("4")), 90*24*time.Hour, ask("too old"))
	put(claude(filepath.Join(real, "data"), id("5")), 4*time.Hour, ask("where the link leads"))
	codex := func(cwd, source, n string) []string {
		return []string{
			`{"type":"session_meta","payload":{"id":"` + id(n) + `","cwd":` + jsonx.MarshalString(cwd) + `,"source":` + source + `,"base_instructions":"` + strings.Repeat("x", 9000) + `"}}`,
			`{"type":"event_msg","payload":{"type":"user_message","message":"Ask ` + n + `"}}`,
		}
	}
	rollout := func(n string) string {
		return ".codex/sessions/2027/01/01/rollout-2027-01-01T10-00-00-" + id(n) + ".jsonl"
	}
	put(rollout("6"), 30*time.Minute, codex(app, `"cli"`, "6")...)
	put(rollout("7"), 30*time.Minute, codex(app, `"exec"`, "7")...)
	put(rollout("8"), 30*time.Minute, codex(app, `{"subagent":"review"}`, "8")...)
	put(rollout("9"), 30*time.Minute, codex(filepath.Join(home, "elsewhere"), `"cli"`, "9")...)
	named := codex(app, `"vscode"`, "a")
	named[1] = `{"type":"event_msg","payload":{"type":"user_message","message":` + jsonx.MarshalString(long) + `}}`
	put(rollout("a"), 40*time.Minute, named...)

	folders := []string{app, linked}
	cmd := exec.Command("sh", "-c", farPastScript(folders))
	cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
	said, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	got, whole := parseFarPast("Welcome to box\n"+string(said), folders)
	if !whole {
		t.Fatalf("cut off: %s", said)
	}
	var lines []string
	for _, c := range got {
		title := []rune(c.Title)
		lines = append(lines, c.Agent+" "+c.Session[35:]+" "+filepath.Base(c.folder)+" "+string(title[:min(len(title), 20)]))
		if c.Updated > float64(now.UnixMilli()) || c.Updated < float64(now.Add(-5*time.Hour).UnixMilli()) {
			t.Errorf("%s was last written at %v", c.Session, c.Updated)
		}
	}
	want := []string{
		"claude 1 it's an app Fix the build",
		"claude 3 it's an app " + string([]rune(strings.ReplaceAll(long, "  ", " "))[:20]),
		"claude 5 linked where the link leads",
		"codex 6 it's an app Ask 6",
		"codex a it's an app " + string([]rune(long)[:20]),
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	if _, whole := parseFarPast(strings.TrimSuffix(string(said), "Z\n"), folders); whole {
		t.Error("an answer that was cut off passes for a whole one")
	}
}

// Only a computer that has no Alma is read from here: the other ones have
// their own list. And a hiccup on the way takes nothing off the list.
func TestFarPastIsOnlyForAComputerWithoutAnAlma(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	reads := map[string]int{}
	broken := false
	m := &farMerges{
		now:   func() time.Time { return now },
		names: func() ([]string, bool) { return []string{"bare", "full", "slow"}, true },
		ask: func(_ context.Context, machine string, _ FarRequest) (*FarAnswer, *FarError) {
			switch machine {
			case "bare":
				return nil, &FarError{502, "no_alma", "Alma isn't running on bare", true}
			case "slow":
				return nil, &FarError{504, "timeout", "no answer", false}
			}
			return &FarAnswer{Status: 200, Body: io.NopCloser(strings.NewReader(`{"chats":[]}`))}, nil
		},
		sessions: func(machine string) (any, bool) {
			reads[machine]++
			if broken {
				return nil, false
			}
			return []farPastChat{{PastSession{Agent: "claude", Session: "s1", Title: "T"}, "/srv/app"}}, true
		},
		kept: map[string]*farKept{},
	}
	ctx := context.Background()
	for _, name := range m.machines(ctx) {
		l, _ := m.wait(ctx, m.past(name, farPastGood), true).([]farPastChat)
		if (len(l) == 1) != (name == "bare") {
			t.Errorf("%s has %d past chats", name, len(l))
		}
	}
	broken = true
	now = now.Add(farPastGood)
	if l, _ := m.wait(ctx, m.past("bare", farPastGood), true).([]farPastChat); len(l) != 1 {
		t.Error("a read that failed took the chats off the list")
	}
	if reads["bare"] != 2 || reads["full"]+reads["slow"] != 0 {
		t.Errorf("read: %v", reads)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if n := m.pastLocked(); n != 1 {
		t.Errorf("counts %d", n)
	}
}

// A chat goes back to its own workspace, else to one of the same folder on
// its own computer, never to this computer's folder of the same path.
func TestMachineWorkspace(t *testing.T) {
	snap := obj("workspaces", []any{
		obj("workspace_id", "here", "folder", "/srv/app", "label", "app"),
		obj("workspace_id", "other", "folder", "/srv/app", "machine", "box2"),
		obj("workspace_id", "w1", "folder", "/srv/app/", "machine", "box"),
		obj("workspace_id", "w2", "folder", "/srv/app", "machine", "box"),
	})
	for _, c := range [][4]string{
		{"w2", "box", "/srv/app", "w2"},
		{"gone", "box", "/srv/app", "w1"},
		{"here", "box", "/srv/none", ""},
		{"", "box3", "/srv/app", ""},
	} {
		if got := machineWorkspace(snap, c[0], c[1], c[2]); got != c[3] {
			t.Errorf("%v: %q", c, got)
		}
	}
}

// A kept chat says which computer it ran on after a restart too, and one of
// this computer says nothing of it.
func TestArchiveKeepsTheComputer(t *testing.T) {
	chat := obj("id", "a1", "agent", "claude", "session", "s1", "archived_at", 1.0, "reason", "manual")
	if got := cleanArchivedChat(chat); got == nil || got.Has("machine") {
		t.Errorf("here: %v", got)
	}
	chat.Set("machine", "box")
	if got := cleanArchivedChat(chat); got == nil || got.Val("machine") != "box" {
		t.Errorf("box: %v", got)
	}
}

// A chat archived on another computer is read from that computer, not from
// a file of the same id here.
func TestForMachineSession(t *testing.T) {
	asked := ""
	ts := NewPaneTranscripts(PaneTranscriptsOptions{RemoteTranscript: func(address, agent, session string) (string, string, error) {
		asked = MachineOf(address) + " " + agent + " " + session
		if session == "gone" {
			return "", "", ErrTranscriptNotFound
		}
		return "/copies/" + session + ".jsonl", "/home/box", nil
	}})
	found, home := ts.ForMachineSession("box", "codex", "s1")
	if asked != "box codex s1" || found.Path != "/copies/s1.jsonl" || found.Format != herdrtranscript.Codex || home != "/home/box" {
		t.Errorf("asked %q: %+v in %q", asked, found, home)
	}
	for _, c := range [][2]string{{"claude", "gone"}, {"opencode", "s1"}, {"pi", "/home/box/s1.jsonl"}} {
		if found, _ := ts.ForMachineSession("box", c[0], c[1]); found.Code != "transcript_not_found" {
			t.Errorf("%v: %+v", c, found)
		}
	}
	if found, _ := ts.ForMachineSession("box", "claude", ""); found.Code != "no_agent_session" {
		t.Errorf("no session: %+v", found)
	}
}

// Servers that share a home folder have the same sessions: each is listed
// once, and not while a tab holds it or the list has it.
func TestFarPastListsAChatOnce(t *testing.T) {
	rig := newHubRig(t, snapsClient(jobj(t, `{"workspaces":[
		{"workspace_id":"w1","label":"app","folder":"/srv/app","machine":"box"},
		{"workspace_id":"w2","label":"app","folder":"/srv/app","machine":"twin"}],
		"tabs":[{"tab_id":"w1:t1","workspace_id":"w1"}],
		"panes":[{"pane_id":"w1:p1","tab_id":"w1:t1","workspace_id":"w1","agent":"claude","agent_session":{"agent":"claude","kind":"id","value":"open"}}]}`)), nil)
	rig.hub.Start()
	t.Cleanup(rig.hub.Stop)
	rig.clock.Advance(0)
	rt := &Runtime{Hub: rig.hub, Archive: NewHerdrArchive(filepath.Join(t.TempDir(), "archive.json")), reopenedPast: map[string]float64{}}
	rt.o = RuntimeOptions{Now: func() float64 { return 1 }, Home: t.TempDir(), Getenv: func(string) string { return "" }, ClaudeDirs: func() []string { return nil }}
	rt.farMergeOnce.Do(func() {
		rt.farMerge = &farMerges{
			now:   time.Now,
			names: func() ([]string, bool) { return []string{"box", "twin"}, true },
			ask: func(context.Context, string, FarRequest) (*FarAnswer, *FarError) {
				return nil, &FarError{502, "no_alma", "no Alma there", true}
			},
			sessions: func(string) (any, bool) {
				return []farPastChat{
					{PastSession{Agent: "claude", Session: "open", Title: "In a tab"}, "/srv/app"},
					{PastSession{Agent: "claude", Session: "closed", Title: "Closed"}, "/srv/app"},
					{PastSession{Agent: "claude", Session: "closed", Title: "Elsewhere"}, "/srv/none"},
				}, true
			},
			kept: map[string]*farKept{},
		}
	})
	got := rt.farPastChats(context.Background(), true)
	if len(got) != 1 || got[0].Val("machine") != "box" || got[0].Val("title") != "Closed" || got[0].Val("workspace_id") != "w1" {
		t.Fatalf("listed: %v", got)
	}
	if n := rt.ArchivedCount(); n != 1 {
		t.Errorf("counts %d", n)
	}
	if id := PastID("claude", "closed"); rt.farPastOf(id) == nil {
		t.Errorf("%s isn't found", id)
	}
}
