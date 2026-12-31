package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
)

// A thread working in the background folds into a closed Working group;
// the open one stays where it is, one asking for an approval stays out,
// and one that stops comes back after the hold (T3Code's inbox).
func TestSidebarWorkingFold(t *testing.T) {
	defer func() { inbox = inboxState{} }()
	defer func(w func(*App, string) (int, int)) { sbWaitingCounts = w }(sbWaitingCounts)
	inbox = inboxState{read: true} // closed, as these cases start
	a, _ := liveApp()
	now := time.Now().UTC().Format(time.RFC3339)
	a.threads = append(a.threads,
		api.Thread{ID: "bg", Title: "Background refactor", UpdatedAt: now},
		api.Thread{ID: "ask", Title: "Needs approval", UpdatedAt: now},
		api.Thread{ID: "idle", Title: "Idle chat", UpdatedAt: now})
	a.generating["t1"], a.generating["bg"], a.generating["ask"] = true, true, true
	sbWaitingCounts = func(_ *App, id string) (int, int) {
		if id == "ask" {
			return 1, 0
		}
		return 0, 0
	}
	a.sidebarShown = true
	a.sbTouch()
	tt := ui.NewTester(a.View, 1200, 800)
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	hdr, ok := tt.Find("Working")
	if !ok {
		t.Fatal("no Working group")
	}
	if tt.HasText("Background refactor") {
		t.Fatal("the background thread is still a row in the list")
	}
	for _, s := range []string{"Hello", "Needs approval", "Idle chat"} {
		if !tt.HasText(s) {
			t.Fatalf("%q folded away", s)
		}
	}
	tt.ClickAt(hdr.X+hdr.W/2, hdr.Y+hdr.H/2)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Background refactor") {
		t.Fatal("opening Working doesn't show its thread")
	}
	inbox.open = false
	tt.Frame()
	tt.Advance(time.Second)    // the fold is over
	delete(a.generating, "bg") // its run ended
	tt.Frame()
	if tt.HasText("Background refactor") {
		t.Fatal("a thread that just stopped left at once (no hold)")
	}
	inbox.held["bg"] = time.Now().Add(-time.Millisecond) // the hold ran out
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Background refactor") {
		t.Fatalf("a finished thread didn't come back to the list (held %v folded %v)", inbox.held, inbox.folded)
	}
	if len(inbox.work) != 0 {
		t.Fatal("the Working group outlived its last thread")
	}
}

// The open thread's run still shows in Working: opening the running
// thread kept its row but took the header and spinner away, and opening
// any other thread brought them back (tangcuyu, Linux, compact sidebar).
func TestSidebarWorkingCountsOpenThread(t *testing.T) {
	defer func() { inbox = inboxState{} }()
	inbox = inboxState{read: true} // closed, as these cases start
	a, _ := liveApp()
	now := time.Now().UTC().Format(time.RFC3339)
	a.threads = append(a.threads, api.Thread{ID: "def", Title: "Default chat", UpdatedAt: now})
	run := a.current
	a.generating[run] = true
	a.sidebarShown = true
	a.sbTouch()
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("Working"); !ok {
		t.Fatal("the open thread is running, but there is no Working header")
	}
	if !tt.HasText("Hello") {
		t.Fatal("the open running thread folded out of sight")
	}
	a.current = "def"
	a.sbTouch()
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("Working"); !ok {
		t.Fatal("no Working header with another thread open")
	}
	a.current = run
	a.sbTouch()
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("Working"); !ok {
		t.Fatal("going back to the running thread took the Working header away")
	}
	hdr, _ := tt.Find("Working")
	tt.ClickAt(hdr.X+hdr.W/2, hdr.Y+hdr.H/2)
	tt.Frame()
	tt.Frame()
	if len(inbox.work) != 1 || !tt.HasText("Hello") {
		t.Fatalf("expanded Working doesn't hold the open running thread (work %v)", inbox.work)
	}
}

// The running thread's row keeps its spinner while it is open and under
// the pointer: clicking the running chat open leaves the pointer on its
// row, and the hover buttons (Snooze, Delete) took the spinner's place, so
// the indicator went away on opening it and came back once another chat
// was clicked (tangcuyu, Linux, Simple sidebar; still so in 0.4.902 after
// the Working header was fixed). Sidebar.tsx shows WorkingIndicator in
// place of the end buttons for a generating thread.
func TestSidebarOpenRunningRowKeepsSpinner(t *testing.T) {
	defer func() { inbox = inboxState{} }()
	inbox = inboxState{read: true} // closed, as these cases start
	a, _ := liveApp()
	now := time.Now().UTC().Format(time.RFC3339)
	a.threads = append(a.threads, api.Thread{ID: "def", Title: "Default chat", UpdatedAt: now})
	run := a.current
	a.generating[run] = true
	a.sidebarShown = true
	a.sbTouch()
	tt := ui.NewTester(a.View, 1200, 800)
	frames := func() {
		for i := 0; i < 3; i++ {
			tt.Frame()
		}
	}
	frames()
	// rowState reports whether a Working-labeled spinner sits at the end
	// of the row titled title, and whether its Delete button shows.
	rowState := func(title string) (spinner, del bool) {
		r, ok := tt.Find(title)
		if !ok {
			t.Fatalf("no %q row (texts %v)", title, tt.Texts())
		}
		on := func(b ui.Rect) bool {
			cy := b.Y + b.H/2
			return b.X > r.X && cy >= r.Y-4 && cy <= r.Y+r.H+4
		}
		for _, b := range tt.FindAll("Working") {
			if on(b) {
				spinner = true
			}
		}
		for _, b := range tt.FindAll("Delete") {
			if on(b) {
				del = true
			}
		}
		return spinner, del
	}

	if err := tt.Click("Default chat"); err != nil {
		t.Fatal(err)
	}
	frames()
	if a.current != "def" {
		t.Fatalf("clicking Default chat opened %q", a.current)
	}
	if err := tt.Click("Working"); err != nil { // expand the group to reach the running chat
		t.Fatal(err)
	}
	frames()
	tt.Advance(time.Second) // the fold is over
	if spin, _ := rowState("Hello"); !spin {
		t.Fatal("the running row shows no spinner in the Working group")
	}
	if err := tt.Click("Hello"); err != nil { // the pointer stays on the row
		t.Fatal(err)
	}
	frames()
	if a.current != run {
		t.Fatalf("clicking the running row opened %q", a.current)
	}
	if _, ok := tt.Find("Working"); !ok {
		t.Fatal("opening the running thread took the Working header away")
	}
	spin, del := rowState("Hello")
	if !spin {
		t.Fatal("opening the running thread took its row's spinner away (the hover buttons took its place)")
	}
	if del {
		t.Fatal("the running row offers Delete on hover; Sidebar.tsx shows only the working indicator")
	}

	// Collapsed again: the open running row is in the list, still spinning
	// under the pointer.
	inbox.open = false
	frames()
	r, _ := tt.Find("Hello")
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	frames()
	if spin, _ := rowState("Hello"); !spin {
		t.Fatal("the open running row in the list lost its spinner under the pointer")
	}

	// Back to Default chat: the run folds under Working, as before.
	if err := tt.Click("Default chat"); err != nil {
		t.Fatal(err)
	}
	frames()
	if _, ok := tt.Find("Working"); !ok {
		t.Fatal("no Working header with another thread open")
	}
}

// Closing Working by hand folds the open running thread too: with it the
// only thread at work, the chevron moved it between the group and the
// list, so closing did nothing and the thread stayed (tangcuyu, Linux).
// Opening another thread brings it back as a folded one; it running while
// open with the group closed keeps it in the list.
func TestSidebarWorkingCloseFoldsOpenThread(t *testing.T) {
	defer func() { inbox = inboxState{} }()
	inbox = inboxState{read: true} // closed, as these cases start
	a, _ := liveApp()
	now := time.Now().UTC().Format(time.RFC3339)
	a.threads = append(a.threads, api.Thread{ID: "def", Title: "Default chat", UpdatedAt: now})
	run := a.current
	a.generating[run] = true
	a.sidebarShown = true
	a.sbTouch()
	tt := ui.NewTester(a.View, 1200, 800)
	frames := func() {
		for i := 0; i < 3; i++ {
			tt.Frame()
		}
	}
	inSidebar := func() bool { // the title strip's breadcrumb names it too
		for _, r := range tt.FindAll("Hello") {
			if r.X < sidebarW {
				return true
			}
		}
		return false
	}
	frames()
	if !inSidebar() {
		t.Fatal("a thread that started running while open left the list")
	}
	click := func() {
		hdr, ok := tt.Find("Working")
		if !ok {
			t.Fatal("no Working header")
		}
		tt.ClickAt(hdr.X+hdr.W/2, hdr.Y+hdr.H/2)
		frames()
		tt.Advance(time.Second) // the fold is over
	}
	click() // open
	if !inbox.open || !inSidebar() {
		t.Fatal("opening Working doesn't show the open running thread")
	}
	click() // close
	if inbox.open || inSidebar() {
		t.Fatal("closing Working left the open running thread in sight")
	}
	if _, ok := tt.Find("Working"); !ok {
		t.Fatal("closing Working took its header away")
	}
	click() // open again
	if !inSidebar() {
		t.Fatal("reopening Working doesn't bring the thread back")
	}
	click()
	delete(a.generating, run)
	inbox.held = map[string]time.Time{}
	frames()
	if !inSidebar() {
		t.Fatal("the thread didn't come back once its run ended")
	}
	if inbox.shut != "" {
		t.Fatal("the hand fold outlived the run")
	}
}

// Working starts expanded, so a run in the background is in sight; closing
// it by hand is remembered (Discord: Alex, "进行中默认自动打开").
func TestSidebarWorkingOpenByDefault(t *testing.T) {
	defer func() { inbox = inboxState{} }()
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
	inbox = inboxState{}
	a, _ := liveApp()
	now := time.Now().UTC().Format(time.RFC3339)
	a.threads = append(a.threads, api.Thread{ID: "bg", Title: "Background refactor", UpdatedAt: now})
	a.generating["bg"] = true
	a.sidebarShown = true
	a.sbTouch()
	tt := ui.NewTester(a.View, 1200, 800)
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	if !tt.HasText("Background refactor") {
		t.Fatal("Working starts closed: the running thread is out of sight")
	}
	hdr, ok := tt.Find("Working")
	if !ok {
		t.Fatal("no Working group")
	}
	tt.ClickAt(hdr.X+hdr.W/2, hdr.Y+hdr.H/2)
	tt.Frame()
	var v string
	if artPrefGet(inboxOpenPref, &v); v != "0" {
		t.Fatalf("closing Working isn't remembered: %q", v)
	}
	inbox = inboxState{}
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	tt.Advance(time.Second) // the fold is over
	if inbox.open || tt.HasText("Background refactor") {
		t.Fatal("Working reopened after being closed by hand")
	}
}
