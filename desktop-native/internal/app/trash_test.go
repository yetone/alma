package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A restored thread comes back into the sidebar although its delete left
// a tombstone, whether the restore's reply or thread_created comes first.
func TestTrashRestoreClearsTombstone(t *testing.T) {
	a := New()
	a.threads = []api.Thread{{ID: "keep", Title: "Keep", UpdatedAt: "2026-11-20T10:00:00.000Z"}}
	a.threads = append(a.threads, api.Thread{ID: "x", Title: "Trip", UpdatedAt: "2026-11-24T10:00:00.000Z"})
	a.removeThread("x")
	a.mergeThreadMeta(api.Thread{ID: "x", Title: "Trip (late echo)"})
	if a.threadByID("x") != nil {
		t.Fatal("a late echo revived a deleted thread")
	}
	a.trashUpsert(api.Thread{ID: "x", Title: "Trip", UpdatedAt: "2026-11-24T10:00:00.000Z"})
	if th := a.threadByID("x"); th == nil || th.Title != "Trip" {
		t.Fatalf("restore: %+v", a.threads)
	}
	if a.threads[0].ID != "x" {
		t.Fatalf("order: %+v", a.threads)
	}

	a.removeThread("x")
	data, _ := json.Marshal(api.Thread{ID: "x", Title: "Trip", UpdatedAt: "2026-11-24T10:00:00.000Z"})
	a.handleEvent(api.Event{Type: "thread_created", Data: data})
	if a.threadByID("x") == nil {
		t.Fatal("thread_created after a restore elsewhere was dropped")
	}
	a.trashUpsert(api.Thread{ID: "x", Title: "Trip", UpdatedAt: "2026-11-24T10:00:00.000Z"}) // the reply after the event
	n := 0
	for _, th := range a.threads {
		if th.ID == "x" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("restored twice: %+v", a.threads)
	}
}

func TestTrashDaysLeftLabel(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		left time.Duration
		want string
	}{
		{30 * 24 * time.Hour, "30 days left"},
		{36 * time.Hour, "2 days left"},
		{5 * time.Hour, "1 day left"},
		{-time.Hour, "1 day left"}, // due, not purged yet
	} {
		if got := trashDaysLeft(api.TrashedThread{ExpiresAt: now.Add(tc.left)}, now); got != tc.want {
			t.Errorf("%v: %q, want %q", tc.left, got, tc.want)
		}
	}
	if got := trashTitle(api.TrashedThread{}); got != api.NewThreadTitle {
		t.Errorf("untitled: %q", got)
	}
}

func TestTrashEmptyAllDesc(t *testing.T) {
	if got, want := trashEmptyAllDesc(1), "1 chat will be deleted for good. This can't be undone."; got != want {
		t.Errorf("singular = %q, want %q", got, want)
	}
	if got, want := trashEmptyAllDesc(3), "3 chats will be deleted for good. This can't be undone."; got != want {
		t.Errorf("plural = %q, want %q", got, want)
	}
}

func TestTrashEmptyAllDialogFlow(t *testing.T) {
	var mu sync.Mutex
	var purged []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/trash/threads/") {
			id := strings.TrimPrefix(r.URL.Path, "/api/trash/threads/")
			mu.Lock()
			purged = append(purged, id)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	ch := make(chan func(), 64)
	a := New()
	defer a.cancel()
	a.post = func(fn func()) { ch <- fn }
	cl := api.NewClient(srv.URL)
	a.client = cl
	a.trash.client = cl
	a.trash.open = true
	a.trash.loaded = true

	pal := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Fill().Children(func() {
			a.trashDialog(c, pal)
		})
	}, 600, 480)

	drain := func() {
		for {
			select {
			case fn := <-ch:
				fn()
			default:
				return
			}
		}
	}
	settle := func() {
		for range 3 {
			drain()
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
		}
	}

	// Empty list: button is not shown.
	settle()
	if tt.HasText("Empty Recently Deleted") {
		t.Fatalf("Empty Recently Deleted shown for empty list: %q", tt.Texts())
	}

	// Populated list: button appears, Cancel preserves items, Delete All purges them.
	now := time.Now().UTC()
	a.trash.list = []api.TrashedThread{
		{ID: "tr-1", Title: "Temp note 1", ExpiresAt: now.Add(10 * 24 * time.Hour)},
		{ID: "tr-2", Title: "Temp note 2", ExpiresAt: now.Add(5 * 24 * time.Hour)},
	}
	settle()
	if !tt.HasText("Empty Recently Deleted") {
		t.Fatalf("Empty Recently Deleted missing: %q", tt.Texts())
	}

	tt.Click("Empty Recently Deleted")
	settle()
	if !a.trash.emptyConfirm {
		t.Fatal("clicking Empty Recently Deleted did not open confirm dialog")
	}
	if !tt.HasText("2 chats will be deleted for good. This can't be undone.") {
		t.Fatalf("confirm dialog missing count text: %q", tt.Texts())
	}

	tt.Click("Cancel")
	settle()
	if a.trash.emptyConfirm {
		t.Fatal("Cancel did not dismiss confirm dialog")
	}
	if len(a.trash.list) != 2 {
		t.Fatalf("Cancel altered list: %+v", a.trash.list)
	}
	mu.Lock()
	if len(purged) != 0 {
		t.Fatalf("Cancel triggered purge requests: %v", purged)
	}
	mu.Unlock()

	tt.Click("Empty Recently Deleted")
	settle()
	if !a.trash.emptyConfirm {
		t.Fatalf("second click did not open confirm dialog; texts=%q", tt.Texts())
	}
	tt.Click("Delete All")
	tt.Frame()

	deadline := time.After(5 * time.Second)
	for len(a.trash.list) > 0 || a.trash.emptying {
		select {
		case fn := <-ch:
			fn()
		case <-deadline:
			t.Fatalf("timed out waiting for trashEmptyAll (list=%d emptying=%v)", len(a.trash.list), a.trash.emptying)
		}
	}
	settle()

	mu.Lock()
	gotPurged := append([]string(nil), purged...)
	mu.Unlock()
	if len(gotPurged) != 2 || gotPurged[0] != "tr-1" || gotPurged[1] != "tr-2" {
		t.Fatalf("purged = %v, want [tr-1 tr-2]", gotPurged)
	}
	if !tt.HasText("No Recently Deleted Chats") {
		t.Fatalf("empty state not shown after emptying: %q", tt.Texts())
	}
	if tt.HasText("Empty Recently Deleted") {
		t.Fatalf("Empty Recently Deleted still shown after list emptied: %q", tt.Texts())
	}
}

func TestTrashEmptyAllHandlesNotFoundAndPartialError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/api/trash/threads/")
		switch id {
		case "ok-1":
			w.WriteHeader(http.StatusNoContent)
		case "gone-2":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"Deleted thread not found"}`))
		case "fail-3":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"disk busy"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ch := make(chan func(), 16)
	a := New()
	defer a.cancel()
	a.post = func(fn func()) { ch <- fn }
	cl := api.NewClient(srv.URL)
	a.client = cl
	a.trash.client = cl
	a.trash.loaded = true
	a.trash.list = []api.TrashedThread{
		{ID: "ok-1", Title: "One"},
		{ID: "gone-2", Title: "Two"},
		{ID: "fail-3", Title: "Three"},
	}

	a.trashEmptyAll()
	if !a.trash.emptying {
		t.Fatal("emptying flag not set")
	}
	select {
	case fn := <-ch:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for trashEmptyAll")
	}

	if a.trash.emptying {
		t.Fatal("emptying flag still set after completion")
	}
	if len(a.trash.list) != 1 || a.trash.list[0].ID != "fail-3" {
		t.Fatalf("remaining list = %+v, want only fail-3", a.trash.list)
	}
	if !strings.Contains(a.trash.err, "disk busy") {
		t.Fatalf("err = %q, want disk busy", a.trash.err)
	}
}
