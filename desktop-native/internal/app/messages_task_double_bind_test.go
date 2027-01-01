package app

import (
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestTaskResumeDoesNotBindRunTwice(t *testing.T) {
	const (
		thread = "t1144"
		mid    = "m1144"
		task   = "task-1144"
		owner  = "call-owner"
		resume = "call-resume"
		body   = "hello-from-run"
	)
	a := New()
	defer a.Close()
	a.launchUI = map[string]any{}
	writeIn, _ := json.Marshal(map[string]any{"file_path": "a.txt", "content": body})
	r := a.msgTools().subRun(api.MsgSubagentContext{
		TaskID: task, ThreadID: thread, ParentToolCallID: owner,
		ParentMessageID: mid, SubagentMessageID: "sub1",
	})
	r.acc = api.NewAccumulator(api.Message{ID: "sub1", ThreadID: thread, Message: api.UIMessage{
		ID: "sub1", Role: "assistant", Parts: []api.Part{{
			Type: "tool-Write", State: "output-available", ToolCallID: "w1", Input: writeIn,
		}},
	}})
	r.streaming = true

	taskPart := func(call string) api.Part {
		in, _ := json.Marshal(map[string]any{"description": "work", "prompt": "go"})
		out, _ := json.Marshal(map[string]any{"taskId": task, "status": "running"})
		return api.Part{Type: "tool-Task", State: "output-available", ToolCallID: call, Input: in, Output: out}
	}
	m := api.Message{ID: mid, ThreadID: thread, Message: api.UIMessage{
		ID: mid, Role: "assistant", Parts: []api.Part{taskPart(owner), taskPart(resume)},
	}}
	ts := a.state(thread)
	ts.data = &api.ThreadWithMessages{Thread: api.Thread{ID: thread}, Messages: []api.Message{m}}
	p := theme.Light()
	msgs := ts.data.Messages
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			a.msgRow(c, p, ts, msgs, 0, false, false)
		})
	}, 800, 900)
	tt.Frame()
	tt.Frame()
	if e, ok := a.msgState().failed[mid]; ok {
		t.Fatalf("row failed: %s", e)
	}
	if n := len(tt.FindAll(body)); n != 1 {
		t.Fatalf("transcript shown %d times, texts=%q", n, tt.Texts())
	}

	a.msgTools().taskSet["task:"+owner] = true
	a.msgTools().open["task:"+owner] = false
	tt.Frame()
	if e, ok := a.msgState().failed[mid]; ok {
		t.Fatalf("folded owner: %s", e)
	}
	if n := len(tt.FindAll(body)); n != 1 {
		t.Fatalf("resume card showed the run %d times, texts=%q", n, tt.Texts())
	}
}
