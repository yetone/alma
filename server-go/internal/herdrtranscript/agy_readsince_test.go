package herdrtranscript

import (
	"os"
	"path/filepath"
	"testing"
)

// TestAgyReadSinceReturnsNilWithActiveCeiling: when an agy index-only /rewind
// sets a ceiling on the transcript file, ReadSince(size) must return nil so
// /api/herdr/chat falls back to ReadBefore and sends the rewound full page
// instead of an empty delta past the abandoned steps.
func TestAgyReadSinceReturnsNilWithActiveCeiling(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "transcript.jsonl")
	data := "" +
		`{"step_index":0,"type":"user","content":"one"}` + "\n" +
		`{"step_index":1,"type":"assistant","content":"two"}` + "\n" +
		`{"step_index":2,"type":"user","content":"three"}` + "\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	tr := &Transcript{Path: path, Format: Agy}

	// Before rewind: ReadSince at EOF returns an empty delta.
	page, err := tr.ReadSince(st.Size(), 2000, 32<<20)
	if err != nil {
		t.Fatal(err)
	}
	if page == nil || len(page.Items) != 0 || page.Start != st.Size() {
		t.Fatalf("before ceiling: got %+v", page)
	}

	// Index-only rewind sets a ceiling at step 1 (mtime + 10s).
	moved, err := tr.AgyIndexed(&AgyIndex{Count: 1, At: float64(st.ModTime().UnixMilli() + 10_000)}, nil)
	if err != nil || !moved {
		t.Fatalf("AgyIndexed: moved=%v err=%v", moved, err)
	}
	defer func() {
		agyParseMu.Lock()
		delete(agyCeilings, path)
		agyParseMu.Unlock()
	}()

	page, err = tr.ReadSince(st.Size(), 2000, 32<<20)
	if err != nil {
		t.Fatal(err)
	}
	if page != nil {
		t.Fatalf("with active ceiling: expected nil from ReadSince, got %+v", page)
	}
}

func TestAgyPointStep(t *testing.T) {
	for _, tc := range []struct {
		id   string
		want float64
		ok   bool
	}{
		{"agy:0", 0, true},
		{"agy:20", 20, true},
		{"agy:2:0", 0, false},
		{"agy:2:thinking", 0, false},
		{"agy:-1", 0, false},
		{"agy:", 0, false},
		{"u1", 0, false},
	} {
		got, ok := AgyPointStep(tc.id)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("AgyPointStep(%q) = (%v, %v), want (%v, %v)", tc.id, got, ok, tc.want, tc.ok)
		}
	}
}

func TestAgyRewoundToZeroAndStaleIndex(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "transcript.jsonl")
	data := "" +
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"<USER_REQUEST>\nfirst\n</USER_REQUEST>"}` + "\n" +
		`{"step_index":1,"source":"SYSTEM","type":"ERROR_MESSAGE","error":"EOF"}` + "\n" +
		`{"step_index":2,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"<USER_REQUEST>\nsecond\n</USER_REQUEST>"}` + "\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	tr := &Transcript{Path: path, Format: Agy}
	t.Cleanup(func() {
		agyParseMu.Lock()
		delete(agyCeilings, path)
		agyParseMu.Unlock()
	})

	// Explicit rewind to step 0 (before the first message) cuts all steps,
	// moves the branch to c0, and invalidates ReadSince.
	moved, err := tr.AgyRewoundTo(0)
	if err != nil || !moved {
		t.Fatalf("AgyRewoundTo(0): moved=%v err=%v", moved, err)
	}
	if moved, err := tr.AgyRewoundTo(0); err != nil || moved {
		t.Fatalf("repeat AgyRewoundTo(0): moved=%v err=%v", moved, err)
	}
	if branch, err := tr.AgyBranch(); err != nil || branch != "c0" {
		t.Fatalf("AgyBranch = %q, %v; want c0", branch, err)
	}
	if has, err := tr.AgyHasCeiling(); err != nil || !has {
		t.Fatalf("AgyHasCeiling = %v, %v; want true", has, err)
	}
	if page, err := tr.ReadBefore(-1, 100); err != nil || len(page.Items) != 0 {
		t.Fatalf("ReadBefore with c0: items=%d err=%v", len(page.Items), err)
	}
	if page, err := tr.ReadSince(st.Size(), 2000, 32<<20); err != nil || page != nil {
		t.Fatalf("ReadSince with c0: page=%+v err=%v", page, err)
	}

	// A stale index row (e.g. step_count 2 from an earlier rewind) must not
	// raise the ceiling back up while the file size is unchanged.
	if moved, err := tr.AgyIndexed(&AgyIndex{Count: 2, At: float64(st.ModTime().UnixMilli() + 10_000)}, nil); err != nil || moved {
		t.Fatalf("stale AgyIndexed: moved=%v err=%v; want false", moved, err)
	}
	if branch, err := tr.AgyBranch(); err != nil || branch != "c0" {
		t.Fatalf("AgyBranch after stale index = %q, %v; want c0", branch, err)
	}

	// Appending a new step 0 clears the ceiling and switches to the file's
	// rewind branch.
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"<USER_REQUEST>\nfresh\n</USER_REQUEST>"}` + "\n")
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	page, err := tr.ReadBefore(-1, 100)
	if err != nil || len(page.Items) != 1 || page.Items[0].Text != "fresh" {
		t.Fatalf("ReadBefore after append: items=%+v err=%v", page.Items, err)
	}
}
