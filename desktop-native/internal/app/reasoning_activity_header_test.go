package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// A reply that thinks and then calls tools (reasoning → tool → reasoning →
// tool → … → answer, with no text between the thoughts and the calls) folds
// into one activity run. In a compacted thread — where every recent reply is
// such an agent turn — the collapsed run used to read only "N tools used",
// so the reply looked as if the model had not thought at all. The header
// must still say how long it thought.

func thPart(t *testing.T, raw string) api.Part {
	t.Helper()
	var p api.Part
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func thFrames(tt *ui.Tester, n int) {
	for i := 0; i < n; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
}

func TestThoughtShownOnToolRunHeader(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)

	a, ts := liveApp()
	oldUser := mustMsg("u0", "user", "Earlier question", 0)
	oldUser.Metadata.Extra = map[string]json.RawMessage{"isCompacted": json.RawMessage(`true`)}
	oldAsst := mustMsg("a0", "assistant", "Earlier answer.", 1)
	oldAsst.Message.Parts = []api.Part{
		thPart(t, `{"type":"reasoning","text":"Weighing the old options.","state":"done","reasoningDurationMs":5000}`),
		thPart(t, `{"type":"text","text":"Earlier answer.","state":"done"}`),
	}
	oldAsst.Metadata.Extra = map[string]json.RawMessage{"isCompacted": json.RawMessage(`true`)}

	user := mustMsg("u1", "user", "Fix the bug", 0)
	asst := mustMsg("a1", "assistant", "", 1)
	const (
		th1 = "Checking which process holds the port."
		th2 = "The server is stale, restart it."
		th3 = "Tests pass, writing the answer."
	)
	asst.Message.Parts = []api.Part{
		thPart(t, `{"type":"step-start"}`),
		thPart(t, `{"type":"reasoning","text":"`+th1+`","state":"done","reasoningDurationMs":9000}`),
		thPart(t, `{"type":"tool-Bash","toolCallId":"c1","state":"output-available","input":{"command":"lsof -i :23001"},"output":{"stdout":"node"}}`),
		thPart(t, `{"type":"step-start"}`),
		thPart(t, `{"type":"reasoning","text":"`+th2+`","state":"done","reasoningDurationMs":2000}`),
		thPart(t, `{"type":"tool-Bash","toolCallId":"c2","state":"output-available","input":{"command":"restart"},"output":{"stdout":"ok"}}`),
		thPart(t, `{"type":"step-start"}`),
		thPart(t, `{"type":"reasoning","text":"`+th3+`","state":"done","reasoningDurationMs":1000}`),
		thPart(t, `{"type":"tool-Bash","toolCallId":"c3","state":"output-available","input":{"command":"go test"},"output":{"stdout":"ok"}}`),
		thPart(t, `{"type":"text","text":"Fixed and tested.","state":"done"}`),
	}
	ts.data.Messages = []api.Message{oldUser, oldAsst, user, asst}

	tt := ui.NewTester(a.View, 900, 640)
	thFrames(tt, 30)

	// The compacted pure-thinking reply still reads as thought.
	if !tt.HasText("Thought for 5s") {
		t.Fatalf("compacted thinking-only reply lost its header: %q", tt.Texts())
	}

	// The tool run's collapsed header says how long it thought, next to the
	// tool count — not just "N tools used".
	if !tt.HasText("Thought for 12s") {
		t.Fatalf("collapsed tool run does not surface its thinking: %q", tt.Texts())
	}
	if !tt.HasText("tools used") {
		t.Fatalf("collapsed tool run lost its tool count: %q", tt.Texts())
	}
	// Folded: the thoughts themselves stay in the rail until opened.
	for _, s := range []string{th1, th2, th3} {
		if tt.HasText(s) {
			t.Fatalf("thinking %q is shown while the run is folded", s)
		}
	}

	// Opening the run shows the thoughts, each with its own label.
	rects := tt.FindAll("Expand activity")
	if len(rects) == 0 {
		t.Fatalf("no Expand activity control: %q", tt.Texts())
	}
	last := rects[len(rects)-1]
	tt.ClickAt(last.X+last.W/2, last.Y+last.H/2)
	thFrames(tt, 40)
	for _, s := range []string{th1, th2, th3, "Thought for 9s", "Thought for 2s", "Thought for 1s"} {
		if !tt.HasText(s) {
			t.Fatalf("opened tool run is missing %q: %q", s, strings.Join(tt.Texts(), " | "))
		}
	}
}
