package app

import (
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestLeadNumberHelpers(t *testing.T) {
	i18n.SetLanguage("en")
	for n, want := range map[int]string{61: "#61", 7: "#7", 0: "", -1: ""} {
		if got := leadNumber(n); got != want {
			t.Errorf("leadNumber(%d) = %q, want %q", n, got, want)
		}
	}
	if got := leadNumbered(api.LeadChild{N: 61, Title: "  Fix the login  "}); got != "#61 Fix the login" {
		t.Errorf("numbered = %q", got)
	}
	if got := leadNumbered(api.LeadChild{Title: "Old server"}); got != "Old server" {
		t.Errorf("an unnumbered thread got %q", got)
	}
	if got := leadNumbered(api.LeadChild{N: 3}); got != "#3 Untitled" {
		t.Errorf("an untitled thread got %q", got)
	}
}

const leadNumberLong = "Confirm the database migration before it rewrites every row of the orders table"

// leadNumberRig is a lead whose threads have the numbers the lead gave them,
// with gaps, one from a server that sends none, Alma and herdr threads, and
// #61 waiting on the user under a title too long for its card.
func leadNumberRig(t *testing.T) *leadDetailRig {
	t.Helper()
	i18n.SetLanguage("en")
	kid := leadDetailKid(leadNumberLong, "claude", "needs_you", "", nil)
	kid["ref"], kid["n"], kid["open"] = "herdr:w1:p61", 61, map[string]any{"pane": "w1:p61"}
	g := newLeadDetailRig(t, canvasPalette(theme.Light()), false, kid, nil, nil)
	now := time.Now()
	g.r.links.Children = []api.LeadChild{
		{Ref: "alma:t7", N: 7, Agent: "alma", Kind: "alma", Title: "Bump dependencies", State: "working",
			UpdatedAt: now.Add(-time.Minute).UnixMilli(), Open: api.LeadOpen{ThreadID: "t1"}},
		g.r.links.Children[0],
		{Ref: "herdr:w2:p3", N: 3, Agent: "codex", Kind: "herdr", Title: "Write the changelog", State: "working",
			UpdatedAt: now.Add(-20 * time.Minute).UnixMilli(), Open: api.LeadOpen{Pane: "w2:p3"}},
		{Ref: "herdr:w2:p9", Agent: "claude", Kind: "herdr", Title: "From an older server", State: "working",
			UpdatedAt: now.Add(-40 * time.Minute).UnixMilli(), Open: api.LeadOpen{Pane: "w2:p9"}},
	}
	g.frames(3)
	return g
}

// Each card shows its own number before its title, in every order, once; a
// thread without one shows none (Discord report: "#61 needs you", but no
// card said which was #61).
func TestLeadCardShowsTheLeadsNumber(t *testing.T) {
	g := leadNumberRig(t)
	titles := map[string]string{"#61": leadNumberLong, "#7": "Bump dependencies", "#3": "Write the changelog"}
	for _, mode := range leadSortModes {
		g.a.leadHub().setThreadSort(mode)
		g.frames(3)
		for n, title := range titles {
			nums := g.tt.FindAll(n)
			if len(nums) != 1 {
				t.Fatalf("%s: %d %q on screen, want 1; texts: %s", mode, len(nums), n, strings.Join(g.tt.Texts(), " | "))
			}
			// The card's text and its label (the button) both match the title.
			tr, ok := g.tt.Find(title)
			if !ok {
				t.Fatalf("%s: no %q", mode, title)
			}
			for _, r := range g.tt.FindAll(title) {
				if r.W < tr.W {
					tr = r
				}
			}
			nr := nums[0]
			if mid, tmid := nr.Y+nr.H/2, tr.Y+tr.H/2; mid < tmid-4 || mid > tmid+4 {
				t.Errorf("%s: %s sits on another row than %q (%v vs %v)", mode, n, title, nr, tr)
			}
			if nr.X+nr.W > tr.X+1 || nr.W <= 0 || nr.X+nr.W > leadDetailW {
				t.Errorf("%s: %s is not before %q in the card (%v vs %v)", mode, n, title, nr, tr)
			}
		}
		if !g.tt.HasText("From an older server") {
			t.Errorf("%s: the unnumbered thread is gone", mode)
		}
		for _, s := range g.tt.Texts() {
			if s == "#0" || strings.HasPrefix(s, "#0 ") {
				t.Errorf("%s: an unnumbered thread shows %q", mode, s)
			}
		}
	}
}

// A click on #61 opens #61, and the detail's head names it by number too.
func TestLeadCardNumberOpensThatThread(t *testing.T) {
	g := leadNumberRig(t)
	g.a.leadHub().setThreadSort(leadSortRunning)
	g.frames(2)
	g.shot("lead-number-list")
	g.click("#61")
	g.until("the #61 detail", func() bool { return g.r.det.ref == "herdr:w1:p61" && g.r.det.d != nil })
	g.frames(20)
	g.shot("lead-number-detail")
	if !g.tt.HasText("#61 " + leadNumberLong) {
		t.Errorf("the head does not say #61; texts: %s", strings.Join(g.tt.Texts(), " | "))
	}
}

// With a server that has no detail, the click on #7 opens #7's own chat.
func TestLeadCardNumberOpensTheChatOnAnOlderServer(t *testing.T) {
	g := leadNumberRig(t)
	g.old = true
	g.click("#7")
	g.until("the #7 chat", func() bool { return g.a.current == "t1" })
	if g.r.det.ref != "" {
		t.Errorf("a detail opened (%q)", g.r.det.ref)
	}
}
