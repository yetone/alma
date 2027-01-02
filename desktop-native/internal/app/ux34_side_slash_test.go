package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// Typing "/" in the right-dock Side Chat composer while the main chat composer
// is also rendered must open the slash picker, keep keyboard navigation working
// across frames, and allow Escape to dismiss it without the main chat's empty
// composer clobbering the shared slash state (GitHub: #1581).
func TestUx34SideChatSlashPicker(t *testing.T) {
	ux34Sides = map[string]*ux34Side{}
	defer func() { ux34Sides = nil }()
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	t.Setenv("ALMA_DATA_DIR", t.TempDir())
	a, _ := liveApp()
	a.post = func(func()) {}
	a.cmpInit()
	a.cmp.models = []api.CmpModel{{ProviderID: "p", ProviderName: "P", ProviderType: "openai", ID: "m", Name: "M"}}
	a.defaultModel = "p:m"
	a.cmp.skillList = []api.SKSkill{
		{ID: "sk-1", Name: "alpha-skill", Description: "First test skill", Enabled: true},
		{ID: "sk-2", Name: "beta-skill", Description: "Second test skill", Enabled: true},
	}

	tt := ui.NewTester(a.View, 1400, 820)
	step := func() {
		for range 6 {
			tt.Advance(50 * time.Millisecond)
			tt.Frame()
		}
	}
	step()

	// Open the right-dock Side Chat alongside the main chat ("t1").
	a.ux34Open("t1", "")
	step()

	// Click the Side Chat composer (the rightmost "Type a message..." textarea) and type "/".
	placeholders := tt.FindAll("Type a message...")
	if len(placeholders) < 2 {
		t.Fatalf("expected main + side chat composers, got %d placeholders", len(placeholders))
	}
	sideBox := placeholders[len(placeholders)-1]
	for _, r := range placeholders {
		if r.X > sideBox.X {
			sideBox = r
		}
	}
	tt.ClickAt(sideBox.X+10, sideBox.Y+10)
	step()
	tt.Type("/")
	step()

	if _, ok := tt.Find("/skills:alpha-skill"); !ok {
		t.Fatalf("side chat slash picker did not open: texts=%q", tt.Texts())
	}

	// ArrowDown + Enter must pick the second skill (beta-skill), proving the
	// main chat's empty composer did not reset selection back to 0 between frames.
	tt.Key(0, ui.KeyDown)
	step()
	tt.Key(0, ui.KeyEnter)
	step()
	sideKey := ux34DraftKey("t1")
	if got := a.draft[sideKey]; !strings.Contains(got, "<beta-skill>") {
		t.Fatalf("expected ArrowDown+Enter in side chat to pick <beta-skill>, got draft=%q", got)
	}

	// Typing "/" again opens the picker, and Escape dismisses it and keeps it closed across frames.
	tt.Type("/")
	step()
	if _, ok := tt.Find("/skills:alpha-skill"); !ok {
		t.Fatalf("side chat slash picker did not reopen after picking a skill")
	}
	tt.Key(0, ui.KeyEscape)
	step()
	if _, ok := tt.Find("/skills:alpha-skill"); ok {
		t.Fatalf("expected Escape to keep side chat slash picker dismissed across frames")
	}
}
