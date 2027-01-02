package legion

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func meterAppend(t *testing.T, file, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

// A dollar a token in, ten a token out: easy to add up.
func meterPrice(model string) *Pricing {
	if model == "free" {
		return nil
	}
	return &Pricing{Input: 1_000_000, Output: 10_000_000, CacheRead: 100_000}
}

func claudeLine(id, at, usage string) string {
	return `{"type":"assistant","timestamp":"` + at + `","message":{"id":"` + id + `","model":"m","usage":` + usage + "}}\n"
}

// A meter goes on where it stopped: what is written between two reads is
// counted once, a line still being written only when it is whole, and the
// agents a session started with it.
func TestSessionMeterGrows(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a [b]", "s1.jsonl")
	const at = "2026-12-31T01:00:00.000Z"
	since, _ := parseTime("2026-12-31T00:30:00Z")
	m := NewSessionMeter(file, since)
	read := func(what string, want float64, wantOK bool) {
		t.Helper()
		got, ok := m.Read(meterPrice)
		if math.Abs(got-want) > 1e-9 || ok != wantOK {
			t.Errorf("%s: %v %v, want %v %v", what, got, ok, want, wantOK)
		}
	}
	read("no file yet", 0, false)
	meterAppend(t, file, `{"type":"user","timestamp":"`+at+`","message":{"role":"user"}}`+"\n")
	read("only the prompt", 0, false)
	meterAppend(t, file, claudeLine("old", "2026-12-31T00:10:00Z", `{"input_tokens":900}`))
	read("before the card's work", 0, false)
	meterAppend(t, file, claudeLine("m1", at, `{"input_tokens":2,"output_tokens":1,"cache_read_input_tokens":10}`))
	read("one answer", 13, true)
	read("nothing new", 13, true)
	// Claude Code writes a line for each part of one message.
	meterAppend(t, file, claudeLine("m1", at, `{"input_tokens":2,"output_tokens":1,"cache_read_input_tokens":10}`))
	read("the same message again", 13, true)

	whole := claudeLine("m2", at, `{"input_tokens":5}`)
	meterAppend(t, file, whole[:40])
	read("half a line", 13, true)
	meterAppend(t, file, whole[40:])
	read("the whole line", 18, true)

	sub := filepath.Join(filepath.Dir(file), "s1", "subagents", "agent-1.jsonl")
	meterAppend(t, sub, claudeLine("x1", at, `{"input_tokens":4}`))
	read("a sub-agent", 22, true)
	meterAppend(t, sub, claudeLine("x2", at, `{"input_tokens":1}`))
	meterAppend(t, file, claudeLine("m3", at, `{"input_tokens":1}`))
	read("both go on", 24, true)

	// Written anew and shorter: what was spent stays, and only what is new
	// is added.
	if err := os.WriteFile(file, []byte(claudeLine("m3", at, `{"input_tokens":1}`)+claudeLine("m4", at, `{"input_tokens":3}`)), 0o644); err != nil {
		t.Fatal(err)
	}
	read("a file written anew", 27, true)
}

// pi and omp write what a message cost; Codex names its model once a turn.
func TestSessionMeterOtherAgents(t *testing.T) {
	const at = "2026-12-31T01:00:00Z"
	for _, c := range []struct {
		name, text string
		want       float64
	}{
		{"pi's own price", `{"type":"message","id":"e1","timestamp":"` + at + `","message":{"role":"assistant","model":"m","usage":{"input":5,"output":1,"cost":{"total":0.25}}}}` + "\n" +
			`{"type":"message","id":"e1","timestamp":"` + at + `","message":{"role":"assistant","model":"m","usage":{"input":5,"output":1,"cost":{"total":0.25}}}}` + "\n", 0.25},
		{"pi without a price", `{"type":"message","id":"e1","timestamp":"` + at + `","message":{"role":"assistant","model":"m","usage":{"input":5,"output":1,"cacheRead":10}}}` + "\n", 16},
		{"codex", `{"type":"turn_context","timestamp":"` + at + `","payload":{"model":"m"}}` + "\n" +
			`{"type":"event_msg","timestamp":"` + at + `","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":12,"cached_input_tokens":10,"output_tokens":1}}}}` + "\n", 13},
		{"a model without a price", `{"type":"assistant","timestamp":"` + at + `","message":{"id":"m1","model":"free","usage":{"input_tokens":5}}}` + "\n", 0},
	} {
		file := filepath.Join(t.TempDir(), "s.jsonl")
		meterAppend(t, file, c.text)
		got, ok := NewSessionMeter(file, 0).Read(meterPrice)
		if !ok || math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%s: %v %v, want %v", c.name, got, ok, c.want)
		}
	}
}
