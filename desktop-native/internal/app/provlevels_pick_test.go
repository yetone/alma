package app

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// A model whose thinking levels the user set in its options still lets the
// composer pick each listed level (Discord: 0XF4).
func TestProvLevelsPickInComposer(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	t.Setenv("ALMA_DATA_DIR", t.TempDir())
	t.Cleanup(cmpPrefsW.wg.Wait)
	for _, levels := range [][]string{nil, {"low", "high"}, {"medium", "xhigh", "max"}, {"low", "medium", "high", "xhigh", "max", "persistent"}} {
		a, ts := liveApp()
		a.sidebarShown = true
		a.cmp.models = []api.CmpModel{{ProviderID: "c", ProviderName: "Mine", ProviderType: "custom", ID: "m", Name: "M",
			Capabilities: api.CmpCaps{FunctionCalling: true, Reasoning: true, ReasoningLevels: levels}}}
		ts.data.Model = "c:m"
		tt := ui.NewTester(a.View, 1200, 800)
		for range 4 {
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
		}
		r, ok := tt.Find("Reasoning")
		if !ok {
			t.Fatalf("levels %v: no Reasoning button; texts %v", levels, tt.Texts())
		}
		want := levels
		if want == nil {
			want = cmpDefaultEfforts
		}
		for _, e := range want {
			tt.Move(r.X+r.W/2, r.Y+r.H/2)
			a.cmp.effortP.want, a.cmp.effortP.open, a.cmp.effortP.owner = true, true, "t1" // the hover delay runs on a real timer
			for range 6 {
				tt.Advance(60 * time.Millisecond)
				tt.Frame()
			}
			if err := tt.Click(cmpEffortLabel[e]); err != nil {
				t.Fatalf("levels %v: %s not offered: %v; texts %v", levels, e, err, tt.Texts())
			}
			for range 4 {
				tt.Advance(60 * time.Millisecond)
				tt.Frame()
			}
			if got := a.cmpEffort("t1", a.cmpModel("c:m")); got != e {
				t.Errorf("levels %v: picked %s, composer has %s", levels, e, got)
			}
		}
	}
}

// Options saved on an enabled model the stored availableModels lacks get an
// entry of their own (manual, so a refetch keeps it); they used to be
// dropped while the dialog closed as if saved (Discord: 0XF4).
func TestProvSaveOptionsUnstoredModel(t *testing.T) {
	a := New()
	st := a.provState()
	st.list = []api.ProvConfig{{ID: "c", Type: "custom", Models: []string{"m"},
		AvailableModels: []map[string]any{{"id": "other", "name": "other"}}}}
	st.opts = provOptsDlg{open: true, providerID: "c", model: provModel{"id": "m", "name": "m"}, imageMode: "inherit",
		caps: map[string]any{"reasoning": true, "reasoningLevels": []string{"low", "max"}}, auto: map[string]any{}, priceText: map[string]string{}}
	a.provSaveOptions(st)
	if st.opts.err != "" {
		t.Fatal(st.opts.err)
	}
	av := st.byID("c").AvailableModels
	if len(av) != 2 || provMID(av[0]) != "other" || provMID(av[1]) != "m" {
		t.Fatalf("availableModels %v", av)
	}
	m := av[1]
	over, _ := m["capabilityOverrides"].(map[string]any)
	if m["isManual"] != true || over["reasoning"] != true || !slices.Equal(over["reasoningLevels"].([]string), []string{"low", "max"}) {
		t.Fatalf("saved entry %v", m)
	}
	if got := st.provCapsFor("c", "m"); got == nil || !provBool(got["isManual"]) {
		t.Fatalf("avail %v", st.avail["c"])
	}
}

func TestProvConfigurableLevelsOnlyAddsPersistentWhenDeclared(t *testing.T) {
	plain := &provOptsDlg{auto: map[string]any{}, caps: map[string]any{}}
	if got := plain.configurableLevels(); !slices.Equal(got, []string{"low", "medium", "high", "xhigh", "max"}) {
		t.Fatalf("plain configurable = %v", got)
	}
	astra := &provOptsDlg{
		auto: map[string]any{"reasoningLevels": []any{"low", "medium", "high", "xhigh", "max", "persistent"}},
		caps: map[string]any{},
	}
	if got := astra.configurableLevels(); !slices.Equal(got, []string{"low", "medium", "high", "xhigh", "max", "persistent"}) {
		t.Fatalf("astra configurable = %v", got)
	}
	if got := astra.autoLevels(); !slices.Equal(got, []string{"low", "medium", "high", "xhigh", "max", "persistent"}) {
		t.Fatalf("astra autoLevels = %v", got)
	}
	if got := provSnapLevel("persistent", []string{"low", "medium", "high", "xhigh", "max"}); got != "max" {
		t.Fatalf("snap persistent = %q, want max", got)
	}
}

func TestProvConfigurableLevelsKeepsNone(t *testing.T) {
	hy4 := &provOptsDlg{
		auto: map[string]any{"reasoningLevels": []any{"none", "high"}},
		caps: map[string]any{},
	}
	if got := hy4.configurableLevels(); !slices.Equal(got, []string{"none", "low", "medium", "high", "xhigh", "max"}) {
		t.Fatalf("hy4 configurable = %v", got)
	}
	if got := hy4.autoLevels(); !slices.Equal(got, []string{"none", "high"}) {
		t.Fatalf("hy4 autoLevels = %v", got)
	}
	if got := provSnapLevel("low", []string{"none", "high"}); got != "none" {
		t.Fatalf("snap low = %q, want none", got)
	}
}
