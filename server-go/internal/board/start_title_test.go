package board

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func (f *fakeHerdr) RenameStartedTab(Started, string, string) (bool, error) {
	return false, nil // the ordinary fake has no tabs
}

// Hold Start after Herdr gets the request, before the card has its chat.
type heldStart struct {
	*fakeHerdr
	entered, release chan struct{}
	tab, label       string
	reused           bool
	writes           []string
	onRename         func() error
}

func (h *heldStart) Start(body *jsonx.Object, task string) (Started, error) {
	res, err := h.fakeHerdr.Start(body, task)
	res.TabID, res.Reused = h.tab, h.reused
	h.label = str(body, "title")
	close(h.entered)
	<-h.release
	return res, err
}

func (h *heldStart) RenameStartedTab(chat Started, sent, title string) (bool, error) {
	if chat.PaneID != "w1:p1" || chat.TabID != "t1" || h.label != sent {
		return false, nil
	}
	if h.onRename != nil {
		if err := h.onRename(); err != nil {
			return false, err
		}
	}
	h.writes = append(h.writes, title)
	h.label = title
	return true, nil
}

func TestCardTitleDuringStart(t *testing.T) {
	long := strings.Repeat("字", 65)
	clipped := strings.Repeat("字", 59) + "…"
	for _, tc := range []struct {
		name, first, last, want                  string
		manual, reused, missing, fail, editAgain bool
		writes                                   []string
	}{
		{name: "last edit", first: "A", last: long, want: clipped, writes: []string{clipped}},
		{name: "back to original", first: "A", last: "A", want: "A"},
		{name: "same clipped name", first: long, last: long + "!", want: clipped},
		{name: "user named tab", first: "A", last: "C", manual: true, want: "Mine"},
		{name: "existing chat", first: "A", last: "C", reused: true, want: "A"},
		{name: "no tab", first: "A", last: "C", missing: true, want: "A"},
		{name: "rename refused", first: "A", last: "C", fail: true, want: "A"},
		{name: "edit while renaming", first: "A", last: "C", editAgain: true, want: "D", writes: []string{"C", "D"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, Options{})
			h := &heldStart{fakeHerdr: r.herdr, entered: make(chan struct{}), release: make(chan struct{}), tab: "t1", reused: tc.reused}
			if tc.missing {
				h.tab = ""
			}
			r.svc.o.Host = func() Host { return h }
			card, _ := r.add(r.board(), "title", tc.first)
			id := str(card, "id")
			if tc.fail {
				h.onRename = func() error { return errors.New("refused") }
			} else if tc.editAgain {
				h.onRename = func() error {
					h.onRename = nil
					_, err := r.svc.UpdateCard(id, in("title", "D"), From{})
					return err
				}
			}
			done := make(chan error, 1)
			go func() {
				_, err := r.svc.RunCard(id, in(), From{})
				done <- err
			}()
			select {
			case <-h.entered:
			case <-time.After(5 * time.Second):
				close(h.release)
				t.Fatal("start did not reach Herdr")
			}
			r.update(id, "title", "B")
			edited, _ := r.update(id, "title", tc.last)
			if tc.manual {
				h.label = "Mine"
			}
			close(h.release)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			eq(t, edited.Val("chat"), nil)
			got := r.card(id)
			chat, _ := jsonx.AsObject(got.Val("chat"))
			eq(t, str(chat, "paneId"), "w1:p1")
			eq(t, str(got, "column"), "doing")
			eq(t, got.Val("error"), nil)
			if tc.editAgain {
				tc.last = "D"
			}
			eq(t, str(got, "title"), tc.last)
			eq(t, len(h.starts()), 1)
			eq(t, h.last().Val("titleIfEmpty"), any(true))
			eq(t, str(h.last(), "title"), clip(tc.first, 60))
			eq(t, h.label, tc.want)
			eqList(t, h.writes, tc.writes...)
		})
	}
}
