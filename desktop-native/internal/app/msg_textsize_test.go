package app

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

func chatSizeApp(t *testing.T, set map[string]any) *App {
	t.Helper()
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
	a, _ := liveApp()
	a.settingsTree = map[string]any{"ui": set}
	return a
}

func chatNear(a, b float32) bool { return math.Abs(float64(a-b)) < .01 }

// @LockUrLep (X): Chat font size sizes the conversation's text alone. A
// reply, the thinking, a summary and your own bubble take it; none set is
// the look as it was.
func TestChatTextSize(t *testing.T) {
	p := theme.Light()
	plain := chatSizeApp(t, map[string]any{})
	was := *plain.msgMarkdown(p)
	wasUser := plain.mzUserOptions(p).Theme.FontSize
	if was.prose.Theme.FontSize != msgProseSize || was.think.Theme.FontSize != textSm || wasUser != textBody {
		t.Fatalf("none set: %v, %v, %v", was.prose.Theme.FontSize, was.think.Theme.FontSize, wasUser)
	}
	if k := plain.chatTextScale(); k != 1 {
		t.Fatalf("none set: scale %v", k)
	}

	for _, tc := range []struct {
		name string
		set  map[string]any
		want float32 // a reply's size in the window's units
	}{
		{"larger", map[string]any{"chatFontSize": float64(21)}, 21},
		{"classic", map[string]any{"chatFontSize": float64(21), "replyStyle": "classic"}, 21},
		{"small window", map[string]any{"chatFontSize": float64(20), "fontSize": float64(10)}, 26},
		{"large window", map[string]any{"chatFontSize": float64(14), "fontSize": float64(26)}, 7},
		{"past the end", map[string]any{"chatFontSize": float64(200)}, chatTextMax},
		{"nonsense", map[string]any{"chatFontSize": "big"}, msgProseSize},
	} {
		a := chatSizeApp(t, tc.set)
		md := a.msgMarkdown(p)
		if !chatNear(md.prose.Theme.FontSize, tc.want) {
			t.Errorf("%s: a reply at %v, want %v", tc.name, md.prose.Theme.FontSize, tc.want)
		}
		k := a.chatTextScale()
		if !chatNear(md.think.Theme.FontSize, textSm*k) || !chatNear(md.summary.Theme.FontSize, textBody*k) {
			t.Errorf("%s: thinking %v, summary %v at scale %v", tc.name, md.think.Theme.FontSize, md.summary.Theme.FontSize, k)
		}
		if got := a.mzUserOptions(p).Theme.FontSize; !chatNear(got, textBody*k) {
			t.Errorf("%s: your bubble at %v, want %v", tc.name, got, textBody*k)
		}
		if th := a.mzUserOptions(p).Theme; !chatNear(th.CodeSize*th.FontSize, textSm*k) {
			t.Errorf("%s: code in your bubble at %v, want %v", tc.name, th.CodeSize*th.FontSize, textSm*k)
		}
		// The lines are whole pixels of the screen.
		if k != 1 {
			line := float64(md.prose.Theme.FontSize*md.prose.Theme.LineHeight) * a.uiSFontZoom()
			if math.Abs(line-math.Round(line)) > .01 {
				t.Errorf("%s: a line of %v px", tc.name, line)
			}
		}
	}
}

// A change shows at once in a chat that is open, and putting it back gives
// the old look.
func TestChatTextSizeChangesLive(t *testing.T) {
	p := theme.Light()
	a := chatSizeApp(t, map[string]any{})
	if got := a.msgMarkdown(p).prose.Theme.FontSize; got != msgProseSize {
		t.Fatal(got)
	}
	a.settingsTree = map[string]any{"ui": map[string]any{"chatFontSize": float64(18)}}
	if got := a.msgMarkdown(p).prose.Theme.FontSize; !chatNear(got, 18) {
		t.Fatalf("set to 18: %v", got)
	}
	if got := a.mzUserOptions(p).Theme.FontSize; !chatNear(got, textBody*18.0/14) {
		t.Fatalf("your bubble: %v", got)
	}
	if got := a.botIMSize(); !chatNear(got, 18) {
		t.Fatalf("a bot's bubble: %v", got)
	}
	a.settingsTree = map[string]any{"ui": map[string]any{"chatFontSize": float64(0)}}
	if got := a.msgMarkdown(p).prose.Theme.FontSize; got != msgProseSize {
		t.Fatalf("put back: %v", got)
	}
	if got := a.botIMSize(); got != botIMTextSize {
		t.Fatalf("a bot's bubble put back: %v", got)
	}
}

// The field shows the size in force while none is set, takes a new one, and
// its reset puts "none" back.
func TestChatTextSizeField(t *testing.T) {
	sh := newSettingsHarness(t, "ui", 2400)
	sh.frames(4)
	s := &sh.a.sw
	if got := s.num(chatTextPath); got != 0 {
		t.Fatalf("saved %v before any change", got)
	}
	if !s.atDefault(chatTextPath) {
		t.Fatal("not at its default")
	}
	field := func() string {
		at := sh.tt.FindAll("Chat font size") // the row's title, then the field
		if len(at) == 0 {
			t.Fatal("no row")
		}
		r := at[len(at)-1]
		sh.tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
		sh.frames(2)
		sh.tt.Key(ui.Cmd, ui.KeyA)
		sh.tt.Key(ui.Cmd, ui.KeyC)
		sh.frames(2)
		return sh.tt.Clipboard()
	}
	if got := field(); got != "14" {
		t.Fatalf("the field shows %q, want 14", got)
	}
	sh.tt.Type("20")
	sh.frames(2)
	sh.tt.Key(0, ui.KeyEnter)
	sh.frames(4)
	if got := s.num(chatTextPath); got != 20 {
		t.Fatalf("20 typed: saved %v", got)
	}
	if got := s.num("ui.fontSize"); got != 0 && got != uiSFontSizeDefault {
		t.Fatalf("the window's own size went to %v", got)
	}
	// Straight from the field: the press on the reset takes the keys away
	// from it, and leaving it must not save the 20 again.
	r, ok := resetNear(sh, "Chat font size")
	if !ok {
		t.Fatal("no reset beside a size of 20")
	}
	sh.tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	sh.frames(6)
	if got := s.num(chatTextPath); got != 0 {
		t.Fatalf("put back: saved %v", got)
	}
	if got := field(); got != "14" {
		t.Fatalf("put back, the field shows %q", got)
	}
}
