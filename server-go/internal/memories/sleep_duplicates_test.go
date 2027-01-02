package memories

import (
	"encoding/json"
	"testing"
)

func TestSleepMergeDoesNotGrowOrDuplicateMemories(t *testing.T) {
	for _, tc := range []struct {
		name     string
		del      []string
		synth    []string
		want     string
		archived float64
	}{
		{"no originals archived", []string{}, []string{"combined"}, "content a|content b", 0},
		{"more syntheses than repeated deletes", []string{"a", "a"}, []string{"one", "two"}, "content a|content b", 0},
		{"repeats a remaining memory", []string{"a"}, []string{"content   b"}, "content b", 1},
		{"repeats within synthesis", []string{"a", "b"}, []string{"combined", "  combined   ", "combined"}, "combined", 2},
		{"valid merge", []string{"a", "b", "b"}, []string{"combined"}, "combined", 2},
		{"delete only", []string{"a"}, []string{}, "content b", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := merging(t)
			e.answer = func(ids []string) string {
				items := []map[string]string{}
				for _, c := range tc.synth {
					items = append(items, map[string]string{"content": c, "durability": "permanent"})
				}
				b, _ := json.Marshal(map[string]any{"delete": tc.del, "synthesize": items})
				return string(b)
			}
			if _, _, llm := e.run(t, nil); llm != tc.archived {
				t.Errorf("archived %v, want %v", llm, tc.archived)
			}
			if got := e.contents(t); got != tc.want {
				t.Errorf("memories = %q, want %q", got, tc.want)
			}
			if tc.name == "repeats a remaining memory" {
				if got := e.archived(t); got != "a>b:llm_merge" {
					t.Errorf("archive = %q, want a>b:llm_merge", got)
				}
			}
		})
	}
}
