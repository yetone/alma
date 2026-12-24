package herdrtranscript

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	mvStart = `{"type":"queue-operation","operation":"enqueue","timestamp":"2026-12-01T08:00:00.000Z","sessionId":"s"}`
	mvUser  = `{"type":"user","uuid":"u1","timestamp":"2026-12-01T09:00:00.000Z","message":{"role":"user","content":"hello"}}`
	mvReply = `{"type":"assistant","uuid":"a1","timestamp":"2026-12-01T09:01:00.000Z","message":{"role":"assistant","model":"claude-x","content":[{"type":"text","text":"hi"}]}}`
)

// mvLater is a line of a later day: what Claude Code writes with nothing said.
func mvLater(fields string) string {
	return `{"uuid":"z","timestamp":"2026-12-05T10:00:00.000Z",` + fields + `}`
}

func mvAt(t testing.TB, s string) float64 {
	t.Helper()
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return float64(at.UnixMilli())
}

func mvFile(t testing.TB, lines ...string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestClaudeMovedAt(t *testing.T) {
	now := mvAt(t, "2026-12-06T00:00:00Z")
	const reply, later, start = "2026-12-01T09:01:00Z", "2026-12-05T10:00:00Z", "2026-12-01T08:00:00Z"
	for _, c := range []struct{ name, want, line string }{
		// Nothing said: the time stays the reply's.
		{"recap", reply, mvLater(`"type":"system","subtype":"away_summary","content":"Where things stand"`)},
		{"turn duration", reply, mvLater(`"type":"system","subtype":"turn_duration","durationMs":5`)},
		{"warning", reply, mvLater(`"type":"system","subtype":"informational","level":"warning","content":"careful"`)},
		{"local command", reply, mvLater(`"type":"system","subtype":"local_command","content":"<command-name>/model</command-name>"`)},
		{"cost state", reply, mvLater(`"type":"cost-state","cost":1`)},
		{"api route", reply, mvLater(`"type":"api-request-route"`)},
		{"last prompt", reply, mvLater(`"type":"last-prompt","lastPrompt":"\"user\""`)},
		{"attachment", reply, mvLater(`"type":"attachment","attachment":{"type":"skill_listing"}`)},
		{"meta", reply, mvLater(`"type":"user","isMeta":true,"message":{"role":"user","content":"Continue from where you left off."}`)},
		{"synthetic reply", reply, mvLater(`"type":"assistant","message":{"role":"assistant","model":"<synthetic>","content":[{"type":"text","text":"No response requested."}]}`)},
		{"compact summary", reply, mvLater(`"type":"user","isCompactSummary":true,"message":{"role":"user","content":"This session is being continued"}`)},
		{"transcript only", reply, mvLater(`"type":"user","isVisibleInTranscriptOnly":true,"message":{"role":"user","content":"note"}`)},
		{"exit", reply, mvLater(`"type":"user","message":{"role":"user","content":"<command-name>/exit</command-name>"}`)},
		{"task notification", reply, mvLater(`"type":"user","message":{"role":"user","content":"<task-notification><summary>done</summary></task-notification>"}`)},
		{"tool result", reply, mvLater(`"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":"x"}]}`)},
		{"subagent", reply, mvLater(`"type":"assistant","isSidechain":true,"message":{"role":"assistant","model":"claude-x","content":[{"type":"text","text":"x"}]}`)},
		{"queued notification", reply, mvLater(`"type":"attachment","attachment":{"type":"queued_command","commandMode":"task-notification","prompt":"x"}`)},
		// Damaged or impossible: passed over.
		{"cut line", reply, `{"type":"user","timestamp":"2026-12-05T10:00:00.000Z","message":{"role":"us`},
		{"no time", reply, `{"type":"user","message":{"role":"user","content":"x"}}`},
		{"bad time", reply, `{"type":"user","timestamp":"soon","message":{"role":"user","content":"x"}}`},
		{"future time", reply, `{"type":"user","timestamp":"2036-12-05T10:00:00.000Z","message":{"role":"user","content":"x"}}`},
		{"wrong shapes", reply, mvLater(`"type":"user","message":{"role":"user","content":[7,null,{"type":"text","text":{}}]}`)},
		// Something said: the time moves.
		{"message", later, mvLater(`"type":"user","message":{"role":"user","content":"next"}`)},
		{"message blocks", later, mvLater(`"type":"user","message":{"role":"user","content":[{"type":"text","text":"next"}]}`)},
		{"picture", later, mvLater(`"type":"user","message":{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AA=="}}]}`)},
		{"half a surrogate", later, mvLater(`"type":"user","message":{"role":"user","content":"next \ud83d"}`)},
		{"queued message", later, mvLater(`"type":"attachment","attachment":{"type":"queued_command","commandMode":"prompt","prompt":"and this"}`)},
		{"reply", later, mvLater(`"type":"assistant","message":{"role":"assistant","model":"claude-x","content":[{"type":"text","text":"done"}]}`)},
		{"tool call", later, mvLater(`"type":"assistant","message":{"role":"assistant","model":"claude-x","content":[{"type":"tool_use","id":"t","name":"Bash","input":{}}]}`)},
	} {
		t.Run(c.name, func(t *testing.T) {
			at, err := ClaudeMovedAt(mvFile(t, mvStart, mvUser, mvReply, c.line), now)
			if err != nil || at != mvAt(t, c.want) {
				t.Fatalf("got %v %v, want %v", time.UnixMilli(int64(at)).UTC(), err, c.want)
			}
		})
	}

	// No message at all: when the session began, whatever was added since.
	for name, lines := range map[string][]string{
		"no message":      {mvStart, mvLater(`"type":"cost-state"`)},
		"first line torn": {`{"type":"mode"`, mvStart, mvLater(`"type":"cost-state"`)},
	} {
		if at, err := ClaudeMovedAt(mvFile(t, lines...), now); err != nil || at != mvAt(t, start) {
			t.Errorf("%s: got %v %v, want the start", name, at, err)
		}
	}
	for name, lines := range map[string][]string{"empty": {""}, "no times": {`{}`, `not json`}} {
		if at, err := ClaudeMovedAt(mvFile(t, lines...), now); err != nil || at != 0 {
			t.Errorf("%s: got %v %v, want 0", name, at, err)
		}
	}
	if _, err := ClaudeMovedAt(filepath.Join(t.TempDir(), "gone.jsonl"), now); err == nil {
		t.Error("a missing file gave no error")
	}
}

// A message far from the end, behind lines longer than a read, is found
// whatever the reads' edges fall on.
func TestClaudeMovedAtFarBack(t *testing.T) {
	now := mvAt(t, "2026-12-06T00:00:00Z")
	want := mvAt(t, "2026-12-01T09:01:00Z")
	for _, n := range []int{movedChunk - 200, movedChunk - 1, movedChunk, movedChunk + 1, 3 * movedChunk, 5 << 20} {
		result := mvLater(`"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":"` + strings.Repeat("x", n) + `"}]}`)
		if at, err := ClaudeMovedAt(mvFile(t, mvUser, mvReply, result, mvLater(`"type":"cost-state"`)), now); err != nil || at != want {
			t.Errorf("%d bytes: got %v %v, want %v", n, at, err, want)
		}
	}
}

func BenchmarkClaudeMovedAt(b *testing.B) {
	now := mvAt(b, "2026-12-06T00:00:00Z")
	result := mvLater(`"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":"` + strings.Repeat("x", 8<<10) + `"}]}`)
	for _, mbs := range []int{1, 60} {
		var body []string
		for n := 0; n < mbs<<20; n += len(result) + len(mvReply) {
			body = append(body, mvReply, result)
		}
		near := mvFile(b, append(body, mvReply, mvLater(`"type":"cost-state"`))...)
		b.Run(fmt.Sprintf("%dMB", mbs), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := ClaudeMovedAt(near, now); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
	// The worst: nothing said within all that is looked through.
	far := mvFile(b, mvReply, strings.Repeat(result+"\n", (movedMost+2*movedChunkMax)/len(result)))
	b.Run("none found", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := ClaudeMovedAt(far, now); err == nil {
				b.Fatal("found")
			}
		}
	})
}
