package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

func TestCompletedProcessTimeline(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	a, ts := tfScene(t)
	const bar = "5 steps · Worked for 43s"
	const update = "The test races the janitor"
	tt := ui.NewTester(a.View, 1200, 1400)
	check := func(summary, progress bool) {
		t.Helper()
		rfFrames(tt, 24)
		if tt.HasText(bar) != summary || tt.HasText(update) != progress || !tt.HasText("Fixed: Get now") {
			t.Fatalf("summary=%v progress=%v: %q", summary, progress, tt.Texts())
		}
	}
	check(false, true)
	a.settingsTree = map[string]any{"chat": map[string]any{"autoCollapseTurnProcess": true}}
	a.generating[ts.id] = true
	check(false, true)
	delete(a.generating, ts.id)
	check(true, false)
	if len(a.msgState().processOpen) != 0 {
		t.Fatal("drawing saved a default as a click")
	}
	for _, button := range []string{bar, bar, "Expand all", "Collapse all"} {
		open := !tt.HasText(update)
		if err := tt.Click(button); err != nil {
			t.Fatalf("%s: %v %q", button, err, tt.Texts())
		}
		check(true, open)
		if open {
			for _, want := range []string{tfThought1, tfCmd, tfThought2} {
				if !tt.HasText(want) {
					t.Fatalf("missing %q after %s: %q", want, button, tt.Texts())
				}
			}
		}
		delete(a.msgState().derived, ts.data.Messages[1].ID)
		check(true, open)
	}
}

func TestCompletedProcessBoundary(t *testing.T) {
	text := api.Part{Type: "text", Text: "answer"}
	file := api.Part{Type: "file", Filename: "report.csv", MediaType: "text/csv"}
	open := api.Part{Type: "text", Text: msgFence3 + "artifact:html:Page\n<p>hi"}
	close := api.Part{Type: "text", Text: "</p>\n" + msgFence3 + "\n\nDone."}
	blank := api.Part{Type: "text", Text: "  "}
	thought := api.Part{Type: "reasoning", Text: "thinking"}
	task := rfPart(t, `{"type":"tool-Task","toolCallId":"t","state":"output-available"}`)
	call := rfPart(t, `{"type":"tool-Bash","toolCallId":"c","state":"output-available"}`)
	wait := call
	wait.State = "approval-requested"
	ask := rfPart(t, `{"type":"tool-AskUserQuestion","toolCallId":"q","state":"input-available"}`)
	child := rfPart(t, `{"type":"text","text":"nested answer","parentToolCallId":"t"}`)
	for _, tc := range []struct {
		name   string
		parts  []api.Part
		answer int
	}{
		{"text only", []api.Part{text, text}, 0},
		{"no answer", []api.Part{thought, call, blank}, 0},
		{"promoted thought", []api.Part{call, thought}, 0},
		{"ends in work", []api.Part{thought, text, call}, 0},
		{"nested answer", []api.Part{task, child}, 0},
		{"approval", []api.Part{wait, text}, 0},
		{"question", []api.Part{call, ask, text}, 0},
		{"thought", []api.Part{thought, text}, 1},
		{"task", []api.Part{task, text}, 1},
		{"multiple final parts", []api.Part{task, text, text}, 1},
		{"file around paragraphs", []api.Part{call, file, text, file, text, blank, file}, 1},
		{"file only", []api.Part{call, file}, 0},
		{"artifact spans tool", []api.Part{open, call, close}, 0},
		{"artifact after update", []api.Part{text, call, open, close}, 0},
		{"artifact entirely in answer", []api.Part{call, open, close}, 1},
		{"generated widget", []api.Part{{Type: "tool-pieChart", State: "output-available"}, text}, 0},
		{"tool image", []api.Part{{Type: "tool-Bash", State: "output-available", Output: []byte(`{"image_url":"image.png"}`)}, text}, 0},
		{"completion card", []api.Part{call, {Type: "tool-AttemptCompletion", State: "output-available"}, text}, 0},
		{"mixed", []api.Part{text, thought, text, task, text, call, text, blank}, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := liveApp()
			a.settingsTree = map[string]any{"chat": map[string]any{"autoCollapseTurnProcess": true}}
			m := mustMsg("m", "assistant", "", 1)
			m.Message.Parts = tc.parts
			f, answer := a.completedProcess(&m, a.msgDerive(&m, false), false)
			if answer != tc.answer || (f.processKey != "") != (tc.answer > 0) {
				t.Fatalf("answer=%d fold=%+v", answer, f)
			}
		})
	}
}

func TestCompletedProcessKeepsVisibleOutput(t *testing.T) {
	a, ts := tfScene(t)
	a.settingsTree = map[string]any{"chat": map[string]any{"autoCollapseTurnProcess": true}}
	m := &ts.data.Messages[1]
	file := api.Part{Type: "file", Filename: "report.csv", MediaType: "text/csv", URL: "data:text/csv;base64,YQ=="}
	m.Message.Parts[3] = file
	file.Filename = "data.csv"
	m.Message.Parts = append(m.Message.Parts, file, api.Part{Type: "text", Text: "Final paragraph.", State: "done"})
	tt := ui.NewTester(a.View, 1200, 1400)
	rfFrames(tt, 24)
	for _, want := range []string{"report.csv", "Fixed: Get now", "data.csv", "Final paragraph."} {
		if !tt.HasText(want) || tt.HasText(tfCmd) {
			t.Fatalf("missing %q or work still visible: %q", want, tt.Texts())
		}
	}
}

func TestCompletedProcessPendingHandoff(t *testing.T) {
	a, ts := tfScene(t)
	a.settingsTree = map[string]any{"chat": map[string]any{"autoCollapseTurnProcess": true}}
	m := &ts.data.Messages[1]
	d := a.msgDerive(m, false)
	meta := map[string]any{"toolCallId": "c1"}
	for _, pending := range []*msgPendState{
		{approvals: []api.ApprovalRequest{{Metadata: meta}}},
		{questions: []api.QuestionRequest{{Metadata: meta}}},
		nil,
	} {
		a.msgPend = pending
		if _, answer := a.completedProcess(m, d, false); (answer > 0) != (pending == nil) {
			t.Fatalf("pending=%v answer=%d", pending, answer)
		}
	}
}

func TestCompletedProcessResumedReply(t *testing.T) {
	a, ts := liveApp()
	a.settingsTree = map[string]any{"chat": map[string]any{"autoCollapseTurnProcess": true}}
	msgs := ryMsgs(t)[:4]
	msgs[1].Metadata.OptimisticID = "send"
	a.generating[ts.id] = true
	fs, _, live := a.userTurnFold(ts, msgs, 0)
	if !live || len(fs) != 1 || fs[0].processKey != "" {
		t.Fatalf("live retry folded: %+v", fs)
	}
	delete(a.generating, ts.id)
	fs, units, live := a.userTurnFold(ts, msgs, 0)
	if live || units != 4 || len(fs) != 1 || fs[0].processKey != "process:send" {
		t.Fatalf("expected one completed process: %+v", fs)
	}
}
