package herdr

import "strings"

var clipboardVisible = func() bool { return true }

// A write is a one-shot event, never part of ScreenState or its patches.
// The screen socket's writer sends the current focus token after the grid.
// Guarded by screenSize.mu.
type screenClipboard struct {
	epoch uint32
	focus uint32
	text  string
}

// TakeClipboard reports whether this terminal has focus, and consumes at
// most one live write. Reject even an in-flight event from a previous focus.
func (f *ScreenFeed) TakeClipboard(focused bool) string {
	s := &f.size
	s.mu.Lock()
	defer s.mu.Unlock()
	cb := &s.clipboard
	if focused != (cb.focus != 0) {
		cb.focus, cb.text = 0, ""
		if focused {
			cb.epoch++
			if cb.epoch == 0 {
				cb.epoch++
			}
			cb.focus = cb.epoch
		}
		s.signal()
	}
	text := cb.text
	cb.text = ""
	return text
}

func (f *ScreenFeed) ClipboardPending() bool {
	s := &f.size
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.clipboard.text != ""
}

func (f *ScreenFeed) receiveClipboard(msg map[string]any) {
	text, _ := msg["text"].(string)
	focus, _ := msg["focus"].(float64)
	if focus == 0 || text == "" || len(text) > 64<<10 || strings.IndexByte(text, 0) >= 0 || !clipboardVisible() {
		return
	}
	s := &f.size
	s.mu.Lock()
	if focus != float64(s.clipboard.focus) {
		s.mu.Unlock()
		return
	}
	s.clipboard.text = text
	s.mu.Unlock()
	if f.onChange != nil {
		f.onChange()
	}
}
