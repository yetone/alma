package herdr

import (
	"reflect"
	"strings"
	"testing"
)

func TestCodexQueuedQuestionsDetection(t *testing.T) {
	single := strings.Join([]string{
		"• Working on deployment…",
		"",
		"• Queued follow-up inputs",
		"  ? 1 question",
		"    ⇧← to answer",
		"",
		"› ",
		"  ? for shortcuts",
	}, "\n")

	if !ScreenDialog(single) {
		t.Fatal("ScreenDialog should detect Codex queued question indicator")
	}
	if InputBoxShows(single) {
		t.Fatal("InputBoxShows should be false while Codex queued question indicator is visible")
	}
	p := ParsePrompt(single)
	if p == nil {
		t.Fatal("ParsePrompt returned nil for Codex queued question")
	}
	if p.Question == nil || *p.Question != "1 question waiting" {
		t.Fatalf("question = %v", p.Question)
	}
	if len(p.Options) != 1 || !reflect.DeepEqual(p.Options[0].Keys, [][]string{{"shift+left"}}) {
		t.Fatalf("options = %+v", p.Options)
	}

	multi := strings.Join([]string{
		"Here are the next steps:",
		"1. Build the project",
		"2. Run the unit tests",
		"",
		"• Queued follow-up inputs",
		"  ? 2 questions",
		"    ⇧← to answer",
		"",
		"› ",
		"  ? for shortcuts",
	}, "\n")
	pm := ParsePrompt(multi)
	if pm == nil || pm.Question == nil || *pm.Question != "2 questions waiting" {
		t.Fatalf("multi prompt = %+v", pm)
	}
	if len(pm.Options) != 1 || !reflect.DeepEqual(pm.Options[0].Keys, [][]string{{"shift+left"}}) {
		t.Fatalf("multi options = %+v", pm.Options)
	}

	// Normal queued follow-up user message (no "? N question" / "⇧← to answer")
	// must NOT be mistaken for a pending question prompt.
	queuedMsg := strings.Join([]string{
		"• Queued follow-up inputs",
		"  fix the lint error next",
		"  ↑ to edit last queued message",
	}, "\n")
	if ParsePrompt(queuedMsg) != nil {
		t.Fatal("normal queued user message falsely parsed as prompt")
	}
}

func TestAlignPromptCodexQueuedMultiQuestion(t *testing.T) {
	screen := strings.Join([]string{
		"• Queued follow-up inputs",
		"  ? 2 questions",
		"    ⇧← to answer",
	}, "\n")
	raw := ParsePrompt(screen)
	if raw == nil {
		t.Fatal("ParsePrompt returned nil")
	}

	q1 := "Which mode do you prefer?"
	q2 := "Enter a verification word."
	call := ToolCall{
		ID:   "call_async_1",
		Name: "ask_user_question",
		Done: false,
		Input: map[string]any{
			"questions": []any{
				map[string]any{
					"question": q1,
					"options":  []any{map[string]any{"label": "Option A"}, map[string]any{"label": "Option B"}},
				},
				map[string]any{
					"question": q2,
					"options":  []any{},
				},
			},
		},
	}

	// Before answering: banner aligns to Q1 (Question 1/2) and previews options + Q2.
	p1 := AlignPrompt(raw, []ToolCall{call})
	if p1.Question == nil || *p1.Question != q1 {
		t.Fatalf("p1 question = %v, want %q", p1.Question, q1)
	}
	if p1.Header == nil || *p1.Header != "Question 1/2" {
		t.Fatalf("p1 header = %v, want Question 1/2", p1.Header)
	}
	if p1.Context == nil || !strings.Contains(strings.Join(p1.Context.Detail, "\n"), "Next: "+q2) {
		t.Fatalf("p1 context = %+v, want Next: %q", p1.Context, q2)
	}

	// After Q1 is answered (partial reply), banner advances to Q2 (Question 2/2).
	call.Result = `Your questions have been answered: "` + q1 + `"="Option A". You can now continue with these answers in mind.`
	p2 := AlignPrompt(raw, []ToolCall{call})
	if p2.Question == nil || *p2.Question != q2 {
		t.Fatalf("p2 question = %v, want %q", p2.Question, q2)
	}
	if p2.Header == nil || *p2.Header != "Question 2/2" {
		t.Fatalf("p2 header = %v, want Question 2/2", p2.Header)
	}
}
