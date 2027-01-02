package activity

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/routetest"
)

func relBlob(v ...float32) []byte {
	b := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(x))
	}
	return b
}

// G264: getRelevantActivityContext in Go: best frame per session over the
// bar (here by score alone; the words are in relevantwords_test.go), the top
// three sessions (an untitled one keeps its slot but is not rendered), frames older than 24h and other dims left out.
func TestRelevantContext(t *testing.T) {
	db := routetest.DB(t, schema)
	ctx := context.Background()
	now := time.UnixMilli(100_000_000_000)
	ms := now.UnixMilli()
	mn := int64(60_000)
	if _, err := db.Exec(`INSERT INTO activity_sessions (id, started_at, duration_ms, app_names, analysis_status, analysis_title, analysis_description, project, created_at, updated_at) VALUES
		('A', ?, 125000, '[]', 'analyzed', 'Fix build', ?, 'alma', 1, 1),
		('B', ?, 60000, '[]', 'analyzed', 'Read docs', NULL, NULL, 1, 1),
		('D', ?, NULL, '[]', 'analyzed', 'Deploy', NULL, NULL, 1, 1),
		('E', ?, NULL, '[]', 'pending', NULL, NULL, NULL, 1, 1),
		('F', ?, NULL, '[]', 'analyzed', 'Old', NULL, NULL, 1, 1)`,
		ms-90*mn, "  line one\n\nline two  ", ms-120*mn, ms-5*mn, ms-3*mn, ms-25*60*mn); err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct {
		id, sess string
		at       int64
		vec      []byte
	}{
		{"a1", "A", ms - 1*mn, relBlob(1, 0, 0, 0)},
		{"a2", "A", ms - 2*mn, relBlob(0.9, 0.1, 0, 0)},
		{"b1", "B", ms - 3*mn, relBlob(0.8, 0.6, 0, 0)},
		{"c1", "C", ms - 4*mn, relBlob(0.7, 0.72, 0, 0)},
		{"d1", "D", ms - 5*mn, relBlob(3, 1, 0, 0)},
		{"e1", "E", ms - 6*mn, relBlob(1, 0.01, 0, 0)},
		{"z1", "A", ms - 7*mn, relBlob(0, 0, 0, 0)},
		{"g1", "G", ms - 8*mn, relBlob(1, 0, 0)},
		{"f1", "F", ms - 25*60*mn, relBlob(1, 0, 0, 0)},
	} {
		if _, err := db.Exec(`INSERT INTO activity_ocr_frames (id, snapshot_id, session_id, text, created_at, embedding) VALUES (?, 'p', ?, 't', ?, ?)`, f.id, f.sess, f.at, f.vec); err != nil {
			t.Fatal(err)
		}
	}
	var asked []string
	embed := func(_ context.Context, text string) ([]float32, error) {
		asked = append(asked, text)
		return []float32{2, 0, 0, 0}, nil
	}
	got, err := RelevantContext(ctx, db, now, "  fix the build \n", embed)
	want := "## Relevant past activity (matched to your message)\n" +
		"- 2h ago, ~2m: **Fix build** _[alma]_ —  line one line two  _(score 1.00)_\n" +
		"- 5m ago, ~0m: **Deploy** —  _(score 0.95)_"
	if err != nil || got != want || len(asked) != 1 || asked[0] != "fix the build" {
		t.Fatalf("%q %v %q", got, err, asked)
	}

	// Nothing to search, or nothing over the bar.
	asked = nil
	if got, err := RelevantContext(ctx, db, now, " \n ", embed); got != "" || err != nil || len(asked) != 0 {
		t.Fatal(got, err, asked)
	}
	low := func(context.Context, string) ([]float32, error) { return []float32{0, 0, 1, 0}, nil }
	if got, err := RelevantContext(ctx, db, now, "x", low); got != "" || err != nil {
		t.Fatal(got, err)
	}
	if got, err := RelevantContext(ctx, db, now, "x", func(context.Context, string) ([]float32, error) { return []float32{0, 0, 0, 0}, nil }); got != "" || err != nil {
		t.Fatal(got, err)
	}
	boom := errors.New("model")
	if _, err := RelevantContext(ctx, db, now, "x", func(context.Context, string) ([]float32, error) { return nil, boom }); !errors.Is(err, boom) {
		t.Fatal(err)
	}

	// Over 800 UTF-16 units: cut at 785 and marked.
	long := strings.Repeat("x", 300)
	if _, err := db.Exec(`UPDATE activity_sessions SET analysis_title = ?, analysis_status = 'analyzed' WHERE id IN ('A', 'D', 'E')`, long); err != nil {
		t.Fatal(err)
	}
	got, err = RelevantContext(ctx, db, now, "q", embed)
	if err != nil || len(toU16(got)) != 785+14 || !strings.HasSuffix(got, "\n… [truncated]") {
		t.Fatal(len(got), err)
	}

	// Nothing as young as a day, or no vector at all: not embedded.
	asked = nil
	if got, err := RelevantContext(ctx, db, now.Add(48*time.Hour), "q", embed); got != "" || err != nil || len(asked) != 0 {
		t.Fatal(got, err, asked)
	}
	if got, err := RelevantContext(ctx, routetest.DB(t, `CREATE TABLE activity_ocr_frames (id TEXT, session_id TEXT, embedding BLOB, created_at INTEGER)`), now, "q", embed); got != "" || err != nil || len(asked) != 0 {
		t.Fatal(got, err, asked)
	}

	// A blob bufferToFloat32 throws on: the search throws.
	if _, err := db.Exec(`UPDATE activity_ocr_frames SET embedding = x'000000' WHERE id = 'b1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := RelevantContext(ctx, db, now, "q", embed); !errors.Is(err, errRelBlob) {
		t.Fatal(err)
	}
}

func TestRelFixed2(t *testing.T) {
	for x, want := range map[float64]string{
		1: "1.00", 0.125: "0.13", 1.005: "1.00", 0.995: "0.99", 0.9999: "1.00",
		0.754: "0.75", 0.9486833: "0.95", -0.5: "-0.50", -0.001: "-0.00", 0: "0.00", 9.999: "10.00",
	} {
		if got := relFixed2(x); got != want {
			t.Errorf("%v: %s, want %s", x, got, want)
		}
	}
}
