package server

import (
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// What a bot said is what the room gets, also when the model wrote it into
// AttemptCompletion (postmortem 822).
func TestExtractTextPartsCountsACompletion(t *testing.T) {
	for _, c := range []struct{ name, parts, want string }{
		{"text only", `[{"type":"text","text":"Hello"},{"type":"text","text":"there"}]`, "Hello\nthere"},
		{"completion only", `[{"type":"tool-AttemptCompletion","input":{"result":"All done."}}]`, "All done."},
		{"opening line, then the answer", `[{"type":"text","text":"Let me look."},{"type":"tool-Bash","input":{"command":"ls"}},{"type":"tool-AttemptCompletion","input":{"result":"Three files."}}]`, "Let me look.\n\nThree files."},
		{"output before input", `[{"type":"tool-AttemptCompletion","input":{"result":"draft"},"output":{"result":"final"}}]`, "final"},
		{"said twice", `[{"type":"text","text":"Three files. Bye."},{"type":"tool-AttemptCompletion","input":{"result":"Three files."}}]`, "Three files. Bye."},
		{"the last completion is the answer", `[{"type":"tool-AttemptCompletion","input":{"result":"one"}},{"type":"tool-AttemptCompletion","input":{"result":"two"}}]`, "two"},
		{"nothing to say", `[{"type":"tool-AttemptCompletion","input":{"result":"(no output)"}}]`, ""},
		{"quiet text, real answer", `[{"type":"text","text":"(no output)"},{"type":"tool-AttemptCompletion","input":{"result":"Found it."}}]`, "Found it."},
		{"an answer, quiet completion", `[{"type":"text","text":"Found it."},{"type":"tool-AttemptCompletion","input":{"result":"(no output)"}}]`, "Found it."},
		{"other tools stay out", `[{"type":"tool-Bash","input":{"result":"x"},"output":{"result":"y"}}]`, ""},
	} {
		v, err := jsonx.Parse([]byte(`{"parts":` + c.parts + `}`))
		if err != nil {
			t.Fatal(err)
		}
		o, _ := jsonx.AsObject(v)
		if got := extractTextParts(o); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
