package board

import (
	"testing"
	"time"
)

func TestWaiting(t *testing.T) {
	r := newRig(t, Options{})
	b := r.board()
	c, _ := r.add(b, "title", "Dark mode", "body", "Add it", "column", "doing")
	if w := r.svc.Waiting(); len(w) != 0 {
		t.Fatalf("%+v", w)
	}
	r.herdr.replies["w1:p1"] = "Added."
	r.status("w1:p1", "done")
	r.clock.advance(r.svc, SettleTime+10*time.Millisecond)
	w := r.svc.Waiting()
	if len(w) != 1 || w[0].ID != str(c, "id") || w[0].Pane != "w1:p1" || w[0].Title != "Dark mode" || w[0].Body != "Add it" || w[0].Reply != "Added." || w[0].BoardID != b || w[0].Review == 0 || w[0].Run != "" {
		t.Fatalf("%+v", w)
	}
	if _, err := r.update(str(c, "id"), "column", "done"); err != "" {
		t.Fatal(err)
	}
	if a := r.svc.AnyCard(str(c, "id")); a == nil || a.Title != "Dark mode" || a.Reply != "Added." || a.BoardID != b {
		t.Fatalf("a card that waits no more: %+v", a)
	}
	if a := r.svc.AnyCard("gone"); a != nil {
		t.Fatalf("%+v", a)
	}
	r.add(b, "title", "By hand", "column", "review")
	if w := r.svc.Waiting(); len(w) != 0 {
		t.Fatalf("%+v", w)
	}
}
