package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func TestACPCommandsOnReopen(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/threads/t1/providers/agent/acp-commands" {
			t.Errorf("unexpected request: %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		switch calls.Add(1) {
		case 1:
			io.WriteString(w, `{"commands":[{"name":"compact"}]}`)
		case 2:
			io.WriteString(w, `{"commands":[{"name":"compact"},{"name":"send-file","input":{"hint":"file"},"_meta":{"type":"skill","isBuiltIn":false}}]}`)
		case 3:
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		default:
			io.WriteString(w, `{"commands":[]}`)
		}
	}))
	defer srv.Close()
	a, ts := liveApp()
	a.cmpInit()
	ts.data.Model = "agent:model"
	a.threads[0].Model = ts.data.Model
	a.cmp.models = []api.CmpModel{{ProviderID: "agent", ProviderType: "acp", ID: "model"}}
	a.client = api.NewClient(srv.URL)
	a.ctx = t.Context()
	posted := make(chan func(), 8)
	a.post = func(fn func()) { posted <- fn }
	load := func(text string) {
		a.tk.plugAt = time.Now()
		a.cmpSlashRefresh("t1", text)
	}
	receive := func() {
		t.Helper()
		select {
		case fn := <-posted:
			fn()
		case <-time.After(5 * time.Second):
			t.Fatal("missing command response")
		}
	}
	load("/")
	load("/c")
	receive()
	load("/co")
	if l := a.tkACPList("t1"); l == nil || l.loading || len(l.cmds) != 1 || calls.Load() != 1 {
		t.Fatalf("unexpected cold commands or duplicate request: %+v", l)
	}
	load("")
	load("/send")
	if l := a.tkACPList("t1"); !l.loading || len(l.cmds) != 1 {
		t.Fatal("reopening should refresh while keeping the first batch visible")
	}
	receive()
	load("/send")
	cmds := a.tkACPList("t1").cmds
	if len(cmds) != 2 || cmds[1].Name != "send-file" || cmds[1].Input == nil || cmds[1].Input.Hint != "file" {
		t.Fatalf("missing late command or hint: %+v", cmds)
	}
	encoded, err := json.Marshal(cmds[1])
	var cmd struct {
		Meta map[string]any `json:"_meta"`
	}
	if err != nil || json.Unmarshal(encoded, &cmd) != nil || cmd.Meta["type"] != "skill" || cmd.Meta["isBuiltIn"] != false {
		t.Fatalf("missing metadata: %s", encoded)
	}
	if got := a.tkSlashItems(nil, "t1", "send", "send"); len(got) != 1 || got[0].label != "/send-file" {
		t.Fatalf("missing skill in picker: %v", got)
	}
	for _, want := range []int{2, 0} {
		load("")
		load("/")
		receive()
		if got := len(a.tkACPList("t1").cmds); got != want {
			t.Fatalf("got %d commands, want %d", got, want)
		}
	}
}
