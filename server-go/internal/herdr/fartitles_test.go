package herdr

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	farAgyA = "427f323a-977b-4b49-8d2f-587c294bbb71"
	farAgyB = "5b1e0c1d-0000-4b49-8d2f-587c294bbb72"
)

func writeFarFile(t *testing.T, file, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// farAgyTitles is agy's metadata with titles, long enough that a whole copy
// of it can't be taken for a short answer.
func farAgyTitles(titles ...string) string {
	var b strings.Builder
	b.WriteString("{\n  \"conversations\": {\n")
	for i := 0; i+1 < len(titles); i += 2 {
		fmt.Fprintf(&b, "    %q: {\"summary\": {\"Title\": %q, \"NumSteps\": 4, \"UpdatedAt\": \"2026-12-31T09:00:00Z\"}},\n", strings.ToUpper(titles[i]), titles[i+1])
	}
	for i := range 200 {
		fmt.Fprintf(&b, "    \"%08d-0000-4000-8000-000000000000\": {\"summary\": {\"Title\": \"Chat %d of many\"}},\n", i, i*7919)
	}
	b.WriteString("    \"last\": {}\n  }\n}\n")
	return b.String()
}

func farTermNamed(address, title, agent string, argv ...any) *jsonx.Object {
	c := farTerm(address, argv...)
	c.Set("title", title)
	if agent != "" {
		c.Set("agent", agent)
		c.Set("status", obj("state", "working"))
	}
	return c
}

func (g *farRig) title(id, want string) {
	g.t.Helper()
	var got any
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if got = g.pane(id).Val("terminal_title_stripped"); got == want {
			return
		}
	}
	g.t.Fatalf("%s is called %q, want %q", id, got, want)
}

// reads waits for the reads under way and gives the size of each answer.
func (g *farRig) reads() []int {
	g.t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		f, running := g.src.FarTitles, false
		f.mu.Lock()
		for _, l := range f.files {
			running = running || l.running
		}
		f.mu.Unlock()
		if !running {
			g.mu.Lock()
			defer g.mu.Unlock()
			return append([]int(nil), g.titled...)
		}
	}
	g.t.Fatal("box's titles are still being read")
	return nil
}

// Every agy chat of another computer was called by the shell's prompt, "can@box:
// ~/w/app", in this one's list: agy leaves the terminal's title alone.
func TestFarAgyChatsHaveTheirTitles(t *testing.T) {
	home := farHome(t)
	root := filepath.Join(home, ".gemini", "antigravity-cli")
	meta := filepath.Join(root, "cache", "conversation_metadata.json")
	writeFarFile(t, meta, farAgyTitles(farAgyA, "Implement the login page"))
	look := "now 1800000000\nhome " + home + "\n"
	for i, id := range []string{farAgyA, farAgyB} {
		look += fmt.Sprintf("A %d agy HC_TERMINAL_ID=t%d\nK %d 1800000000 %s/presence/%s.lock\n", 50+i, i+1, 50+i, root, id)
	}
	const prompt = "can@box: ~/w/app"
	g := newFarRigLook(t, home, look,
		farTermNamed("box/t1", prompt, "agy", "agy"),
		farTermNamed("box/t2", prompt, "agy", "agy"),
		farTermNamed("box/t3", prompt, "", "/bin/zsh", "-l"),
		farTermNamed("t1", prompt, "", "/bin/zsh", "-l"),
	)
	g.read(0)
	g.title("hc:box/t1", "Implement the login page")
	// One without a title yet has none, not the shell's; a shell keeps its own.
	g.title("hc:box/t2", "")
	g.title("hc:box/t3", prompt)
	g.title("hc:t1", prompt)
	if n := g.reads(); len(n) != 1 {
		t.Fatalf("two chats of one agy were read as %v", n)
	}

	// The same text isn't sent again.
	g.read(farTitleIdleMS + 1_000)
	if n := g.reads(); len(n) != 2 || n[1] > 40 || n[0] < 200 {
		t.Fatalf("answers of %v bytes", n)
	}
	g.title("hc:box/t1", "Implement the login page")

	// The second is named, the first renamed.
	writeFarFile(t, meta, farAgyTitles(farAgyA, "Implement the login page and its tests", farAgyB, "Fix the toast"))
	g.read(farTitleIdleMS + 1_000)
	g.title("hc:box/t1", "Implement the login page and its tests")
	g.title("hc:box/t2", "Fix the toast")

	// Half a file, and a computer away for a moment, rename nothing.
	writeFarFile(t, meta, `{"conversations": {"`)
	g.read(farTitleIdleMS + 1_000)
	g.reads()
	g.title("hc:box/t1", "Implement the login page and its tests")
	writeFarFile(t, meta, farAgyTitles(farAgyA, "Third name"))
	g.setDown(true)
	g.read(farTitleIdleMS + 1_000)
	g.reads()
	g.setDown(false)
	g.read(farTitleRetryMS)
	g.title("hc:box/t1", "Third name")
}

func TestFarTitlesOfPiOmpAndGrok(t *testing.T) {
	home := farHome(t)
	exec := farBox(t, home)
	now := 1_800_000_000_000.0
	m := NewRemoteMachine("box", exec, t.TempDir(), func() float64 { return now }, nil)
	f := newFarTitles(func() float64 { return now }, func(run func()) { run() })
	told := 0
	f.Changed = func() { told++ }
	const (
		pi   = "01a274e6-9218-713d-94f3-8a5bdb55bb30"
		omp  = "01a274e6-9218-713d-94f3-8a5bdb55bb31"
		grok = "01a1b70d-7cc4-7351-a208-4d06a7d8693f"
	)
	piFile := filepath.Join(home, ".pi/agent/sessions/--w-app--/2026-12-14T14-13-17-464Z_"+pi+".jsonl")
	message := `{"type":"message","message":{"role":"user","content":"a \"type\":\"title\" said in it","args":{"type":"title","title":"not this"}}}` + "\n"
	big := strings.Repeat(message, 6_000)
	writeFarFile(t, piFile, `{"type":"session","id":"`+pi+`"}`+"\n"+message)
	writeFarFile(t, filepath.Join(home, ".omp/agent/sessions/--w-app--/2026-12-14T14-13-17-464Z_"+omp+".jsonl"),
		`{"type":"title","title":"Watch the 'feed'"}`+"\n"+`{"type":"session","id":"`+omp+`"}`+"\n"+big)
	writeFarFile(t, filepath.Join(home, ".grok/sessions/%2Fw%2Fapp", grok, "chat_history.jsonl"), "{}\n")
	writeFarFile(t, filepath.Join(home, ".grok/sessions/%2Fw%2Fapp", grok, "summary.json"), `{"info":{"id":"`+grok+`"},"session_summary":" Tidy the parser "}`)

	title := func(agent, id string) string { return f.Title(m, "box/t1", agent, id) }
	title("pi", pi)
	title("omp", omp)
	title("grok", grok)
	if a, b, c := title("pi", pi), title("omp", omp), title("grok", grok); a != "" || b != "Watch the 'feed'" || c != "Tidy the parser" {
		t.Fatalf("pi %q, omp %q, grok %q", a, b, c)
	}
	if told != 2 {
		t.Fatalf("told of a change %d times", told)
	}
	// pi is given a name, far into a long session.
	writeFarFile(t, piFile, `{"type":"session","id":"`+pi+`"}`+"\n"+big+`{"type":"session_info","name":"Refactor auth"}`+"\n"+message)
	now += farTitleSoonMS
	title("pi", pi)
	if got := title("pi", pi); got != "Refactor auth" {
		t.Fatalf("pi is called %q", got)
	}
	for _, id := range []string{"", "../x", "a b'; rm -rf"} {
		if got := title("pi", id); got != "" {
			t.Errorf("%q has the title %q", id, got)
		}
	}
	// What nobody asks about is let go.
	now += farTitleKeepMS + 1
	title("pi", "01a274e6-9218-713d-94f3-8a5bdb55bb39")
	if len(f.files) != 1 {
		t.Errorf("%d files are kept", len(f.files))
	}
}

// A login shell that talks first, and a computer without gzip.
func TestFarTitlesAnswer(t *testing.T) {
	home := farHome(t)
	box := farBox(t, home)
	file := filepath.Join(home, "it's here.json")
	writeFarFile(t, file, farAgyTitles(farAgyA, "修复登录页"))
	for name, before := range map[string]string{
		"packed":  "",
		"noise":   "echo Tuesday; echo 'T for two'; printf 'no newline '; echo; ",
		"no gzip": "gzip() { return 127; }; ",
	} {
		m := NewRemoteMachine("box", func(machine, line string, s int) (MachineResult, error) { return box(machine, before+line, s) }, t.TempDir(), nil, nil)
		sum, titles, err := askFarTitles(m, file, farTitleWhole, "", "agy", farAgyA)
		if err != nil || titles[farAgyA] != "修复登录页" || !farSum.MatchString(sum) {
			t.Fatalf("%s: %q %d titles, %v", name, sum, len(titles), err)
		}
		if again, titles, err := askFarTitles(m, file, farTitleWhole, sum, "agy", farAgyA); again != sum || titles != nil || err != nil {
			t.Fatalf("%s: the same text came again: %q %d, %v", name, again, len(titles), err)
		}
		if _, titles, err := askFarTitles(m, file+".gone", farTitleWhole, sum, "agy", farAgyA); titles != nil || err != nil {
			t.Fatalf("%s: a file that isn't there: %d, %v", name, len(titles), err)
		}
	}
	mute := NewRemoteMachine("box", func(string, string, int) (MachineResult, error) { return MachineResult{Stdout: []byte("hello\n")}, nil }, t.TempDir(), nil, nil)
	if _, _, err := askFarTitles(mute, file, farTitleWhole, "", "agy", farAgyA); !errors.Is(err, errFarTitles) {
		t.Fatalf("no answer: %v", err)
	}
}

func TestShellPromptIsNoTitle(t *testing.T) {
	x := &PaneExtras{Asleep: NewHerdrSleep(t.TempDir(), nil)}
	shown := func(agent, title string) string {
		p := obj("pane_id", "p", "terminal_title_stripped", title)
		if agent != "" {
			p.Set("agent", agent)
		}
		if out := x.Extras("p", p); out != nil && out.Has("terminal_title_stripped") {
			title, _ = out.Val("terminal_title_stripped").(string)
		}
		return title
	}
	for _, prompt := range []string{"can@mac-1: ~/w/app", "me@mac:~", "root@box: /srv/app", "a.b@c-d.local:/x"} {
		if got := shown("agy", prompt); got != "" {
			t.Errorf("an agy is called %q", got)
		}
		if got := shown("", prompt); got != prompt {
			t.Errorf("a shell at %q is called %q", prompt, got)
		}
	}
	for _, title := range []string{"Fix user@host: parsing", "me@mac: a note", "Implement the editor in 100% Go", "ssh me@mac: ~/x"} {
		if got := shown("agy", title); got != title {
			t.Errorf("%q became %q", title, got)
		}
	}
}
