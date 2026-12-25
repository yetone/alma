package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// A chip row that shows up over the composer's text leaves the caret where
// it was, so typing goes on in the middle of a sentence.
func TestComposerCaretStaysWhenAnAttachmentLands(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	a, _ := liveApp()
	a.defaultModel = "p:m"
	a.draft["t1"] = "hello"
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Frame()
	a.cmp.caret, a.cmp.caretKey = 2, "t1"
	a.cmp.refFocus = new("t1")
	tt.Frame()
	tt.Frame()
	a.cmp.atts = map[string][]*cmpAtt{"t1": {{id: "f", name: "f.txt", mediaType: "text/plain"}}}
	tt.Frame()
	tt.Frame()
	tt.Type("X")
	tt.Frame()
	if got := a.draft["t1"]; got != "heXllo" {
		t.Fatalf("draft %q, want %q", got, "heXllo")
	}
}
