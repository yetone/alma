package threadshttp

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The evaluator reads what the tools returned, not only the worker's word
// for it. electron/goal.test.ts runs the same cases.
func TestGoalTranscriptCases(t *testing.T) {
	b, err := os.ReadFile("testdata/goal_transcript_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name  string
		Parts json.RawMessage
		Want  string
	}
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		v, err := jsonx.Parse([]byte(`{"message":{"role":"assistant","parts":` + string(c.Parts) + `}}`))
		if err != nil {
			t.Fatal(err)
		}
		m, _ := jsonx.AsObject(v)
		if _, got, ok := goalTranscriptLine(m); !ok || got != c.Want {
			t.Errorf("%s: ok=%v\n got %q\nwant %q", c.Name, ok, got, c.Want)
		}
	}
}
