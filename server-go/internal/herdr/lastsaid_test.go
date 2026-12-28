package herdr

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
)

// A session file touched with nothing new in it moves no time; a new
// message does, and a file without messages goes by its own time.
func TestLastActiveIsTheLastMessage(t *testing.T) {
	file := filepath.Join(t.TempDir(), "s.jsonl")
	put := func(text string, at time.Time) {
		t.Helper()
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(file, at, at); err != nil {
			t.Fatal(err)
		}
	}
	day := func(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, time.UTC) }
	const said = `{"type":"user","message":{"role":"user","content":"hi"},"timestamp":"2026-12-24T07:00:00.000Z"}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"ok"}]},"timestamp":"2026-12-24T08:00:00.000Z"}
`
	const about = `{"type":"user","isMeta":true,"message":{"role":"user","content":"x"},"timestamp":"2026-12-26T08:00:00.000Z"}
{"type":"system","subtype":"turn_duration","timestamp":"2026-12-26T09:00:00.000Z"}
{"type":"mode","mode":"user"}
`
	now, reads := day(28, 6), 0
	l := &LastActive{
		TranscriptPath: func(string) (string, bool) { return file, true },
		Said: func(string) (float64, bool) {
			reads++
			return herdrtranscript.ClaudeLastSaid(file)
		},
		Now: func() float64 { return float64(now.UnixMilli()) },
	}
	want := func(at time.Time, n int) {
		t.Helper()
		got, ok := l.Minute("p")
		if !ok || got != float64(at.UnixMilli()) || reads != n {
			t.Fatalf("got %v %v after %d reads, want %v after %d", time.UnixMilli(int64(got)).UTC(), ok, reads, at, n)
		}
		now = now.Add(2 * time.Minute)
	}
	put(said+about, day(28, 5))
	want(day(24, 8), 1)
	want(day(24, 8), 1) // unchanged: not read again
	put(said+about, day(28, 6))
	want(day(24, 8), 2) // touched
	put(said+about+`{"type":"user","message":{"role":"user","content":"more"},"timestamp":"2026-12-28T06:00:00.000Z"}
`, day(28, 6))
	want(day(28, 6), 3)
	put(about, day(27, 1))
	want(day(27, 1), 4) // no message
}
