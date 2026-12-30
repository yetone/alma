package app

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func TestBotIMSendFile(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)
	ts := a.state("th")
	a.current = ts.id
	at := time.Now()
	standalone := botIMMsgAt(t, "file", "assistant", at)
	standalone.Message.Metadata = json.RawMessage(`{"endResources":[{"type":"file","path":"/tmp/报告.pdf","description":"Quarterly report"},{"type":"file","path":"/tmp/报告.pdf"}]}`)
	reply := botIMMsgAt(t, "reply", "assistant", at, map[string]any{"type": "text", "text": "All done."},
		map[string]any{"type": "tool-Write", "state": "done", "input": map[string]any{"file_path": "/tmp/internal.txt"}})
	ts.data = &api.ThreadWithMessages{Thread: api.Thread{ID: ts.id}, Messages: []api.Message{standalone, reply}}
	if !botIMVisible(&standalone) || botIMHasBubble(&standalone) {
		t.Fatal("a standalone file needs a row without an empty bubble")
	}
	tt := botIMTester(t, a, ts, false, false, 640)
	botIMPump(tt)
	if len(tt.FindAll("报告.pdf")) != 1 || !tt.HasText("Quarterly report") || !tt.HasText("All done.") {
		t.Fatalf("missing or duplicate standalone card: %q", tt.Texts())
	}
	// A second delivery updates just the metadata of an existing reply.
	ts.data.Messages[1].Metadata.Extra = map[string]json.RawMessage{
		"endResources": json.RawMessage(`[{"type":"file","path":"/tmp/data.csv","title":"Results"}]`),
	}
	botIMPump(tt)
	if !tt.HasText("Results") || tt.HasText("internal.txt") || !tt.HasText("All done.") {
		t.Fatalf("want only explicitly delivered files: %q", tt.Texts())
	}
	r, ok := tt.Find("报告.pdf")
	if !ok || r.W <= 0 {
		t.Fatalf("missing card title: %v", r)
	}
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	botIMPump(tt)
	if path := a.artS().files.pending; path != "/tmp/报告.pdf" {
		t.Fatalf("click requested preview of %q", path)
	}
}
