package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// TestCardFrameShareErrorDismisses: when publishing a card fails without a
// share (e.g. no share-server token), the error bar can be closed: the share
// button toggles it shut instead of publishing again, the error row has its
// own Close button, Esc and a press outside close it too, and a later press
// publishes again (GitHub: Sachie154, alma-releases#1149).
func TestCardFrameShareErrorDismisses(t *testing.T) {
	prev := i18n.Tag()
	t.Cleanup(func() { i18n.SetLanguage(prev) })
	i18n.SetLanguage("en")

	a := New()
	defer a.Close()
	posted := make(chan func(), 16)
	a.post = func(fn func()) { posted <- fn }
	st := a.cardShares()
	st.loaded = true
	meta := bpgCardMeta{sourceKey: "card:c1", cardID: "c1", version: 1}
	in := &bpgInput{title: "Revenue Dashboard", html: "<div>v1</div>", cardID: "c1", version: 1}
	setErr := func() {
		st.setErr("card:c1", &api.Error{Status: 401, Message: "unauthorized"})
		st.openKey = "card:c1"
	}
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Padding(16).Width(720).Background(p.Background).Children(func() {
			a.bpCardFrame(c, p, "k1", in, meta, false, func() {
				ui.Box(c).Height(60).FillWidth()
			})
		})
	}, 760, 420)
	tt.Frame()
	closed := func() bool {
		return st.openKey == "" && st.errMsg["card:c1"] == "" && !tt.HasText("Share settings") && !tt.HasText("Save HTML")
	}

	// The error bar's own Close button.
	setErr()
	tt.Frame()
	if !tt.HasText("Share settings") || !tt.HasText("Save HTML") {
		t.Fatalf("error bar not shown: %q", tt.Texts())
	}
	if err := tt.Click("Close"); err != nil {
		t.Fatalf("Click Close: %v", err)
	}
	tt.Frame()
	if !closed() {
		t.Fatalf("Close did not dismiss the error bar: openKey=%q err=%q texts=%q", st.openKey, st.errMsg["card:c1"], tt.Texts())
	}

	// The share button toggles an open error bar shut without publishing.
	setErr()
	tt.Frame()
	if err := tt.Click("Share as web page"); err != nil {
		t.Fatalf("Click Share: %v", err)
	}
	tt.Frame()
	if !closed() {
		t.Fatalf("share button did not close the error bar: openKey=%q err=%q texts=%q", st.openKey, st.errMsg["card:c1"], tt.Texts())
	}
	if st.busy["card:c1"] {
		t.Fatal("closing the error bar started a publish")
	}

	// Pressing it again with the bar closed publishes again (and the failure
	// brings the bar back).
	if err := tt.Click("Share as web page"); err != nil {
		t.Fatalf("Click Share again: %v", err)
	}
	if !st.busy["card:c1"] {
		t.Fatal("share button with the bar closed did not publish")
	}
	deadline := time.After(5 * time.Second)
	for st.busy["card:c1"] {
		select {
		case fn := <-posted:
			fn()
		case <-deadline:
			t.Fatal("publish did not settle")
		}
	}
	tt.Frame()
	if st.openKey != "card:c1" || st.errMsg["card:c1"] == "" || !tt.HasText("Share settings") {
		t.Fatalf("failed publish did not reopen the error bar: openKey=%q err=%q texts=%q", st.openKey, st.errMsg["card:c1"], tt.Texts())
	}

	// Esc closes it.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !closed() {
		t.Fatalf("Esc did not dismiss the error bar: openKey=%q err=%q texts=%q", st.openKey, st.errMsg["card:c1"], tt.Texts())
	}

	// A press outside closes it.
	setErr()
	tt.Frame()
	tt.ClickAt(740, 400)
	tt.Frame()
	if !closed() {
		t.Fatalf("press outside did not dismiss the error bar: openKey=%q err=%q texts=%q", st.openKey, st.errMsg["card:c1"], tt.Texts())
	}
}
