package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// A thread row's menu opens it as a split beside the open thread (Open on
// the right / Open below), as dragging the row to the chat's edge does; the
// open thread's own row has neither (X: @Tombylin).
func TestSidebarMenuOpensSplit(t *testing.T) {
	oldPath := cvLocalPath
	local := filepath.Join(t.TempDir(), "local.json")
	cvLocalPath = func() string { return local }
	cvLocal.mu.Lock()
	cvLocal.loaded, cvLocal.m = false, nil
	cvLocal.mu.Unlock()
	t.Cleanup(func() {
		cvLocalPath = oldPath
		cvLocal.mu.Lock()
		cvLocal.loaded, cvLocal.m = false, nil
		cvLocal.mu.Unlock()
	})

	for _, side := range []struct{ label, want string }{{"Open on the right", "right"}, {"Open below", "bottom"}} {
		a, _ := liveApp()
		a.post = func(func()) {}
		a.cvs.trees = nil
		a.threads = append(a.threads, api.Thread{ID: "t2", Title: "Other", UpdatedAt: time.Now().UTC().Format(time.RFC3339)})
		tt := ui.NewTester(a.View, 1280, 820)
		tt.Frame()

		a.sbOpenMenu("t1", 80, 120)
		for i := 0; i < 4; i++ {
			tt.Frame()
			tt.Advance(100 * time.Millisecond)
		}
		if err := tt.Click("Open & View"); err != nil {
			t.Fatalf("open Open & View on t1: %v", err)
		}
		for i := 0; i < 4; i++ {
			tt.Frame()
			tt.Advance(100 * time.Millisecond)
		}
		if _, ok := tt.Find(side.label); ok {
			t.Fatalf("the open thread's own menu offers %q", side.label)
		}
		a.sb.menu = nil
		for i := 0; i < 4; i++ {
			tt.Frame()
			tt.Advance(100 * time.Millisecond)
		}

		a.sbOpenMenu("t2", 80, 120)
		for i := 0; i < 4; i++ {
			tt.Frame()
			tt.Advance(100 * time.Millisecond)
		}
		if err := tt.Click("Open & View"); err != nil {
			t.Fatalf("open Open & View on t2: %v", err)
		}
		for i := 0; i < 4; i++ {
			tt.Frame()
			tt.Advance(100 * time.Millisecond)
		}
		if err := tt.Click(side.label); err != nil {
			t.Fatalf("%s: %v (%v)", side.label, err, tt.Texts())
		}
		tt.Frame()
		tree := cvSplitTreeOf(a.cvs.trees, "t2")
		if tree == nil || cvSplitTreeOf(a.cvs.trees, "t1") != tree {
			t.Fatalf("%s: t2 not split beside t1: %+v", side.label, a.cvs.trees)
		}
		if a.sb.menu != nil {
			t.Fatalf("%s: the menu stayed open", side.label)
		}
	}
}
