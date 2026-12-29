package app

import (
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// cmpEffRig is an app on a reasoning model with the picker opened, and the
// reasoning levels its server was sent.
type cmpEffRig struct {
	a    *App
	tt   *ui.Tester
	mu   sync.Mutex
	sent []string
}

func (r *cmpEffRig) frames(n int) {
	for range n {
		r.tt.Advance(16 * time.Millisecond)
		r.tt.Frame()
	}
}

func (r *cmpEffRig) patched() []string {
	time.Sleep(60 * time.Millisecond) // the requests go out on their own goroutines
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.sent)
}

func (r *cmpEffRig) shot(t *testing.T, name string) {
	dir := os.Getenv("ALMA_PICKER_SHOTS")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	_ = png.Encode(f, r.tt.Image())
}

// newCmpEffRig opens the picker on model in the light or dark theme, or in
// the retro one named after it.
func newCmpEffRig(t *testing.T, model, theme string, retro ...string) *cmpEffRig {
	t.Helper()
	r := &cmpEffRig{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Method != http.MethodGet && strings.HasPrefix(q.URL.Path, "/api/threads/") {
			b, _ := io.ReadAll(q.Body)
			var v struct{ ReasoningEffort string }
			if json.Unmarshal(b, &v) == nil && v.ReasoningEffort != "" {
				r.mu.Lock()
				r.sent = append(r.sent, v.ReasoningEffort)
				r.mu.Unlock()
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	a, ts := liveApp()
	t.Cleanup(a.Close)
	a.client = api.NewClient(srv.URL)
	a.post = func(func()) {}
	a.settingsTree = map[string]any{"general": map[string]any{"theme": theme}}
	if len(retro) > 0 {
		a.settingsTree["themeConfig"] = map[string]any{"lightTheme": retro[0], "darkTheme": retro[0]}
	}
	think := api.CmpCaps{Vision: true, FunctionCalling: true, Reasoning: true, ContextWindow: 200000,
		ReasoningLevels: []string{"low", "medium", "high", "xhigh", "max"}}
	m := func(pid, pname, ptype, id, name string, caps api.CmpCaps) api.CmpModel {
		return api.CmpModel{ProviderID: pid, ProviderName: pname, ProviderType: ptype, ID: id, Name: name, Capabilities: caps}
	}
	a.cmp.models = []api.CmpModel{
		m("cl", "Claude", "anthropic", "claude-opus-5-6", "Opus 5.6", think),
		m("cl", "Claude", "anthropic", "claude-sonnet-5-6", "Sonnet 5.6", think),
		m("ds", "DeepSeek", "deepseek", "deepseek-v4.1-flash", "DeepSeek-V4.1-Flash", think),
		m("ds", "DeepSeek", "deepseek", "deepseek-v4-pro", "DeepSeek-V4-Pro", think),
		m("gm", "gmi-cloud", "openai", "minimax-m4", "MiniMax M4", api.CmpCaps{FunctionCalling: true}),
	}
	a.favoriteModel = []string{"gm:minimax-m4", "ds:deepseek-v4.1-flash", "cl:claude-opus-5-6"}
	ts.data.Model = model
	r.a, r.tt = a, ui.NewTester(a.View, 1100, 760)
	r.tt.SetScale(2)
	r.tt.SetRendering(os.Getenv("ALMA_PICKER_SHOTS") != "") // pictures only for the shots
	r.tt.SetDark(theme == "dark")
	r.frames(20)
	r.tt.Key(ui.Cmd|ui.Shift, ui.KeyM)
	r.frames(40)
	if !a.cmp.modelOpen {
		t.Fatal("⌘⇧M did not open the model menu")
	}
	return r
}

// stop is where the slider's level reads: its name, and the track under it.
func (r *cmpEffRig) stop(t *testing.T, name string) (x, y float32) {
	t.Helper()
	var at ui.Rect
	for _, h := range r.tt.FindAll(name) { // the toolbar's Reasoning button names the level too
		if at.W == 0 || h.Y < at.Y {
			at = h
		}
	}
	if at.W == 0 {
		t.Fatalf("no %q on the slider: %q", name, r.tt.Texts())
	}
	return at.X + at.W/2, at.Y + cmpEffLabelH + cmpEffTrackH/2
}

// Dragging the slider moves the level with the pointer and writes the
// thread once, where it is let go; the search field has the keys after.
func TestModelPickerEffortDrag(t *testing.T) {
	r := newCmpEffRig(t, "cl:claude-opus-5-6", "dark")
	x0, y := r.stop(t, "Med")
	x1, _ := r.stop(t, "XHigh")
	r.tt.Move(x0, y)
	r.tt.Press(x0, y)
	for i := range 11 {
		r.tt.Move(x0+(x1-x0)*float32(i)/10, y)
		r.frames(2)
	}
	if !r.a.cmp.effortSl.held {
		t.Fatal("the slider does not hold the thumb during the drag")
	}
	if e := r.a.cmpEffort("t1", &r.a.cmp.models[0]); e != "medium" {
		t.Fatalf("the level was taken before the release: %q", e)
	}
	if !r.tt.HasText("Extra high reasoning for the hardest tasks") {
		t.Fatalf("the head does not say what the level under the pointer does: %q", r.tt.Texts())
	}
	r.tt.Release(x1, y)
	r.frames(40)
	if e := r.a.cmpEffort("t1", &r.a.cmp.models[0]); e != "xhigh" {
		t.Fatalf("level after the drag %q, want xhigh", e)
	}
	if got := r.patched(); !slices.Equal(got, []string{"xhigh"}) {
		t.Fatalf("the thread was written %q, want xhigh once", got)
	}
	if !r.a.cmp.modelOpen {
		t.Fatal("the drag closed the picker")
	}
	r.tt.Type("opus")
	r.frames(5)
	if r.a.cmp.modelQ != "opus" {
		t.Fatalf("typing after the drag went elsewhere: search %q", r.a.cmp.modelQ)
	}
}

// A menu closed with the thumb still held takes no level, then or when it
// opens again.
func TestModelPickerEffortDragAbandoned(t *testing.T) {
	r := newCmpEffRig(t, "cl:claude-opus-5-6", "dark")
	x0, y := r.stop(t, "Med")
	x1, _ := r.stop(t, "Max")
	r.tt.Move(x0, y)
	r.tt.Press(x0, y)
	r.tt.Move(x1, y)
	r.frames(3)
	r.a.cmp.modelOpen = false
	r.frames(40)
	r.tt.Release(x1, y)
	r.frames(5)
	r.tt.Key(ui.Cmd|ui.Shift, ui.KeyM)
	r.frames(40)
	if e := r.a.cmpEffort("t1", &r.a.cmp.models[0]); e != "medium" {
		t.Fatalf("an abandoned drag set %q", e)
	}
	if got := r.patched(); len(got) != 0 {
		t.Fatalf("an abandoned drag wrote %q", got)
	}
}

// ← and → step the level while the search field is empty, and are the
// caret's once something is typed.
func TestModelPickerEffortKeys(t *testing.T) {
	r := newCmpEffRig(t, "cl:claude-opus-5-6", "light")
	level := func() string { return r.a.cmpEffort("t1", &r.a.cmp.models[0]) }
	for _, k := range []struct {
		key  ui.Key
		want string
	}{{ui.KeyRight, "high"}, {ui.KeyRight, "xhigh"}, {ui.KeyRight, "max"}, {ui.KeyRight, "max"}, {ui.KeyLeft, "xhigh"}} {
		r.tt.Key(0, k.key)
		r.frames(3)
		if level() != k.want {
			t.Fatalf("key %v: level %q, want %q", k.key, level(), k.want)
		}
	}
	r.tt.Type("s")
	r.tt.Key(0, ui.KeyLeft)
	r.frames(3)
	if level() != "xhigh" {
		t.Fatalf("← in a search moved the level to %q", level())
	}
	if !r.a.cmp.modelOpen {
		t.Fatal("the keys closed the picker")
	}
}

// Only a model with levels to set has the slider.
func TestModelPickerEffortOnlyForReasoning(t *testing.T) {
	const slider = "Balanced speed and reasoning depth"
	if r := newCmpEffRig(t, "cl:claude-opus-5-6", "light"); !r.tt.HasText(slider) {
		t.Fatalf("no slider for a reasoning model: %q", r.tt.Texts())
	}
	r := newCmpEffRig(t, "gm:minimax-m4", "light")
	if r.tt.HasText(slider) {
		t.Fatal("a slider for a model that takes no level")
	}
	r.tt.Key(0, ui.KeyRight)
	r.frames(3)
	if got := r.patched(); len(got) != 0 {
		t.Fatalf("→ set %q on a model that takes no level", got)
	}
}

// With reduced motion the thumb is at its level at once and nothing asks
// for another frame.
func TestModelPickerEffortReduceMotion(t *testing.T) {
	r := newCmpEffRig(t, "cl:claude-opus-5-6", "dark")
	r.tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
	r.frames(3)
	r.tt.Key(0, ui.KeyRight)
	r.frames(2)
	if s := r.a.cmp.effortSl; s.pos != 3./5 || s.surge != 0 {
		t.Fatalf("still moving with reduced motion: pos %v surge %v", s.pos, s.surge)
	}
}

// A favorite says which provider it is from: no header does.
func TestModelPickerFavoriteNamesProvider(t *testing.T) {
	r := newCmpEffRig(t, "cl:claude-opus-5-6", "light")
	row, ok := r.tt.Find("MiniMax M4") // the row's button, named after its model
	if !ok {
		t.Fatalf("no favorite: %q", r.tt.Texts())
	}
	for _, h := range r.tt.FindAll("gmi-cloud") {
		if h.X > row.X && h.Y > row.Y && h.Y+h.H <= row.Y+row.H {
			return
		}
	}
	t.Fatalf("gmi-cloud is not in MiniMax M4's row (%+v): %+v", row, r.tt.FindAll("gmi-cloud"))
}

// The picker stays where it opened while the level steps, though its
// button moves with the width of the level's name before it; and it closes
// with its slider, also on a model that has none.
func TestModelPickerStaysPut(t *testing.T) {
	r := newCmpEffRig(t, "cl:claude-opus-5-6", "light")
	at := func() ui.Rect {
		h, ok := r.tt.Find("Favorites")
		if !ok {
			t.Fatalf("no Favorites: %q", r.tt.Texts())
		}
		return h
	}
	button := func() float32 {
		b, _ := r.tt.Find("Model: Opus 5.6")
		return b.X
	}
	was, from := at(), button()
	moved := false
	for _, k := range []ui.Key{ui.KeyLeft, ui.KeyLeft, ui.KeyRight, ui.KeyRight, ui.KeyRight, ui.KeyRight, ui.KeyRight} {
		r.tt.Key(0, k)
		for range 6 { // in none of the frames after it either
			r.frames(1)
			if d := at().X - was.X; d < -1 || d > 1 {
				t.Fatalf("at %s the picker moved by %v", r.a.cmpEffort("t1", &r.a.cmp.models[0]), d)
			}
		}
		moved = moved || abs32f(button()-from) > 4
	}
	if !moved {
		t.Error("the button never moved: this tests nothing")
	}

	// How it goes with Escape, its level and model kept, is how it goes.
	closing := func(name string, shut func(r *cmpEffRig)) (ys []float32) {
		r := newCmpEffRig(t, "cl:claude-opus-5-6", "light")
		shut(r)
		for range 3 {
			r.frames(1)
			h, ok := r.tt.Find("Favorites")
			if _, slider := r.tt.Find("XHigh"); ok && !slider {
				t.Errorf("%s: the picker closes without its slider", name)
			}
			ys = append(ys, h.Y)
		}
		if r.a.cmp.modelOpen {
			t.Errorf("%s: the picker is open", name)
		}
		return ys
	}
	esc := closing("Escape", func(r *cmpEffRig) { r.tt.Key(0, ui.KeyEscape) })
	pick := closing("a pick", func(r *cmpEffRig) {
		row, _ := r.tt.Find("MiniMax M4")
		r.tt.ClickAt(row.X+80, row.Y+row.H/2)
	})
	if esc[0] == 0 || !slices.Equal(esc, pick) {
		t.Errorf("the picker goes along %v on a pick, %v on Escape", pick, esc)
	}
}

// In a short window the rows give way: the search row and the slider stay
// in view.
func TestModelPickerFitsShortWindow(t *testing.T) {
	r := newCmpEffRig(t, "cl:claude-opus-5-6", "light")
	for _, h := range []int{760, 420, 340} {
		r.tt.SetSize(1100, h)
		r.frames(20)
		q, ok := r.tt.TextCaret() // the search field has the focus
		if !ok {
			t.Fatalf("height %d: the search field has no caret", h)
		}
		r.shot(t, fmt.Sprintf("short-%d", h))
		if q.Y < 0 {
			t.Errorf("height %d: the search field is cut off at %v", h, q.Y)
		}
		if _, y := r.stop(t, "Med"); y > float32(h) {
			t.Errorf("height %d: the slider is cut off at %v", h, y)
		}
		if row, ok := r.tt.Find("MiniMax M4"); !ok || row.Y < q.Y {
			t.Errorf("height %d: no row under the search field", h)
		}
	}
}

// Under a retro theme the slider is that theme's own, and still sets the
// level where it is clicked.
func TestModelPickerEffortRetro(t *testing.T) {
	defer func() { w3Cur = w3State{} }()
	for _, th := range []string{"win98", "winxp"} {
		r := newCmpEffRig(t, "cl:claude-opus-5-6", "light", th)
		if !w3On() {
			t.Fatalf("%s is not on", th)
		}
		r.shot(t, "effort-"+th)
		x, y := r.stop(t, "High")
		r.tt.ClickAt(x, y)
		r.frames(10)
		if e := r.a.cmpEffort("t1", &r.a.cmp.models[0]); e != "high" {
			t.Errorf("%s: a click on High set %q", th, e)
		}
	}
}

// TestModelPickerEffortShots draws the picker at each level for a look at
// it (ALMA_PICKER_SHOTS=dir).
func TestModelPickerEffortShots(t *testing.T) {
	if os.Getenv("ALMA_PICKER_SHOTS") == "" {
		t.Skip("ALMA_PICKER_SHOTS is not set")
	}
	for _, th := range []string{"dark", "light"} {
		r := newCmpEffRig(t, "cl:claude-opus-5-6", th)
		for _, e := range []string{"off", "low", "medium", "high", "xhigh", "max"} {
			r.a.cmpSetEffort("t1", e)
			r.frames(24)
			r.shot(t, "effort-"+th+"-"+e)
		}
	}
}
