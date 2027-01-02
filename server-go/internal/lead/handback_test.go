package lead

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// longTalk is n turns of a question and a long answer, more than a handoff
// passes on word for word from 6 on.
func longTalk(n int) []Message {
	var ms []Message
	for i := 1; i <= n; i++ {
		ms = append(ms, Message{"user", fmt.Sprintf("question %d.", i)},
			Message{"assistant", fmt.Sprintf("answer %d. ", i) + strings.Repeat("x", 4_500)})
	}
	return ms
}

func has(t *testing.T, text string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Errorf("lacks %q:\n%.3000s", w, text)
		}
	}
}

func hasNot(t *testing.T, text string, bad ...string) {
	t.Helper()
	for _, w := range bad {
		if strings.Contains(text, w) {
			t.Errorf("has %q:\n%.3000s", w, text)
		}
	}
}

func TestLastWords(t *testing.T) {
	// All of a short conversation.
	before, recent := lastWords([]Message{{"user", "a"}, {"assistant", "b"}, {"user", "c"}})
	if len(before) != 0 || len(recent) != 3 || recent[0].Text != "a" || recent[2].Text != "c" {
		t.Fatalf("before %v recent %v", before, recent)
	}
	if before, recent = lastWords(nil); len(before) != 0 || len(recent) != 0 {
		t.Fatalf("of nothing: %v %v", before, recent)
	}
	// Whole turns from the end, and the rest before them.
	before, recent = lastWords(longTalk(12))
	if len(recent)%2 != 0 || recent[0].Role != "user" || len(before)+len(recent) != 24 {
		t.Fatalf("%d before, %d recent, first %q", len(before), len(recent), recent[0].Text)
	}
	size := 0
	for _, l := range recent {
		size += len16(l.Text)
	}
	if size > wordsMax || size < wordsMax/2 {
		t.Fatalf("%d units word for word", size)
	}
	// A turn with more in it than fits: what was asked, and its end.
	long := []Message{{"user", "old"}, {"assistant", "old answer"}, {"user", "the task"}}
	for i := 1; i <= 20; i++ {
		long = append(long, Message{"assistant", fmt.Sprintf("step %d. ", i) + strings.Repeat("y", 3_000)})
	}
	before, recent = lastWords(long)
	if recent[0].Text != "the task" || recent[1].skipped == 0 || !strings.HasPrefix(recent[len(recent)-1].Text, "step 20.") {
		t.Fatalf("recent %d, first %q, skipped %d", len(recent), recent[0].Text, recent[1].skipped)
	}
	if n := len(recent) - 1 + recent[1].skipped; n != 20 || len(before) != 2+recent[1].skipped {
		t.Fatalf("%d of 20 steps told of, %d before", n, len(before))
	}
	// One huge message keeps both its ends.
	_, recent = lastWords([]Message{{"user", "BEGIN " + strings.Repeat("log ", 40_000) + "END"}})
	if x := recent[0]; !x.cut || len16(x.Text) > wordsEachMax || !strings.HasPrefix(x.Text, "BEGIN") || !strings.HasSuffix(x.Text, "END") {
		t.Fatalf("cut %v, %d units", x.cut, len16(x.Text))
	}
	// One that opens without a question of the user's.
	if _, recent = lastWords([]Message{{"assistant", "hi"}, {"assistant", "there"}}); len(recent) != 2 {
		t.Fatalf("recent %v", recent)
	}
}

func TestHandoffSource(t *testing.T) {
	h := &handed{ref: "herdr:w1:p5", title: "Fix (the) parser\nnow", agent: "codex"}
	for text, want := range map[string]string{
		h.brief():                            "herdr:w1:p5",
		h.back():                             "herdr:w1:p5",
		"Handed over from me to you (later)": "",
		"see (herdr:w1:p5)":                  "",
		"":                                   "",
	} {
		if got := handoffSource(text); got != want {
			t.Errorf("handoffSource(%.60q) = %q, want %q", text, got, want)
		}
	}
}

// A long conversation: the model is asked only for what came before the turns
// passed on, and a failing one leaves the handoff as good as it can be.
func TestHandoffWordForWordAndInShort(t *testing.T) {
	r := newRig(t)
	r.f.threads["lead1"].messages = longTalk(12)
	asked := ""
	r.f.summarizeFn = func(_ context.Context, s string) (string, error) { asked = s; return "SUMMARY", nil }
	must(r.svc.Handoff(r.ctx, obj(t, `{"from":"alma:lead1","to":{"agent":"claude"}}`)))
	brief := str(r.f.starts()[0].Val("text"))
	has(t, brief, "## Earlier in it, in short\nSUMMARY\n", "**User:**\nquestion 12.", "answer 12. ")
	hasNot(t, brief, "question 1.", "There is more before them", "left out here")
	has(t, asked, "question 1.")
	hasNot(t, asked, "question 12.")

	r.f.summarizeFn = func(context.Context, string) (string, error) { return "", errors.New("no model") }
	must(r.svc.Handoff(r.ctx, obj(t, `{"from":"alma:lead1","to":{"agent":"claude"}}`)))
	brief = str(r.f.starts()[1].Val("text"))
	has(t, brief, "There is more before them.", "question 12.")
	hasNot(t, brief, "in short")
}

// lastText is what was last sent to a local Herdr chat.
func (f *fake) lastText() (pane, text string) {
	ss := f.starts()
	last := ss[len(ss)-1]
	return str(last.Val("pane")), str(last.Val("text"))
}

func TestHandBackAndForth(t *testing.T) {
	r := newRig(t)
	r.f.threads["lead1"].messages = []Message{{"user", "Plan the release"}, {"assistant", "Here is the plan"}}
	r.f.threads["lead1"].effort = "high"
	res := must(r.svc.Handoff(r.ctx, obj(t, `{"from":"alma:lead1","to":{"agent":"codex"}}`)))
	child := str(at(res, "target.ref"))
	pane := strings.TrimPrefix(child, "herdr:")
	_, brief := r.f.lastText()

	// Nothing was said there yet.
	r.f.herdrSaid = map[string][]Message{pane: {{"user", brief}}}
	back := `{"from":"` + child + `","to":{"ref":"alma://thread/lead1"}}`
	if _, err := r.svc.Handoff(r.ctx, obj(t, back)); status(err) != 400 {
		t.Fatalf("handed back nothing: %v", err)
	}

	// Back: what was said since it came, not the brief itself.
	r.f.herdrSaid[pane] = []Message{{"user", brief}, {"assistant", "Step 1 is done"}, {"user", "Good"}, {"assistant", "Tagged"}}
	starts := len(r.f.starts())
	res = must(r.svc.Handoff(r.ctx, obj(t, back)))
	expectAt(t, res, map[string]any{"target.ref": "alma:lead1", "target.agent": "alma", "target.title": "Release 2.0", "child": nil})
	if len(r.f.starts()) != starts || len(r.f.threads) != 1 {
		t.Fatal("handing back opened a new chat")
	}
	sent := r.f.sent[len(r.f.sent)-1]
	if sent.threadID != "lead1" || r.f.sentEfforts[len(r.f.sentEfforts)-1] != "high" {
		t.Fatalf("sent to %q at %q", sent.threadID, r.f.sentEfforts[len(r.f.sentEfforts)-1])
	}
	has(t, sent.text, "Handed over from Codex: ", "("+child+").", "**Codex:**\nStep 1 is done", "**User:**\nGood", "Tagged", "Take this in and go on")
	hasNot(t, sent.text, "Here is the plan", "SUMMARY")

	// The pair counts once in the links, as it went last.
	src := must(r.svc.Links(r.ctx, obj(t, `{"ref":"alma:lead1"}`)))
	expectAt(t, src, map[string]any{"handoffFrom.ref": child, "handoffFrom.agent": "codex"})
	if n := len(at(src, "handoffTo").([]any)); n != 0 {
		t.Fatalf("handoffTo %s", js(at(src, "handoffTo")))
	}
	dst := must(r.svc.Links(r.ctx, obj(t, `{"ref":"`+child+`"}`)))
	expectAt(t, dst, map[string]any{"handoffFrom": nil, "handoffTo.0.ref": "alma:lead1", "handoffTo.0.agent": "alma"})

	// And there again, with a note: only the new words.
	r.f.mu.Lock()
	r.f.threads["lead1"].messages = append(r.f.threads["lead1"].messages, Message{"assistant", "Reviewed it"})
	r.f.mu.Unlock()
	must(r.svc.Handoff(r.ctx, obj(t, `{"from":"alma:lead1","to":{"ref":"`+child+`"},"note":"Ship it"}`)))
	to, text := r.f.lastText()
	if to != pane {
		t.Fatalf("sent to %q", to)
	}
	has(t, text, "Handed over from an Alma chat: \"Release 2.0\" (alma:lead1).", "Reviewed it", "## What to do now\nShip it")
	hasNot(t, text, "Plan the release", "Step 1 is done", "Take this in")
	if last := r.f.notices[len(r.f.notices)-1]; last.threadID != "lead1" || last.text != "Handed off to Codex ("+child+")." {
		t.Fatalf("notice %+v", last)
	}
}

func TestHandBackRefusals(t *testing.T) {
	r := newRig(t)
	r.f.threads["lead1"].messages = []Message{{"user", "Plan"}, {"assistant", "Planned"}}
	r.f.threads["other"] = &fakeThread{title: "Other", state: "idle"}
	res := must(r.svc.Handoff(r.ctx, obj(t, `{"from":"alma:lead1","to":{"agent":"codex"}}`)))
	child := str(at(res, "target.ref"))
	n := len(r.f.starts())
	over := func(from, to string) int {
		t.Helper()
		_, err := r.svc.Handoff(r.ctx, obj(t, `{"from":"`+from+`","to":{"ref":"`+to+`"},"note":"go on"}`))
		if err == nil {
			t.Fatalf("%s to %s went through", from, to)
		}
		return status(err)
	}
	if got := over("alma:lead1", "alma:other"); got != 400 {
		t.Errorf("to a chat that shares nothing: %d", got)
	}
	if got := over("alma:lead1", "alma:lead1"); got != 400 {
		t.Errorf("to itself: %d", got)
	}
	if got := over("alma:lead1", "nonsense"); got != 400 {
		t.Errorf("to no chat: %d", got)
	}
	r.f.setPane(0, "working")
	if got := over("alma:lead1", child); got != 409 {
		t.Errorf("mid-turn: %d", got)
	}
	r.f.setPane(0, "idle")
	r.f.panes[0].Agent = "claude"
	if got := over("alma:lead1", child); got != 404 {
		t.Errorf("another agent in its tab: %d", got)
	}
	r.f.panes = nil
	if got := over("alma:lead1", child); got != 404 {
		t.Errorf("closed: %d", got)
	}
	delete(r.f.threads, "lead1")
	r.f.panes = []Pane{{ID: strings.TrimPrefix(child, "herdr:"), Agent: "codex", AgentStatus: "idle"}}
	if got := over(child, "alma:lead1"); got != 404 {
		t.Errorf("a deleted chat: %d", got)
	}
	if len(r.f.starts()) != n || len(r.f.sent) != 0 {
		t.Error("a refused one was sent all the same")
	}
}

func TestTargetsOfferLinkedChats(t *testing.T) {
	r := newRig(t)
	r.f.threads["lead1"].messages = []Message{{"user", "Plan"}, {"assistant", "Planned"}}
	back := func(ref string) []any {
		t.Helper()
		return at(r.svc.Targets(r.ctx, obj(t, `{"ref":"`+ref+`"}`)), "back").([]any)
	}
	if got := back("alma:lead1"); len(got) != 0 {
		t.Fatalf("back %s", js(got))
	}
	codex := str(at(must(r.svc.Handoff(r.ctx, obj(t, `{"from":"alma:lead1","to":{"agent":"codex"}}`))), "target.ref"))
	r.now.Add(1000)
	there := str(at(must(r.svc.Handoff(r.ctx, obj(t, `{"from":"alma:lead1","to":{"agent":"codex","computer":"mac1","cwd":"~/app"}}`))), "target.ref"))
	got := back("alma:lead1")
	if len(got) != 2 {
		t.Fatalf("back %s", js(got))
	}
	expectAt(t, got, map[string]any{"0.ref": there, "0.computer.label": "mac1", "1.ref": codex, "1.agent": "codex"})
	if got = back(codex); len(got) != 1 || at(got[0], "ref") != "alma:lead1" {
		t.Fatalf("back of the codex chat %s", js(got))
	}
	// A closed one is not offered.
	r.f.mu.Lock()
	r.f.panes = nil
	r.f.mu.Unlock()
	if got = back("alma:lead1"); len(got) != 1 || at(got[0], "ref") != there {
		t.Fatalf("back %s", js(got))
	}
}

// To a chat on another computer, through its own herdr.
func TestHandBackAcrossComputers(t *testing.T) {
	r := newRig(t)
	far := "herdr:0123456789abcdef/w9:p1"
	r.svc.computers(r.ctx)
	res := must(r.svc.Handoff(r.ctx, obj(t, `{"from":"`+far+`","to":{"agent":"claude"},"note":"Here now"}`)))
	here := str(at(res, "target.ref"))
	// It is in the middle of a turn there.
	if _, err := r.svc.Handoff(r.ctx, obj(t, `{"from":"`+here+`","to":{"ref":"`+far+`"}}`)); status(err) != 409 {
		t.Fatalf("mid-turn: %v", err)
	}
	fh := &quietHost{fake: r.f}
	svc := r.open(Options{Host: fh})
	defer svc.Stop()
	res = must(svc.Handoff(r.ctx, obj(t, `{"from":"`+here+`","to":{"ref":"`+far+`"}}`)))
	expectAt(t, res, map[string]any{"target.ref": far, "target.agent": "codex", "target.computer.label": "mac1"})
	last := r.f.sentRemote[len(r.f.sentRemote)-1]
	if str(last.Val("pane")) != "w9:p1" {
		t.Fatalf("sent %s", js(last))
	}
	has(t, str(last.Val("text")), "Handed over from Claude Code: ", "("+here+")", "(on the computer it was handed off from)", "hello")
}

// quietHost is a host whose other computer's chats are idle.
type quietHost struct{ *fake }

func (f *quietHost) Remote(ctx context.Context, computerID, method, p string, body any) (int, any, error) {
	code, v, err := f.fake.Remote(ctx, computerID, method, p, body)
	if p == "workspaces" {
		v, _ = jsonx.Parse([]byte(strings.ReplaceAll(js(v), `"working"`, `"idle"`)))
	}
	return code, v, err
}

func TestHandBackWithinLead(t *testing.T) {
	r := newRig(t)
	must(r.svc.StartLead(r.ctx, obj(t, `{"ref":"alma:lead1"}`)))
	first := must(r.svc.Spawn(r.ctx, obj(t, `{"lead":"alma:lead1","title":"Draft","brief":"draft it"}`)))
	a := str(first.Val("ref"))
	r.f.mu.Lock()
	id := str(at(first, "open.threadId"))
	r.f.threads[id].messages = append(r.f.threads[id].messages, Message{"assistant", "Drafted"})
	r.f.mu.Unlock()
	b := str(at(must(r.svc.Handoff(r.ctx, obj(t, `{"from":"`+a+`","to":{"agent":"codex"}}`))), "target.ref"))

	// Back to the first thread: it is the one at work again.
	res := must(r.svc.Handoff(r.ctx, obj(t, `{"from":"`+b+`","to":{"ref":"`+a+`"},"note":"Polish it"}`)))
	expectAt(t, res, map[string]any{"child.n": 1, "child.ref": a, "child.archived": false})
	links := must(r.svc.Links(r.ctx, obj(t, `{"ref":"alma:lead1"}`)))
	expectAt(t, links, map[string]any{"children.0.n": 1, "children.0.archived": false, "children.1.n": 2, "children.1.archived": true})

	// To the lead itself: it is told, and is no thread of its own.
	c := str(at(must(r.svc.Handoff(r.ctx, obj(t, `{"from":"alma:lead1","to":{"agent":"claude"},"note":"Check it"}`))), "target.ref"))
	must(r.svc.Attach(r.ctx, obj(t, `{"lead":"alma:lead1","child":"`+c+`"}`)))
	res = must(r.svc.Handoff(r.ctx, obj(t, `{"from":"`+c+`","to":{"ref":"alma:lead1"}}`)))
	expectAt(t, res, map[string]any{"child": nil, "target.ref": "alma:lead1"})
	links = must(r.svc.Links(r.ctx, obj(t, `{"ref":"alma:lead1"}`)))
	expectAt(t, links, map[string]any{"ledBy": nil, "children.2.archived": false})
	if n := len(at(links, "children").([]any)); n != 3 {
		t.Fatalf("%d children", n)
	}
}
