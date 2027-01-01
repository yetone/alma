package inbox

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/server-go/internal/store"
)

func openStore(t *testing.T, path string) (*Store, *sql.DB) {
	t.Helper()
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return &Store{DB: func() *sql.DB { return db }}, db
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// What was asked when Alma stopped is asked by nobody after: a question can
// still be answered, an approval's command is gone.
func TestAskedOverARestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "chat_threads.db")
	s, _ := openStore(t, path)
	must(t, s.Open(ctx))
	must(t, s.AddAsked(ctx, Asked{ID: "q1", Kind: "question", ThreadID: "t1", Request: "{}", At: 5}))
	must(t, s.AddAsked(ctx, Asked{ID: "a1", Kind: "approval", ThreadID: "t1", Request: "{}", At: 6}))
	must(t, s.AddAsked(ctx, Asked{ID: "a2", Kind: "approval", ThreadID: "t2", Request: "{}", At: 7}))
	must(t, s.ExpireAsked(ctx, "a2"))
	list, err := s.Asked(ctx)
	must(t, err)
	if len(list) != 3 || list[0].ID != "q1" || list[0].Expired || !list[2].Expired {
		t.Fatalf("%+v", list)
	}
	again, _ := openStore(t, path)
	list, err = again.Asked(ctx)
	must(t, err)
	if len(list) != 2 || list[0].ID != "q1" || !list[0].Expired || list[1].ID != "a2" {
		t.Fatalf("%+v", list)
	}
	must(t, again.DropExpired(ctx, "t1"))
	must(t, again.DropAsked(ctx, "a2"))
	if list, _ = again.Asked(ctx); len(list) != 0 {
		t.Fatalf("%+v", list)
	}
}

func TestEventsAndMarks(t *testing.T) {
	ctx := context.Background()
	s, _ := openStore(t, filepath.Join(t.TempDir(), "chat_threads.db"))
	if e, err := s.Event(ctx, "alma:t"); err != nil || e.Key != "" {
		t.Fatal(e, err)
	}
	must(t, s.SetEvent(ctx, Event{Key: "alma:t", State: "finished", At: 10, MessageID: "m", Preview: "p"}))
	must(t, s.SetEvent(ctx, Event{Key: "alma:t", State: "failed", At: 11}))
	if e, err := s.Event(ctx, "alma:t"); err != nil || e != (Event{Key: "alma:t", State: "failed", At: 11}) {
		t.Fatal(e, err)
	}
	must(t, s.SetMark(ctx, "alma:t", func(m *Mark) { m.Read = 12 }))
	must(t, s.SetMark(ctx, "alma:t", func(m *Mark) { m.Kept = 13 }))
	must(t, s.SetMark(ctx, "herdr:p", func(m *Mark) { m.Dismissed = "x" }))
	marks, err := s.Marks(ctx)
	must(t, err)
	if marks["alma:t"] != (Mark{Read: 12, Kept: 13}) || marks["herdr:p"].Dismissed != "x" {
		t.Fatalf("%+v", marks)
	}
	must(t, s.Forget(ctx, "alma:t", "t"))
	if marks, _ = s.Marks(ctx); len(marks) != 1 {
		t.Fatalf("%+v", marks)
	}
	if events, _ := s.Events(ctx); len(events) != 0 {
		t.Fatalf("%+v", events)
	}
	if s.Meta(ctx, "k") != "" {
		t.Fatal("a value from nowhere")
	}
	must(t, s.SetMeta(ctx, "k", "1"))
	must(t, s.SetMeta(ctx, "k", "2"))
	if v := s.Meta(ctx, "k"); v != "2" {
		t.Fatal(v)
	}
}

func TestNoDatabaseYet(t *testing.T) {
	s := &Store{DB: func() *sql.DB { return nil }}
	if err := s.Open(context.Background()); !errors.Is(err, ErrNoDB) {
		t.Fatal(err)
	}
	if s.Meta(context.Background(), "k") != "" {
		t.Fatal("a value without a database")
	}
}

func TestSortAndCounts(t *testing.T) {
	items := []Item{
		{Key: "r1", Group: Review, At: 1}, {Key: "d2", Group: Decide, At: 9}, {Key: "r2", Group: Review, At: 5},
		{Key: "d1", Group: Decide, At: 3}, {Key: "d0", Group: Decide, At: 3, Later: 50},
	}
	Sort(items)
	got := ""
	for _, it := range items {
		got += it.Key + " "
	}
	// What waits longest first to decide, the newest first to read.
	if got != "d0 d1 d2 r2 r1 " {
		t.Fatal(got)
	}
	if d, r, l := Counts(items); d != 2 || r != 2 || l != 1 {
		t.Fatal(d, r, l)
	}
	// One only looked at stays, below the news and in no number.
	items = []Item{{Key: "old", Group: Review, At: 9, Seen: true}, {Key: "new", Group: Review, At: 1}}
	Sort(items)
	if d, r, l := Counts(items); items[0].Key != "new" || d != 0 || r != 1 || l != 0 {
		t.Fatal(items[0].Key, d, r, l)
	}
}

// What left is there the last first, once for each chat, until its time is up
// or its chat is gone.
func TestPasts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	s, db := openStore(t, path)
	ctx := context.Background()
	for _, p := range []Past{
		{Key: "alma:1", Kind: "reply", Preview: "One", At: 10, Left: 100},
		{Key: "alma:2", Kind: "question", Preview: "Two", At: 20, Left: 300},
		{Key: "alma:3", Kind: "reply", Preview: "Three", At: 30, Left: 200},
		{Key: "alma:1", Kind: "failed", Preview: "One again", At: 40, Left: 400},
	} {
		must(t, s.SetPast(ctx, p))
	}
	keys := func(s *Store) string {
		t.Helper()
		ps, err := s.Pasts(ctx)
		must(t, err)
		out := ""
		for _, p := range ps {
			out += p.Key + " " + p.Kind + " " + p.Preview + "\n"
		}
		return out
	}
	want := "alma:1 failed One again\nalma:2 question Two\nalma:3 reply Three\n"
	if got := keys(s); got != want {
		t.Fatalf("got\n%swant\n%s", got, want)
	}
	db.Close()
	s, _ = openStore(t, path)
	if got := keys(s); got != want {
		t.Fatalf("after a restart: got\n%swant\n%s", got, want)
	}
	must(t, s.DropPasts(ctx, 300))
	must(t, s.Forget(ctx, "alma:1", "1"))
	if got := keys(s); got != "alma:2 question Two\n" {
		t.Fatalf("got\n%s", got)
	}
}
