package herdrtranscript

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLatestTurnStartPastTailClaudeAndQueued(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "claude.jsonl")
	pad := strings.Repeat("x", 1600)
	var b strings.Builder
	b.WriteString(`{"type":"user","uuid":"u1","timestamp":"2026-11-12T01:00:00.000Z","message":{"role":"user","content":"start the long task"}}` + "\n")
	for i := 0; i < 80; i++ {
		fmt.Fprintf(&b, `{"type":"assistant","uuid":"a%d","timestamp":"2026-11-12T01:01:%02d.000Z","message":{"role":"assistant","content":[{"type":"text","text":"%s"}]}}`+"\n", i, i%60, pad)
	}
	// Mid-turn queued user message in the loaded tail must not replace the turn start.
	b.WriteString(`{"type":"attachment","uuid":"q1","timestamp":"2026-11-12T01:15:00.000Z","attachment":{"type":"queued_command","prompt":"after this"}}` + "\n")
	if err := os.WriteFile(file, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	tr := &Transcript{Path: file, Format: Claude}
	page, err := tr.ReadBefore(-1, 5)
	if err != nil {
		t.Fatal(err)
	}
	if page.Start <= 0 {
		t.Fatalf("expected paged tail (page.Start > 0), got %d", page.Start)
	}
	if ts := latestUserItemTime(page.Items); ts != "" {
		t.Fatalf("expected no non-queued user item in tail page, got %q", ts)
	}
	got, err := tr.LatestTurnStart(page)
	if err != nil {
		t.Fatal(err)
	}
	const want = "2026-11-12T01:00:00.000Z"
	if got != want {
		t.Fatalf("LatestTurnStart(page) = %q, want %q", got, want)
	}
	// Passing nil (historical `before=` requests) still resolves the latest turn start.
	gotNil, err := tr.LatestTurnStart(nil)
	if err != nil {
		t.Fatal(err)
	}
	if gotNil != want {
		t.Fatalf("LatestTurnStart(nil) = %q, want %q", gotNil, want)
	}
}

func TestLatestTurnStartPastTailCodexAndPi(t *testing.T) {
	dir := t.TempDir()
	pad := strings.Repeat("y", 1600)

	// Codex
	codexFile := filepath.Join(dir, "codex.jsonl")
	var cb strings.Builder
	cb.WriteString(`{"timestamp":"2026-11-12T02:00:00.000Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"build it"}]}}` + "\n")
	for i := 0; i < 80; i++ {
		fmt.Fprintf(&cb, `{"timestamp":"2026-11-12T02:01:%02d.000Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"%s"}]}}`+"\n", i%60, pad)
	}
	if err := os.WriteFile(codexFile, []byte(cb.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	codexTr := &Transcript{Path: codexFile, Format: Codex}
	codexPage, err := codexTr.ReadBefore(-1, 5)
	if err != nil {
		t.Fatal(err)
	}
	if codexPage.Start <= 0 {
		t.Fatalf("codex expected paged tail, got start=%d", codexPage.Start)
	}
	if got, err := codexTr.LatestTurnStart(codexPage); err != nil || got != "2026-11-12T02:00:00.000Z" {
		t.Fatalf("codex LatestTurnStart = %q, err=%v", got, err)
	}

	// Pi
	piFile := filepath.Join(dir, "pi.jsonl")
	var pb strings.Builder
	pb.WriteString(`{"type":"session","id":"s1","cwd":"/work","timestamp":"2026-11-12T03:00:00.000Z"}` + "\n")
	pb.WriteString(`{"type":"message","id":"u1","timestamp":"2026-11-12T03:00:05.000Z","message":{"role":"user","content":[{"type":"text","text":"run checks"}]}}` + "\n")
	for i := 0; i < 80; i++ {
		fmt.Fprintf(&pb, `{"type":"message","id":"a%d","timestamp":"2026-11-12T03:01:%02d.000Z","message":{"role":"assistant","content":[{"type":"text","text":"%s"}]}}`+"\n", i, i%60, pad)
	}
	if err := os.WriteFile(piFile, []byte(pb.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	piTr := &Transcript{Path: piFile, Format: Pi}
	piPage, err := piTr.ReadBefore(-1, 5)
	if err != nil {
		t.Fatal(err)
	}
	if piPage.Start <= 0 {
		t.Fatalf("pi expected paged tail, got start=%d", piPage.Start)
	}
	if got, err := piTr.LatestTurnStart(piPage); err != nil || got != "2026-11-12T03:00:05.000Z" {
		t.Fatalf("pi LatestTurnStart = %q, err=%v", got, err)
	}
}

func TestLatestTurnStartPastTailAgyAndRewind(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "agy.jsonl")
	pad := strings.Repeat("z", 1200)
	var b strings.Builder
	b.WriteString(`{"step_index":0,"type":"USER_INPUT","created_at":"2026-11-12T04:00:00Z","content":"<USER_REQUEST>\ninitial task\n</USER_REQUEST>"}` + "\n")
	b.WriteString(`{"step_index":1,"type":"PLANNER_RESPONSE","created_at":"2026-11-12T04:00:01Z","content":"working"}` + "\n")
	// Abandoned branch: user message at step 2 will be rewound by step 1 below.
	b.WriteString(`{"step_index":2,"type":"USER_INPUT","created_at":"2026-11-12T04:05:00Z","content":"<USER_REQUEST>\nabandoned turn\n</USER_REQUEST>"}` + "\n")
	b.WriteString(`{"step_index":3,"type":"PLANNER_RESPONSE","created_at":"2026-11-12T04:05:01Z","content":"abandoned"}` + "\n")
	// Rewind back to step 1 and run 80 steps past the 60-item tail without a new USER_INPUT.
	for i := 1; i <= 80; i++ {
		fmt.Fprintf(&b, `{"step_index":%d,"type":"PLANNER_RESPONSE","created_at":"2026-11-12T04:10:%02dZ","content":"%s"}`+"\n", i, i%60, pad)
	}
	if err := os.WriteFile(file, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	tr := &Transcript{Path: file, Format: Agy}
	page, err := tr.ReadBefore(-1, 5)
	if err != nil {
		t.Fatal(err)
	}
	if page.Start <= 0 {
		t.Fatalf("agy expected paged tail, got start=%d", page.Start)
	}
	if ts := latestUserItemTime(page.Items); ts != "" {
		t.Fatalf("expected no user item in tail page, got %q", ts)
	}
	got, err := tr.LatestTurnStart(page)
	if err != nil {
		t.Fatal(err)
	}
	// Must skip rewound step 2 (04:05:00Z) and return active step 0 (04:00:00Z).
	if got != "2026-11-12T04:00:00Z" {
		t.Fatalf("agy LatestTurnStart = %q, want %q", got, "2026-11-12T04:00:00Z")
	}
}
