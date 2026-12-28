package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

func splitLeavesOf(trees []*cvSplitBranch, id string) []string {
	t := cvSplitTreeOf(trees, id)
	if t == nil {
		return nil
	}
	return cvSplitLeaves(cvSplitNode{br: t}, nil)
}

func TestCvSplitAppend(t *testing.T) {
	trees := cvSplitAppend(nil, "a", "b")
	trees = cvSplitAppend(trees, "a", "c")
	if got := splitLeavesOf(trees, "a"); !slices.Equal(got, []string{"a", "b", "c"}) || trees[0].axis != "row" {
		t.Fatalf("after a row: %v", got)
	}
	// Chats one over the other keep their column; the new one is beside both.
	trees = cvSplitAppend(cvSplitInsert(nil, "a", "b", "bottom"), "a", "c")
	if len(trees) != 1 || trees[0].axis != "row" || len(trees[0].children) != 2 ||
		trees[0].children[0].br == nil || trees[0].children[0].br.axis != "column" || trees[0].children[1].id != "c" {
		t.Fatalf("after a column: %s", cvSplitJSON(trees))
	}
	if other := cvSplitInsert(nil, "x", "y", "right"); len(cvSplitAppend(other, "a", "b")) != 2 {
		t.Fatal("another group should stay")
	}
}

func TestHdcSplitStoredLeavesOutNewChats(t *testing.T) {
	a, b := hdcSplitID("h", "p1"), hdcSplitID("h", "p2")
	n := hdcSplitID("h", hdsCreatingID())
	trees := cvSplitAppend(cvSplitInsert(nil, a, b, "right"), a, n)
	if s := cvSplitJSON(hdcSplitStored(trees)); strings.Contains(s, hdsCreatingPrefix) || !strings.Contains(s, "p2") {
		t.Fatalf("stored %s", s)
	}
	if len(splitLeavesOf(trees, a)) != 3 {
		t.Fatal("storing took the new chat off the screen")
	}
	if got := hdcSplitStored(cvSplitInsert(nil, a, n, "right")); len(got) != 0 {
		t.Fatalf("one chat and a new one stored a group: %s", cvSplitJSON(got))
	}
}

// Two new chats sent one after the other: neither pane is listed yet, and
// both keep their places.
func TestHdsBesideTwoFreshPanes(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)
	for _, id := range []string{"p8", "p9"} {
		a.hdsSeedBeside(herdr.LocalHostID, herdr.Pane{ID: id})
	}
	for _, id := range []string{"p8", "p9"} {
		if p := a.hdsFresh(herdr.LocalHostID, id); p == nil || p.ID != id {
			t.Errorf("%s: %v", id, p)
		}
	}
	if a.hdsFresh("other", "p8") != nil {
		t.Error("fresh on another computer")
	}
}
