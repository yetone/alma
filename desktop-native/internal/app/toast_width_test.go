package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// A word with no break in it (an address, a token, a path) ran out of the
// toast and over the window; a long answer covered the page
// (GitHub: alma-releases#1169). Copy error still copies all of it.
func TestToastHoldsLongErrors(t *testing.T) {
	word := "https://api.example.com/v1/" + strings.Repeat("responses", 30)
	long := strings.Repeat("The provider refused the request because the key has no credit left. ", 40)
	for name, desc := range map[string]string{"one long word": word, "a long answer": long} {
		a := New()
		tt := ui.NewTester(a.View, 1280, 820)
		a.pushToast(toastError, "Failed: "+word, desc)
		for range 40 {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
		btn, ok := tt.Find("Copy error")
		if !ok {
			t.Fatalf("%s: no toast: %q", name, tt.Texts())
		}
		left, right := float32(1280-toastWidth)/2, float32(1280+toastWidth)/2 // top center
		for _, s := range tt.Texts() {
			if !strings.Contains(s, "api.example") && !strings.Contains(s, "provider refused") {
				continue
			}
			for _, r := range tt.FindAll(s) {
				if r.X < left || r.X+r.W > right || r.H > toastMaxLines*24 {
					t.Errorf("%s: %.20q is at %v, outside the toast", name, s, r)
				}
			}
		}
		if btn.Y < 0 || btn.X+btn.W > right {
			t.Errorf("%s: the button is at %v", name, btn)
		}
		if err := tt.Click("Copy error"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if got := tt.Clipboard(); got != "Failed: "+word+"\n"+strings.TrimSpace(desc) && got != "Failed: "+word+"\n"+desc {
			t.Errorf("%s: copied %d letters of %d", name, len(got), len(desc))
		}
		a.Close()
	}
}
