package app

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// A file sent with a caption says what it is beside its sheet, in full; one
// without a caption stands under it the same way, with its kind alone. The
// name is without the ending its kind says.
func TestW5CardCaption(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	out := func(name string) string { // absolute on this system
		p, err := filepath.Abs("/out/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	const long = "Third-quarter sales by region and month. East and South grew 18% and 11%; the North-West dropped in September, and page 4 explains why. The last page has next quarter's forecast."
	for _, dark := range []bool{false, true} {
		scheme := map[bool]string{false: "light", true: "dark"}[dark]
		a, ts := w5cApp(t)
		a.settingsTree = map[string]any{"general": map[string]any{"theme": scheme}}
		a.themeSetting = scheme
		m := &ts.data.Messages[len(ts.data.Messages)-1]
		m.Message.Metadata, _ = json.Marshal(map[string]any{"endResources": []map[string]any{
			{"type": "file", "path": out("q3-report.pdf"), "title": "q3-report.pdf", "description": long},
			{"type": "file", "path": out("q3-sales.pdf"), "title": "q3-sales.pdf", "description": "Raw numbers behind the report"},
			{"type": "file", "path": out("slides.pdf"), "title": "slides.pdf"},
		}})
		tt := ui.NewTester(a.View, 1100, 820)
		tt.SetScale(2)
		tt.SetDark(dark)
		rfFrames(tt, 30)
		rfSave(t, tt, "card-caption-"+scheme)
		name, ok := tt.Find("q3-report")
		body, ok2 := tt.Find(long)
		if !ok || !ok2 || body.H < 30 || body.Y < name.Y+name.H-1 || body.X != name.X {
			t.Fatalf("%s: the caption is not whole under the name: %+v under %+v: %q", scheme, body, name, tt.Texts())
		}
		if !tt.HasText("Raw numbers behind the report") || !slices.Contains(tt.Texts(), "PDF") || tt.HasText("Document") {
			t.Errorf("%s: the files say %q", scheme, tt.Texts())
		}
		one, ok := tt.Find("Open q3-report.pdf")
		two, ok2 := tt.Find("Open q3-sales.pdf")
		three, ok3 := tt.Find("Open slides.pdf")
		if !ok || !ok2 || !ok3 || one.X != two.X || two.X != three.X || two.Y < one.Y+one.H || three.Y < two.Y+two.H {
			t.Errorf("%s: the files are not one under another: %+v, %+v, %+v", scheme, one, two, three)
		}
		for _, n := range []string{"q3-sales", "slides"} {
			if r, ok := tt.Find(n); !ok || r.X != name.X {
				t.Errorf("%s: %s is at %+v, the first name at %+v", scheme, n, r, name)
			}
		}
	}
}
