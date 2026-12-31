package app

import (
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// A file sent with a caption says what it is on its card, in full; cards
// side by side stay one height, and one without a caption keeps its kind.
func TestW5CardCaption(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	const long = "Third-quarter sales by region and month. East and South grew 18% and 11%; the North-West dropped in September, and page 4 explains why. The last page has next quarter's forecast."
	for _, dark := range []bool{false, true} {
		scheme := map[bool]string{false: "light", true: "dark"}[dark]
		a, ts := w5cApp(t)
		a.settingsTree = map[string]any{"general": map[string]any{"theme": scheme}}
		a.themeSetting = scheme
		m := &ts.data.Messages[len(ts.data.Messages)-1]
		m.Message.Metadata, _ = json.Marshal(map[string]any{"endResources": []map[string]any{
			{"type": "file", "path": "/out/q3-report.pdf", "title": "q3-report.pdf", "description": long},
			{"type": "file", "path": "/out/q3-sales.xlsx", "title": "q3-sales.xlsx", "description": "Raw numbers behind the report"},
			{"type": "file", "path": "/out/slides.pptx", "title": "slides.pptx"},
		}})
		tt := ui.NewTester(a.View, 1100, 820)
		tt.SetScale(2)
		tt.SetDark(dark)
		rfFrames(tt, 30)
		rfSave(t, tt, "card-caption-"+scheme)
		name, ok := tt.Find("q3-report.pdf")
		body, ok2 := tt.Find(long)
		if !ok || !ok2 || body.H < 30 || body.Y < name.Y+name.H-1 {
			t.Fatalf("%s: the caption is not whole under the name: %+v under %+v: %q", scheme, body, name, tt.Texts())
		}
		if !tt.HasText("Raw numbers behind the report") || !tt.HasText("Slides · PPTX") {
			t.Errorf("%s: cards say %q", scheme, tt.Texts())
		}
		tall, ok := tt.Find("Open q3-report.pdf")
		short, ok2 := tt.Find("Open q3-sales.xlsx")
		if !ok || !ok2 || tall.H != short.H {
			t.Errorf("%s: cards side by side: %+v and %+v", scheme, tall, short)
		}
	}
}
