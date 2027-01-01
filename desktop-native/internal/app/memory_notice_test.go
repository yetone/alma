package app

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// X: Xezn_w — a gateway with no embedding model left memory silently off.
// The server's reason reaches Settings → Memory, whose panel stays until a
// search runs again. Nothing pops up for it: memory works by words then, and
// a new user got an error card over their first chat (postmortem 865).
func TestMemoryNoticeNoEmbeddingModel(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	a := New()
	a.current = "t1"
	progress := func(thread, data string) {
		var m map[string]any
		_ = json.Unmarshal([]byte(data), &m)
		m["threadId"] = thread
		b, _ := json.Marshal(m)
		a.handleEvent(api.Event{Type: "memory_retrieval_progress", Data: b})
	}

	// Another thread's turn still counts: the setup is the app's.
	for _, thread := range []string{"other", "t1"} {
		progress(thread, `{"stage":"ready","message":"No embedding model","retrievedMemories":[],"noEmbeddingModel":true}`)
		if len(a.toasts) != 0 {
			t.Fatalf("toasted %q", a.toasts[0].title)
		}
		if title, detail := a.memNoticeText(); title != "Memory has no embedding model" || detail == "" {
			t.Fatalf("settings panel %q %q", title, detail)
		}
	}

	// Searching and the stages before ready leave it alone; a ready search clears it.
	progress("t1", `{"stage":"searching","message":"Searching memories..."}`)
	if title, _ := a.memNoticeText(); title == "" {
		t.Fatal("a stage before ready cleared the notice")
	}
	progress("t1", `{"stage":"ready","message":"No relevant memories found","retrievedMemories":[]}`)
	if title, _ := a.memNoticeText(); title != "" {
		t.Fatalf("a search that ran left %q", title)
	}
}

func TestMemoryNoticeFailure(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	a := New()
	fail := `{"threadId":"t1","stage":"ready","message":"Memory retrieval failed","retrievedMemories":[],"error":"404 model not found"}`
	a.handleEvent(api.Event{Type: "memory_retrieval_progress", Data: json.RawMessage(fail)})
	a.handleEvent(api.Event{Type: "memory_retrieval_progress", Data: json.RawMessage(fail)})
	if len(a.toasts) != 1 || a.toasts[0].title != "Memory's embedding model failed" {
		t.Fatalf("toasts %d", len(a.toasts))
	}
	if title, detail := a.memNoticeText(); title != "Memory's embedding model failed" || detail != "404 model not found" {
		t.Fatalf("settings panel %q %q", title, detail)
	}
	// Picking another model clears it, and its own failure is news again.
	a.memNoticeClear()
	if title, _ := a.memNoticeText(); title != "" {
		t.Fatal("not cleared")
	}
	a.handleEvent(api.Event{Type: "memory_retrieval_progress", Data: json.RawMessage(fail)})
	if len(a.toasts) != 2 {
		t.Fatalf("new model's failure not toasted: %d", len(a.toasts))
	}
}
