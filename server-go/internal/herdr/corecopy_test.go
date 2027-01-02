package herdr

import (
	"context"
	"encoding/base64"
	"reflect"
	"strings"
	"testing"
	"time"
)

func osc52(to, text, end string) string {
	return "\x1b]52;" + to + ";" + base64.StdEncoding.EncodeToString([]byte(text)) + end
}

func TestCopyScan(t *testing.T) {
	long := strings.Repeat("x", copyMax)
	out := "$ \x1b[2K" + osc52("c", "one", "\x07") + "text" + osc52("", "二\n2", "\x1b\\") +
		"\x1b]0;title\x07" + "\x1b]52;c;?\x07" + "\x1b]52;c;\x07" + "\x1b]52;c;***\x07" +
		osc52("p", "primary only", "\x07") + "\x1b\x1b]5" + osc52("pc", "both", "\x07") +
		osc52("c", "cut", "\x1b[0m") + osc52("c", long, "\x07") + osc52("c", "last", "\x07")
	want := []string{"one", "二\n2", "both", "last"}
	for _, n := range []int{1, 3, 7, len(out)} {
		var s copyScan
		var got []string
		for b := []byte(out); len(b) > 0; b = b[min(n, len(b)):] {
			s.scan(b[:min(n, len(b))], func(text string) { got = append(got, text) })
		}
		if !reflect.DeepEqual(got, want) {
			for i := range got {
				got[i] = got[i][:min(20, len(got[i]))]
			}
			t.Errorf("in pieces of %d: %q, want %q", n, got, want)
		}
	}
}

// What the program copies reaches whoever holds the terminal, and nobody
// once they let go.
func TestCoreClientHoldCopies(t *testing.T) {
	f := newFakeCore(t)
	f.with(func() {
		f.terminals["t1"] = `{"address":"t1"}`
		f.paint = "$ " + osc52("c", "copied there", "\x07")
	})
	c := f.client()
	got := make(chan string, 4)
	h := c.Hold("t1", 90, 33, nil)
	h.OnCopy(func(text string) { got <- text })
	defer h.Close()
	select {
	case text := <-got:
		if text != "copied there" {
			t.Fatalf("copied %q", text)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the copy never came")
	}
}

type copyingHold struct {
	hpHold
	copied func(string)
}

func (h *copyingHold) OnCopy(f func(string)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.copied = f
}

func (h *copyingHold) hears() func(string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.copied
}

// The view that holds the pane and takes copies gets them on its socket;
// one that doesn't say it takes them, and one that closed, get nothing.
func TestScreenServeCopies(t *testing.T) {
	const pane = "hc:t1"
	var made *copyingHold
	r := &Runtime{Use: &PaneUse{Now: func() float64 { return 1000 }}}
	r.screenCall = func(method string, params any, _ time.Duration) (any, error) {
		if method == "pane.layout" {
			return nil, &RPCError{Code: "herdr_unavailable", Message: "no layout"}
		}
		return scrParse(`{"read":{"text":"$ "}}`), nil
	}
	r.coreHold = func(terminal string, cols, rows int) ScreenHold {
		made = &copyingHold{}
		return made
	}
	s := &Service{Runtime: r}
	open := func(w ScreenWants) (*scrConn, func()) {
		conn := &scrConn{}
		ctx, cancel := context.WithCancel(context.Background())
		msgs, done := make(chan string), make(chan struct{})
		go func() {
			s.ServeScreen(ctx, pane, w, conn, msgs)
			close(done)
		}()
		msgs <- `{"type":"size","cols":132,"rows":41}`
		msgs <- `{"type":"size","cols":132,"rows":41}` // the one before is done with
		return conn, func() { cancel(); <-done }
	}
	_, leave := open(ScreenWants{})
	if made.hears() != nil {
		t.Fatal("copies go to a view that doesn't take them")
	}
	leave()
	held := made
	conn, leave := open(ScreenWants{Copies: true})
	if made != held {
		t.Fatal("the parked hold was not taken over")
	}
	made.hears()("a \"b\"\n")
	scrUntil(t, "the copy", func() bool {
		conn.mu.Lock()
		defer conn.mu.Unlock()
		for _, m := range conn.sent {
			if m == `{"type":"clipboard","text":"a \"b\"\n"}` {
				return true
			}
		}
		return false
	})
	leave()
	if made.hears() != nil {
		t.Fatal("a parked hold still tells the view that closed")
	}
}
