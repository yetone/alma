package herdr

import (
	"strings"
	"testing"
)

func TestScreenClipboardFocus(t *testing.T) {
	changes := 0
	f := &ScreenFeed{onChange: func() { changes++ }}
	send := func(focus float64, text string) {
		f.receiveClipboard(map[string]any{"focus": focus, "text": text})
	}
	send(0, "no focus")
	f.TakeClipboard(true)
	send(1, "pending")
	if !f.ClipboardPending() || f.TakeClipboard(false) != "" {
		t.Fatal("blur retained a write")
	}
	send(1, "blurred")
	f.TakeClipboard(true)
	send(1, "stale")
	send(2, "")
	send(2, "x\x00y")
	send(2, strings.Repeat("x", 64<<10+1))
	if f.ClipboardPending() || changes != 1 {
		t.Fatalf("changes=%d", changes)
	}
	send(2, "session-id")
	if f.TakeClipboard(true) != "session-id" || f.TakeClipboard(true) != "" || changes != 2 {
		t.Fatal("expected one live write")
	}
}
