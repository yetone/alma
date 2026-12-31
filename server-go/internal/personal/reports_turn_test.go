package personal

import (
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The run a thread is working on decides whether a resume there is reported.
func TestRunForThreadOpen(t *testing.T) {
	mk := func(status string) *jsonx.Object {
		o := jsonx.NewObject()
		o.Set("threadId", "bg")
		o.Set("status", status)
		return o
	}
	a := &Agent{}
	if a.runOpenLocked("bg") {
		t.Fatal("no run: open")
	}
	for status, want := range map[string]bool{"running": true, "waiting": true, "done": false, "failed": false} {
		a.st.runs = []*jsonx.Object{mk("running"), mk(status)} // the newest one counts
		if got := a.runOpenLocked("bg"); got != want {
			t.Errorf("%s: open %v", status, got)
		}
	}
	if a.runOpenLocked("other") {
		t.Fatal("another thread: open")
	}
}
