package herdr

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
)

// codexRuled is the end of a Codex 0.180 screen (codex-cli 0.180.0, 100
// columns, gpt-6-sol), over its input box what stands there.
func codexRuled(over, held string) string {
	rule := strings.Repeat("─", 100)
	if over != "" {
		over += "\n\n"
	}
	return "    ▸ Running sleep 12; echo done\n\n\n• Working (5s • esc to interrupt) · 1 background terminal running · /ps to view · /stop to close\n\n" +
		over + rule + "\n" + held + "\n" + rule + "\n  GPT-6 Sol default fast · /Volumes/dev/work · first task\n  ← for agents · ? for shortcuts\n"
}

const (
	codexEmptyBox = "› Ask Codex to do anything"
	codexSteers   = "• Messages to be submitted after next tool call (press esc to interrupt and send immediately)\n" +
		"  ↳ steered while a command runs\n  ↳ second line one\n    line two\n    line three\n    …"
	codexTabbed = "• Queued follow-up inputs\n  ↳ tabbed message\n    ⇧← edit last queued message"
)

func TestCodexComposerBetweenRules(t *testing.T) {
	for _, c := range []struct{ held, want string }{
		{codexEmptyBox, "Ask Codex to do anything"},
		{"› second task", "second task"},
		{"  › second task\n    and more", "second task\nand more"},
		{"›", ""},
	} {
		if got, ok := CodexComposer(codexRuled(codexSteers, c.held)); !ok || got != c.want {
			t.Errorf("%q: %q, %v", c.held, got, ok)
		}
	}
	// The footer has the chat's title, its first message: it is not held.
	if ComposerHolds(codexRuled("", codexEmptyBox), "first task") {
		t.Error("the chat's title is taken for the message")
	}
	if ComposerHolds(codexRuled("", codexEmptyBox), "Codex") {
		t.Error("the hint is taken for the message")
	}
	if !ComposerHolds(codexRuled("", "› look at the tests too"), "look at the tests too") {
		t.Error("the message in the box is not seen")
	}
	// A chat with a turn in it is not a new one, and its rule is no talk.
	if CodexScreenShowsNewSession("› first task\n\n• reply\n\n" + codexRuled("", codexEmptyBox)) {
		t.Error("a chat under way reads as a new one")
	}
}

func TestCodexQueuedOn(t *testing.T) {
	long := "second line one\nline two\nline three\nline four that is there"
	q, ok := CodexQueuedOn(codexRuled(codexSteers, codexEmptyBox), []string{"steered while a command runs", long})
	if !ok || !reflect.DeepEqual(queueTexts(q), []string{"steered while a command runs", long}) {
		t.Fatal(q, ok)
	}
	for _, m := range q {
		if m.Editable || len(m.SendKeys) > 0 {
			t.Error("Codex has no key for it:", m)
		}
	}
	// Typed in its terminal: what the screen has of it.
	typed, ok := CodexQueuedOn(codexRuled(codexSteers, codexEmptyBox), nil)
	if !ok || !reflect.DeepEqual(queueTexts(typed), []string{"steered while a command runs", "second line one line two line three…"}) {
		t.Fatal(typed, ok)
	}
	// Each keeps its name when the one before it is taken in, and more come.
	rest, _ := CodexQueuedOn(codexRuled(strings.Replace(codexSteers, "  ↳ steered while a command runs\n", "", 1)+"\n\n"+codexTabbed, "› a draft"), []string{long, "tabbed message"})
	if !reflect.DeepEqual(queueTexts(rest), []string{long, "tabbed message"}) || rest[0].ID != q[1].ID {
		t.Fatal(rest, q)
	}
	// Two of the same words are two messages.
	twice, _ := CodexQueuedOn(codexRuled("• Queued follow-up inputs\n  ↳ go on\n  ↳ go on\n    ⇧← edit last queued message", codexEmptyBox), []string{"go on", "go on"})
	if len(twice) != 2 || twice[0].ID == twice[1].ID {
		t.Fatal(twice)
	}
	// A line broken at the screen's width, and a link cut there.
	wrapped := "看一下 https://github.com/yetone/alma/blob/main/server-go/internal/herdr/a_rather_long_name.go 里为什么会丢"
	over := "• Messages to be submitted after next tool call (press esc to interrupt and send\n  immediately)\n  ↳ 看一下\n    https://github.com/yetone/alma/blob/main/server-go/internal/herdr/a_ra\n    里为什么会丢"
	if q, ok = CodexQueuedOn(codexRuled(over, codexEmptyBox), []string{"看一下", wrapped}); !ok || !reflect.DeepEqual(queueTexts(q), []string{wrapped}) {
		t.Fatal(q, ok)
	}
	// Nothing waits; the talk over the box is none of it.
	for _, over := range []string{"", "• Ran it\n  ↳ not a message", "› earlier\n\n• Queued the build\n  ↳ no"} {
		if q, ok = CodexQueuedOn(codexRuled(over, codexEmptyBox), nil); len(q) != 0 || !ok {
			t.Fatal(over, q, ok)
		}
	}
	// A question has the box's place, or the screen is no Codex's.
	for _, screen := range []string{"", "  Would you like to run the following command?\n\n› 1. Yes, proceed (y)\n  2. No (esc)\n\n  Press enter to confirm\nx"} {
		if q, ok = CodexQueuedOn(screen, nil); len(q) != 0 || ok {
			t.Fatal(screen, q, ok)
		}
	}
}

func TestChatStreamCodexQueue(t *testing.T) {
	home := t.TempDir()
	const id = "019b7f4e-1111-7000-8000-00000000a168"
	file := filepath.Join(home, ".codex", "sessions", "2027", "01", "02", "rollout-2027-01-02T10-00-00-"+id+".jsonl")
	writeRows(t, file,
		`{"timestamp":"2027-01-02T02:00:00.000Z","type":"session_meta","payload":{"id":"`+id+`","cwd":"/w"}}`,
		`{"timestamp":"2027-01-02T02:00:01.000Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"first task"}]}}`)
	g := newChatRig(t, home, nil, jobj(t, `{"panes":[{"pane_id":"w1:p1","tab_id":"w1:t1","workspace_id":"w1","agent":"codex","agent_status":"working","cwd":"/w","agent_session":{"agent":"codex","kind":"id","value":"`+id+`"}}]}`))
	screen, reads := "", 0
	g.r.Sources.Readers.Call = func(method string, _ any, _ time.Duration) (any, error) {
		if method == "pane.read" {
			reads++
			return obj("read", obj("text", screen)), nil
		}
		return nil, os.ErrNotExist
	}
	long := "second line one\nline two\nline three\nline four that is there"
	g.r.Calls.Prompted("w1:p1", "steered while a command runs")
	g.r.Calls.Prompted("w1:p1", long)

	c := g.open("w1:p1", "")
	tick := func() []string {
		t.Helper()
		g.advance(1000)
		g.take()
		if c.Tick() != nil {
			t.Fatal("closed")
		}
		if c.agyQueueDone != nil {
			<-c.agyQueueDone
		}
		var out []string
		for _, m := range g.take() {
			if strings.Contains(m, `"type":"queued"`) {
				out = append(out, m)
			}
		}
		return out
	}
	screen = codexRuled(codexSteers, codexEmptyBox)
	got := tick()
	if len(got) != 1 || !strings.Contains(got[0], `"text":"steered while a command runs"`) || !strings.Contains(got[0], `line four that is there"`) || strings.Contains(got[0], "editable") {
		t.Fatal(got)
	}
	if got = tick(); len(got) != 0 {
		t.Fatal("said twice:", got)
	}
	// The rollout grows while they wait: they wait on.
	writeRows(t, file,
		`{"timestamp":"2027-01-02T02:00:00.000Z","type":"session_meta","payload":{"id":"`+id+`","cwd":"/w"}}`,
		`{"timestamp":"2027-01-02T02:00:01.000Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"first task"}]}}`,
		`{"timestamp":"2027-01-02T02:00:09.000Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"still at it"}]}}`)
	if got = tick(); len(got) != 0 {
		t.Fatal("dropped while they wait:", got)
	}
	// Taken in.
	screen = codexRuled("", codexEmptyBox)
	if got = tick(); len(got) != 1 || got[0] != `{"type":"queued","queued":[]}` {
		t.Fatal(got)
	}
	// At rest nothing can wait, and its screen is left alone.
	rest := jobj(t, `{"panes":[{"pane_id":"w1:p1","tab_id":"w1:t1","workspace_id":"w1","agent":"codex","agent_status":"idle","cwd":"/w","agent_session":{"agent":"codex","kind":"id","value":"`+id+`"}}]}`)
	for i := 0; g.r.rewindStatus("w1:p1") != "idle"; i++ {
		if i > 200 {
			t.Fatal("never at rest")
		}
		g.setSnap(rest)
		time.Sleep(10 * time.Millisecond)
	}
	before := reads
	tick()
	tick()
	if reads != before {
		t.Fatal("read the screen of a Codex at rest", reads-before)
	}
}

func TestQueueOnScreen(t *testing.T) {
	for _, f := range []string{herdrtranscript.Claude, herdrtranscript.Pi, herdrtranscript.Grok, ""} {
		if queueOnScreen(f) != nil {
			t.Error(f)
		}
	}
}
