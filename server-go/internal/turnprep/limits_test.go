package turnprep

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func limitsFile(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	if body != "" {
		if err := os.WriteFile(filepath.Join(dir, "context-limits.json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func readLimits(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "context-limits.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// contextLimits.ts recordRejection's guards: no key, not finite, <= 1000,
// and a rejection at or below the new one already.
func TestApplyRejectionGuards(t *testing.T) {
	store := jsonx.NewObject()
	for _, n := range []float64{1000, 999, math.NaN(), math.Inf(1), -5} {
		if ApplyRejection(store, "p:m", n, 1) {
			t.Errorf("%v recorded", n)
		}
	}
	if ApplyRejection(store, "", 5000, 1) {
		t.Error("empty key recorded")
	}
	if !ApplyRejection(store, "p:m", 5000, 1) || ApplyRejection(store, "p:m", 5000, 2) || ApplyRejection(store, "p:m", 6000, 3) {
		t.Fatal("keeps the smallest")
	}
	if !ApplyRejection(store, "p:m", 4000, 4) {
		t.Fatal("a smaller one replaces it")
	}
	if got := string(jsonx.Marshal(store)); got != `{"p:m":{"rejectedAt":4000,"updatedAt":4}}` {
		t.Fatal(got)
	}
}

// The file as Node's persist writes it: acceptedAt kept, the key keeps its
// place, entries without a numeric rejectedAt dropped (initContextLimits).
func TestRecordRejectionFile(t *testing.T) {
	dir := limitsFile(t, `{"a:x":{"rejectedAt":9000,"acceptedAt":7000,"updatedAt":1},"bad":{"rejectedAt":"no"},"b:y":{"rejectedAt":3000,"updatedAt":2}}`)
	changed, err := RecordRejection(dir, "a:x", 8000, 42)
	if err != nil || !changed {
		t.Fatal(changed, err)
	}
	want := "{\n  \"a:x\": {\n    \"rejectedAt\": 8000,\n    \"acceptedAt\": 7000,\n    \"updatedAt\": 42\n  },\n  \"b:y\": {\n    \"rejectedAt\": 3000,\n    \"updatedAt\": 2\n  }\n}"
	if got := readLimits(t, dir); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if changed, _ := RecordRejection(dir, "b:y", 3500, 43); changed {
		t.Fatal("larger than the bound")
	}
	if got := readLimits(t, dir); got != want {
		t.Fatal("an unchanged store is not rewritten")
	}
	changed, _ = RecordRejection(dir, "c:z", 20000, 44)
	if r, ok := RejectionAt(dir, "c:z"); !changed || !ok || r != 20000 {
		t.Fatal(changed, r, ok)
	}
	if w, ok := EffectiveContextWindow(ObservedLimits(dir), "c:z", 128000, 0); !ok || w != 17000 {
		t.Fatalf("the compaction reader sees it: %v %v", w, ok)
	}
	if changed, err := RecordRejection("", "c:z", 1500, 1); changed || err != nil {
		t.Fatal("no data directory: nothing")
	}
}

func TestRecordRejectionNoFile(t *testing.T) {
	dir := limitsFile(t, "")
	if _, ok := RejectionAt(dir, "p:m"); ok {
		t.Fatal("no file, no entry")
	}
	if want, changes := ExpectRejection(dir, "p:m", 50000); want != 50000 || !changes {
		t.Fatal(want, changes)
	}
	if want, changes := ExpectRejection(dir, "p:m", 500); want != 0 || changes {
		t.Fatal(want, changes)
	}
	if changed, err := RecordRejection(dir, "p:m", 50000, 7); !changed || err != nil {
		t.Fatal(changed, err)
	}
	if got := readLimits(t, dir); got != "{\n  \"p:m\": {\n    \"rejectedAt\": 50000,\n    \"updatedAt\": 7\n  }\n}" {
		t.Fatal(got)
	}
	if want, changes := ExpectRejection(dir, "p:m", 60000); want != 50000 || changes {
		t.Fatal(want, changes)
	}
}

func TestRecordAcceptance(t *testing.T) {
	dir := limitsFile(t, `{"a:x":{"rejectedAt":9000,"updatedAt":1},"b:y":{"rejectedAt":3000,"acceptedAt":2500,"updatedAt":2}}`)
	for _, c := range []struct {
		key string
		n   float64
	}{{"", 5000}, {"a:x", 1000}, {"a:x", math.NaN()}, {"a:x", math.Inf(1)}, {"b:y", 2500}, {"b:y", 2000}} {
		if changed, err := RecordAcceptance(dir, c.key, c.n, 9); changed || err != nil {
			t.Fatalf("%q %v: Node's recordAcceptance returns early", c.key, c.n)
		}
	}
	if changed, err := RecordAcceptance(dir, "a:x", 7000, 42); !changed || err != nil {
		t.Fatal(changed, err)
	}
	if changed, err := RecordAcceptance(dir, "b:y", 2600, 43); !changed || err != nil {
		t.Fatal(changed, err)
	}
	// A key with no entry gets one (Discord: tangcuyu).
	if changed, err := RecordAcceptance(dir, "c:z", 5000, 44); !changed || err != nil {
		t.Fatal(changed, err)
	}
	want := "{\n  \"a:x\": {\n    \"rejectedAt\": 9000,\n    \"updatedAt\": 42,\n    \"acceptedAt\": 7000\n  },\n  \"b:y\": {\n    \"rejectedAt\": 3000,\n    \"acceptedAt\": 2600,\n    \"updatedAt\": 43\n  },\n  \"c:z\": {\n    \"acceptedAt\": 5000,\n    \"updatedAt\": 44\n  }\n}"
	if got := readLimits(t, dir); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if changed, err := RecordAcceptance("", "a:x", 8000, 1); changed || err != nil {
		t.Fatal("no data directory: nothing")
	}
}

// LimitKey is contextLimitKey: provider:model, the model id alone when the
// provider is unknown (Discord: kenton).
func TestLimitKey(t *testing.T) {
	if got := LimitKey("workbuddy", "deepseek-v4.1-flash"); got != "workbuddy:deepseek-v4.1-flash" {
		t.Fatal(got)
	}
	if got := LimitKey("", "m"); got != "m" {
		t.Fatal(got)
	}
	dir := t.TempDir()
	if _, err := RecordRejection(dir, LimitKey("gateway", "m"), 100000, 1); err != nil {
		t.Fatal(err)
	}
	if w, _ := EffectiveContextWindow(ObservedLimits(dir), LimitKey("workbuddy", "m"), 1000000, 0); w != 1000000 {
		t.Fatalf("another provider's refusal clamped this one to %v", w)
	}
}
