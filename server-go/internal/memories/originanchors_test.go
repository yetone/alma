package memories

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func anchorMemory(t *testing.T, id string, anchors []anchor) *sleepMemory {
	t.Helper()
	arr := make([]any, len(anchors))
	for i, a := range anchors {
		arr[i] = a.object()
	}
	meta := jsonx.NewObject()
	meta.Set("originAnchors", arr)
	return &sleepMemory{id: id, metadata: meta, createdAt: "2026-12-01T00:00:00.000Z"}
}

func manyAnchors(n int, tz string) []anchor {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	out := make([]anchor, n)
	for i := range out {
		out[i] = anchor{
			messageID: fmt.Sprintf("m-%04d", i),
			sentAt:    base.Add(time.Duration(i) * time.Hour).Format("2006-01-02T15:04:05.000Z"),
			timeZone:  tz,
		}
	}
	return out
}

func TestBuildSynthesisMetadataCapsOriginAnchors(t *testing.T) {
	anchors := manyAnchors(300, "Asia/Shanghai")
	// Reverse the cluster order so the output order comes from sorting.
	m1 := anchorMemory(t, "a", anchors[:150])
	m2 := anchorMemory(t, "b", anchors[150:])
	meta, _, err := buildSynthesisMetadata([]*sleepMemory{m2, m1}, m1, "permanent")
	if err != nil {
		t.Fatal(err)
	}
	got := validatedMemoryAnchors(meta.Val("originAnchors"))
	if len(got) != maxAnchors {
		t.Fatalf("kept %d anchors, want %d", len(got), maxAnchors)
	}
	half := maxAnchors / 2
	for i := 0; i < half; i++ {
		if got[i] != anchors[i] {
			t.Errorf("early anchor %d = %+v, want %+v", i, got[i], anchors[i])
		}
		if got[half+i] != anchors[len(anchors)-half+i] {
			t.Errorf("late anchor %d = %+v, want %+v", i, got[half+i], anchors[len(anchors)-half+i])
		}
	}
	for i := 1; i < len(got); i++ {
		if got[i].sentAt < got[i-1].sentAt {
			t.Fatalf("anchors not sorted at %d: %s before %s", i, got[i-1].sentAt, got[i].sentAt)
		}
	}
}

func TestMemoryTemporalContextIsBounded(t *testing.T) {
	anchors := manyAnchors(400, "Asia/Shanghai")
	m := anchorMemory(t, "big", anchors)
	got := memoryTemporalContext(m)
	if len(got) > 400 {
		t.Fatalf("temporal context is %d chars: %s", len(got), got)
	}
	if !strings.Contains(got, anchors[0].sentAt) || !strings.Contains(got, anchors[len(anchors)-1].sentAt) {
		t.Errorf("missing first/last time: %s", got)
	}
	if !strings.Contains(got, "400 source messages") {
		t.Errorf("missing source count: %s", got)
	}
	if strings.Contains(got, `"messageId"`) || strings.Contains(got, "m-0000") {
		t.Errorf("renders raw anchor ids: %s", got)
	}
	// Many distinct long zones are capped to three plus a count.
	zones := []string{"Zone/One", "Zone/Two", "Zone/Three", "Zone/Four", "Zone/Five"}
	for i := range anchors {
		anchors[i].timeZone = zones[i%len(zones)] + strings.Repeat("A", 80)
	}
	summary := sourceSpan(anchors)
	if len(summary) > 500 {
		t.Fatalf("summary is %d chars: %s", len(summary), summary)
	}
	if !strings.Contains(summary, "and 2 more") {
		t.Errorf("missing capped zone count: %s", summary)
	}
}

func TestFormatMemoriesForContextBoundsTwentyMemories(t *testing.T) {
	anchors := manyAnchors(400, "Asia/Shanghai")
	results := make([]any, 20)
	for i := range results {
		m := anchorMemory(t, fmt.Sprintf("m%d", i), anchors)
		results[i] = obj(
			"id", m.id,
			"content", strings.Repeat("x", 100),
			"createdAt", "2026-12-01T00:00:00.000Z",
			"metadata", m.metadata,
		)
	}
	out, ok := formatMemoriesForContext(results)
	if !ok {
		t.Fatal("formatMemoriesForContext refused the results")
	}
	if len(out) > 16000 {
		t.Fatalf("20 memories formatted to %d chars", len(out))
	}
	if strings.Contains(out, `"messageId"`) {
		t.Fatal("formatted context renders raw anchor JSON")
	}
	if strings.Count(out, "400 source messages") != 20 {
		t.Fatalf("expected 20 bounded source spans, got %d", strings.Count(out, "400 source messages"))
	}
}

func TestLegacyAnchorsStillAcceptedForIdentity(t *testing.T) {
	anchors := manyAnchors(300, "Asia/Shanghai")
	legacy := make([]any, len(anchors))
	for i, a := range anchors {
		legacy[i] = a.object()
	}
	if got := validatedMemoryAnchors(legacy); len(got) != 300 {
		t.Fatalf("validated %d legacy anchors, want 300", len(got))
	}
	changed := append([]anchor(nil), anchors...)
	changed[150].messageID = "other"
	a := anchorMemory(t, "a", anchors)
	b := anchorMemory(t, "b", changed)
	if temporalDuplicateIdentity(a) == temporalDuplicateIdentity(b) {
		t.Fatal("identity ignored a stored anchor outside the capped window")
	}
}
