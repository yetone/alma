package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestFileTreeDragToComposer(t *testing.T) {
	a, ts := liveApp()
	a.defaultModel = "p:m"
	tt, s, frames := fileTreeFixture(t, a)
	file := s.files.tree[0].Children[0]
	file.Name, file.Path = "sample #1.py", "src/sample #1.py"
	s.files.expanded["src"] = true
	const draft = "Check this"
	a.draft[a.current] = draft
	frames()
	row, ok := tt.Find(file.Name)
	form := a.w8().formR
	if !ok || form.W == 0 {
		t.Fatalf("missing file row or composer: %v, %v", row, form)
	}
	x, y := row.X+row.W/2, row.Y+row.H/2
	cx, cy := form.X+form.W/2, form.Y+form.H/2
	// The same row still takes external files into its parent folder.
	tt.DragFiles(x, y)
	if !s.files.dropOn || s.files.dropDir != "src" {
		t.Fatalf("external drag targeted %q, want src", s.files.dropDir)
	}
	tt.LeaveFiles()

	drag := func() {
		tt.Press(x, y)
		tt.Move(cx, cy)
		frames()
	}
	drag()
	tt.Move(cx, form.Y-50)
	tt.Release(cx, form.Y-50)
	frames()
	drag()
	tt.Key(0, ui.KeyEscape)
	tt.Release(cx, cy)
	frames()
	if got := a.draft[a.current]; got != draft || s.files.selected != "" {
		t.Fatalf("canceled drag changed draft %q or selection %q", got, s.files.selected)
	}
	drag()
	tt.Release(cx, cy)
	frames()
	const want = "Check this @[sample #1.py](alma://file/w1/src/sample%20%231.py) "
	if got := a.cmpRefMaterialize(a.current, a.draft[a.current]); got != want {
		t.Fatalf("dropped reference = %q, want %q", got, want)
	}
	if s.files.selected != "" || len(a.cmp.atts[a.current]) != 0 || len(ts.data.Messages) != 0 {
		t.Fatal("drag selected, attached, or sent a file")
	}
	a.draft[a.current] = draft
	frames()
	tt.RightClickAt(x, y)
	if err := tt.ChooseMenuItem("Mention in chat"); err != nil {
		t.Fatal(err)
	}
	frames()
	if got := a.cmpRefMaterialize(a.current, a.draft[a.current]); got != want {
		t.Fatalf("menu reference = %q, want %q", got, want)
	}
	if err := tt.Click(file.Name); err != nil {
		t.Fatal(err)
	}
	frames()
	if s.files.selected != file.Path {
		t.Fatalf("click selected %q, want %q", s.files.selected, file.Path)
	}
}

func TestFileTreeDragFolder(t *testing.T) {
	a, ts := liveApp()
	a.defaultModel = "p:m"
	tt, s, frames := fileTreeFixture(t, a)
	a.draft[a.current] = "Keep"
	frames()
	row, ok := tt.Find("src")
	form := a.w8().formR
	if !ok || form.W == 0 {
		t.Fatal("missing folder or composer")
	}
	x, y := row.X+row.W/2, row.Y+row.H/2
	cx, cy := form.X+form.W/2, form.Y+form.H/2
	tt.Press(x, y)
	tt.Move(cx, cy)
	frames()
	tt.Release(cx, cy)
	frames()
	if got := a.cmpRefMaterialize(a.current, a.draft[a.current]); got != "Keep @[src/](alma://file/w1/src) " {
		t.Fatalf("folder mention: %q", got)
	}
	if s.files.expanded["src"] || len(a.cmp.atts[a.current]) != 0 || len(ts.data.Messages) != 0 {
		t.Fatal("folder expanded, attached or sent")
	}
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	frames()
	if !s.files.expanded["src"] {
		t.Fatal("click did not expand folder")
	}
}
