package app

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// rcAllRemote is the herdr-remote side of a test with two computers,
// the other one's tunnel ready.
type rcAllRemote struct {
	hosts []herdr.RemoteHost
	state string
}

func (f rcAllRemote) Info() (string, bool, []herdr.RemoteHost, error) {
	return "tok", true, f.hosts, nil
}
func (f rcAllRemote) Status(id string) (herdr.TunnelStatus, error) {
	st := f.state
	if st == "" {
		st = herdr.TunnelReady
	}
	return herdr.TunnelStatus{State: st, Route: "direct"}, nil
}
func (rcAllRemote) Connect(string) error   { return nil }
func (rcAllRemote) Reconnect(string) error { return nil }

// rcAllAppTest is a window with two computers: this one and "studio"
// (Studio), whose chat is k. The prefs go to a temp folder.
func rcAllAppTest(t *testing.T) (*App, *App, *ui.Tester) {
	t.Helper()
	dir, _ := os.MkdirTemp("", "rcall")
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(dir, "prefs.json"))
	prev := i18n.Language()
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage(prev) })

	r := New()
	r.post = func(fn func()) { fn() }
	r.connected, r.threadsReady = true, true
	r.rc.loaded = true
	k := r.rcAllKidTest("studio")
	r.rc.kids = map[string]*App{"studio": k}
	r.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", rcAllRemote{hosts: []herdr.RemoteHost{{ID: "studio", Label: "Studio"}}}, hdsPrefs{})
	r.hds.reg.Refresh()
	r.hds.reg.TakeStatus("studio", herdr.TunnelStatus{State: herdr.TunnelReady, Route: "direct"})
	r.hds.watched = map[string]bool{}
	t.Cleanup(r.hds.reg.Close)
	r.sidebarShown = true
	r.sidebarMode = "project"
	tt := ui.NewTester(r.View, 1280, 820)
	return r, k, tt
}

// rcAllKidTest is a remote chat of host that is connected with its
// threads, as one that was the one shown would be.
func (r *App) rcAllKidTest(host string) *App {
	k := New()
	k.rc.parent, k.rc.host = r, host
	k.post = r.post
	k.connected, k.threadsReady = true, true
	k.sidebarShown = true
	return k
}

func rcAllThread(id, title, wsID, at string) api.Thread {
	t := api.Thread{ID: id, Title: title, UpdatedAt: at}
	if wsID != "" {
		t.WorkspaceID = &wsID
	}
	return t
}

func rcAllFrame(tt *ui.Tester) {
	for i := 0; i < 4; i++ {
		tt.Frame()
	}
}

// All computers is the sidebar's view, not a computer: turning it on
// keeps the chat the window shows and Herdr on its computer; the picker
// remembers it.
func TestRcAllEnterKeepsChatAndHerdr(t *testing.T) {
	r, k, _ := rcAllAppTest(t)
	r.hds.reg.Select("studio")
	r.rcSelect("studio")
	r.rcAllEnter()
	if !r.all.on || r.rc.sel != "studio" || r.rcFront() != k || r.rc.pending != "" {
		t.Fatalf("All computers: on=%v sel=%q front=%v pending=%q", r.all.on, r.rc.sel, r.rcFront() == k, r.rc.pending)
	}
	if got := r.hds.reg.State().Selected; got != "studio" {
		t.Fatalf("Herdr moved to %q", got)
	}
	var pref string
	artPrefGet(rcAllPref, &pref)
	if pref != "1" {
		t.Fatalf("remembered all = %q", pref)
	}
	r.rcSync()
	if !r.all.on || r.rc.sel != "studio" {
		t.Fatalf("after a frame: on=%v sel=%q", r.all.on, r.rc.sel)
	}
	// Picking one computer leaves All computers for its own sidebar.
	r.rcAllLeave()
	r.rcSelect("")
	if r.all.on || r.rc.sel != "" || r.rcFront() != r {
		t.Fatalf("pick of This Mac: on=%v sel=%q", r.all.on, r.rc.sel)
	}
	artPrefGet(rcAllPref, &pref)
	if pref != "0" {
		t.Fatalf("remembered all after leaving = %q", pref)
	}
}

// An older build remembered All computers as the picked computer
// (alma.chat.host = "all"): it reads as All computers here.
func TestRcAllReadsTheOldPick(t *testing.T) {
	dir, _ := os.MkdirTemp("", "rcallold")
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(dir, "prefs.json"))
	artPrefSet(rcSelectedKey, rcAllHosts)
	r := New()
	r.rcLoad()
	if !r.all.on || r.rc.sel != "" {
		t.Fatalf("old pick: on=%v sel=%q", r.all.on, r.rc.sel)
	}
	var pref string
	artPrefGet(rcAllPref, &pref)
	if pref != "1" {
		t.Fatalf("old pick not carried over: %q", pref)
	}
}

// With only this computer left, All computers is this computer's own
// sidebar again.
func TestRcAllLeavesWithOneComputer(t *testing.T) {
	dir, _ := os.MkdirTemp("", "rcallone")
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(dir, "prefs.json"))
	r := New()
	r.post = func(fn func()) { fn() }
	r.connected, r.threadsReady = true, true
	r.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", rcAllRemote{}, hdsPrefs{})
	r.hds.reg.Refresh()
	t.Cleanup(r.hds.reg.Close)
	r.all.on = true
	r.rcSync()
	if r.all.on {
		t.Fatal("All computers stayed with one computer")
	}
}

// A chat picked in All computers opens on its own computer: a loaded one
// at once, one still loading as soon as its chat is ready; this
// computer's opens here. All computers stays on in the sidebar.
func TestRcAllOpenChatOnItsComputer(t *testing.T) {
	r, k, _ := rcAllAppTest(t)
	r.threads = []api.Thread{rcAllThread("lt1", "Local one", "", time.Now().UTC().Format(time.RFC3339))}
	k.threads = []api.Thread{
		rcAllThread("rt1", "Remote one", "", time.Now().UTC().Format(time.RFC3339)),
		rcAllThread("rt2", "Remote two", "", time.Now().UTC().Format(time.RFC3339)),
	}
	r.rcAllEnter()

	// Loaded: switches at once and opens the chat there.
	r.rcAllOpen("studio", "rt1")
	if r.rc.sel != "studio" || r.rcFront() != k || k.current != "rt1" || !r.all.on {
		t.Fatalf("loaded pick: sel=%q kid=%v kid.current=%q all=%v", r.rc.sel, r.rcFront() == k, k.current, r.all.on)
	}
	if r.current == "rt1" {
		t.Fatal("the chat opened on this computer too")
	}

	// Still loading: waits, then commits and opens it.
	r.rcSelect("") // back to this computer's chat, All computers on
	k.connected, k.threadsReady = false, false
	r.rcAllOpen("studio", "rt2")
	if r.rc.sel != "" || r.rc.pending != "studio" || k.current != "rt1" || !r.all.on {
		t.Fatalf("loading pick: sel=%q pending=%q kid.current=%q all=%v", r.rc.sel, r.rc.pending, k.current, r.all.on)
	}
	k.connected, k.threadsReady = true, true
	r.rcSync()
	if r.rc.sel != "studio" || k.current != "rt2" || !r.all.on {
		t.Fatalf("after loading: sel=%q kid.current=%q all=%v", r.rc.sel, k.current, r.all.on)
	}

	// This computer's: back here and its chat opens here, still All computers.
	r.rcAllOpen(herdr.LocalHostID, "lt1")
	if r.rc.sel != "" || r.rcFront() != r || r.current != "lt1" || !r.all.on {
		t.Fatalf("local pick: sel=%q current=%q all=%v", r.rc.sel, r.current, r.all.on)
	}
	if k.current != "rt2" {
		t.Fatalf("the remote chat moved: %q", k.current)
	}
}

// A loaded computer picked from the menu (not from a chat row) clears no
// chat: it shows its own current one.
func TestRcAllLeavingByMenuClearsThePendingChat(t *testing.T) {
	r, k, _ := rcAllAppTest(t)
	k.threads = []api.Thread{rcAllThread("rt1", "Remote one", "", time.Now().UTC().Format(time.RFC3339))}
	r.rcAllEnter()
	k.connected, k.threadsReady = false, false
	r.rcAllOpen("studio", "rt1")
	if r.rc.pending != "studio" {
		t.Fatalf("pending=%q", r.rc.pending)
	}
	r.rcAllLeave() // the menu's This Mac: leaves All computers
	r.rcSelect("")
	k.connected, k.threadsReady = true, true
	r.rcSync()
	if r.rc.sel != "" || k.current != "" || r.all.on {
		t.Fatalf("the old row opened a chat: sel=%q kid.current=%q all=%v", r.rc.sel, k.current, r.all.on)
	}
}

// The unread count of All computers is every computer's; while All
// computers lists the sidebar, the shown computer's rcUnread is that
// total too (the Alma tab's badge).
func TestRcAllUnreadTotal(t *testing.T) {
	r, k, _ := rcAllAppTest(t)
	r.threads = []api.Thread{rcAllThread("lt1", "Local one", "", time.Now().UTC().Format(time.RFC3339))}
	k.threads = []api.Thread{rcAllThread("rt1", "Remote one", "", time.Now().UTC().Format(time.RFC3339))}
	r.unread["lt1"] = true
	k.unread["rt1"] = true
	if got := r.rcUnread(rcAllHosts); got != 2 {
		t.Fatalf("All computers unread = %d, want 2", got)
	}
	if r.rcUnreadHost(herdr.LocalHostID) != 1 || r.rcUnreadHost("studio") != 1 {
		t.Fatalf("per computer: local %d studio %d", r.rcUnreadHost(herdr.LocalHostID), r.rcUnreadHost("studio"))
	}
	if got := r.rcUnread(""); got != 1 {
		t.Fatalf("single view local unread = %d, want 1", got)
	}
	r.rcAllEnter()
	if got := r.rcUnread(""); got != 2 {
		t.Fatalf("All computers' shown computer unread = %d, want the total 2", got)
	}
	if r.rcUnreadHost("studio") != 1 {
		t.Fatalf("per computer while All computers: studio %d", r.rcUnreadHost("studio"))
	}
}

// rcAllShot saves the tester's screen when ALMA_E2E_SHOTS names a folder.
func rcAllShot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("ALMA_E2E_SHOTS")
	if dir == "" {
		return
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, tt.Image()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".png"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// rcAllSide returns the screen's finds of s in the sidebar's column.
func rcAllSide(tt *ui.Tester, s string) []ui.Rect {
	var out []ui.Rect
	for _, f := range tt.FindAll(s) {
		if f.X < 400 {
			out = append(out, f)
		}
	}
	return out
}

// The computer picker offers All computers when there is another
// computer; picking it turns the sidebar to All computers, the chat
// still this computer's. With one computer the picker keeps to it.
func TestRcAllPickerEntry(t *testing.T) {
	r, k, tt := rcAllAppTest(t)
	now := time.Now().UTC().Format(time.RFC3339)
	r.threads = []api.Thread{rcAllThread("lt1", "Local alpha", "p-local", now)}
	r.sb.workspaces = []api.Workspace{{ID: "p-local", Name: "Notes", Path: "/tmp/notes"}}
	k.threads = []api.Thread{rcAllThread("rt1", "Remote alpha", "p-tools", now)}
	k.sb.workspaces = []api.Workspace{{ID: "p-tools", Name: "tools", Path: "/home/cube/tools"}}
	rcAllFrame(tt)
	if tt.HasText("All computers") {
		t.Fatalf("All computers shown on this computer's chat: %v", tt.Texts())
	}
	bar, ok := tt.Find("This Mac")
	if !ok {
		t.Fatalf("no computer picker: %v", tt.Texts())
	}
	tt.ClickAt(bar.X+bar.W/2, bar.Y+bar.H/2)
	rcAllFrame(tt)
	if !tt.HasText("Studio") || tt.HasText("2.100") {
		t.Fatalf("the picker lists the computers wrong: %v", tt.Texts())
	}
	for i := 0; i < 30; i++ { // the popover's entrance
		tt.Advance(16 * time.Millisecond)
	}
	rcAllShot(t, tt, "rc-all-picker-menu")
	all, ok := tt.Find("All computers")
	if !ok {
		t.Fatalf("the picker has no All computers: %v", tt.Texts())
	}
	tt.ClickAt(all.X+all.W/2, all.Y+all.H/2)
	rcAllFrame(tt)
	if !r.all.on || r.rc.sel != "" {
		t.Fatalf("picker's All computers: on=%v sel=%q", r.all.on, r.rc.sel)
	}
	for _, want := range []string{"All computers", "This Mac", "Notes", "Local alpha", "Studio", "tools", "Remote alpha"} {
		if !tt.HasText(want) {
			t.Fatalf("All computers from the picker is missing %q: %v", want, tt.Texts())
		}
	}
	// Picking Studio from the picker leaves All computers for Studio's own sidebar.
	bar, _ = tt.Find("All computers")
	tt.ClickAt(bar.X+bar.W/2, bar.Y+bar.H/2)
	rcAllFrame(tt)
	var st ui.Rect
	ok = false
	for _, f := range tt.FindAll("Studio") { // the popover's row is the topmost; the list's header is lower
		if !ok || f.Y < st.Y {
			st, ok = f, true
		}
	}
	if !ok {
		t.Fatalf("no Studio in the picker: %v", tt.Texts())
	}
	tt.ClickAt(st.X+st.W/2, st.Y+st.H/2)
	rcAllFrame(tt)
	for i := 0; i < 40; i++ { // the popover's exit
		tt.Advance(16 * time.Millisecond)
	}
	if r.all.on || r.rc.sel != "studio" {
		t.Fatalf("picker's Studio: on=%v sel=%q", r.all.on, r.rc.sel)
	}
	// Studio's own sidebar: its project list, no other computer's rows.
	if !tt.HasText("tools") || tt.HasText("Local alpha") || tt.HasText("All computers") {
		t.Fatalf("single Studio sidebar: %v", tt.Texts())
	}
}

// With one computer the picker lists no All computers.
func TestRcAllPickerHasNoneWithOneComputer(t *testing.T) {
	dir, _ := os.MkdirTemp("", "rcallone2")
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(dir, "prefs.json"))
	prev := i18n.Language()
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage(prev) })
	r := New()
	r.post = func(fn func()) { fn() }
	r.connected, r.threadsReady = true, true
	r.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", rcAllRemote{}, hdsPrefs{})
	r.hds.reg.Refresh()
	r.hds.watched = map[string]bool{}
	t.Cleanup(r.hds.reg.Close)
	r.sidebarShown = true
	tt := ui.NewTester(r.View, 1280, 820)
	rcAllFrame(tt)
	bar, ok := tt.Find("This Mac")
	if !ok {
		t.Fatalf("no computer picker: %v", tt.Texts())
	}
	tt.ClickAt(bar.X+bar.W/2, bar.Y+bar.H/2)
	rcAllFrame(tt)
	if tt.HasText("All computers") {
		t.Fatalf("one computer offered All computers: %v", tt.Texts())
	}
}

// All computers draws a section per computer, its projects inside each
// (empty ones too, as the one-computer project sidebar lists them), this
// computer first and its chats without a project under Uncategorized. A
// chat row opens its chat on its own computer while the sidebar stays on
// All computers, highlighting the chat shown; a computer folds; pinned
// chats of both computers sit in one Pinned section on top.
func TestRcAllSidebarGroupsAndOpens(t *testing.T) {
	r, k, tt := rcAllAppTest(t)
	now := time.Now().UTC().Format(time.RFC3339)
	r.threads = []api.Thread{
		rcAllThread("lt1", "Local alpha", "p-local", now),
		rcAllThread("lt2", "Local beta", "p-local", now),
		rcAllThread("lt3", "Loose local", "", now), // no project: Uncategorized
	}
	r.sb.workspaces = []api.Workspace{
		{ID: "p-local", Name: "Notes", Path: "/tmp/notes"},
		{ID: "p-empty", Name: "Quiet local", Path: "/tmp/quiet"},
	}
	k.threads = []api.Thread{
		rcAllThread("rt1", "Remote alpha", "p-tools", now),
		rcAllThread("rt2", "Remote beta", "p-tools", now),
	}
	k.sb.workspaces = []api.Workspace{
		{ID: "p-tools", Name: "tools", Path: "/home/cube/tools"},
		{ID: "p-empty2", Name: "Quiet remote", Path: "/home/cube/quiet"},
	}
	r.rcAllEnter()
	r.sbTouch()
	k.sbTouch()
	rcAllFrame(tt)

	for _, want := range []string{"All computers", "This Mac", "Studio", "Notes", "Quiet local", "Uncategorized", "tools", "Quiet remote",
		"Local alpha", "Remote alpha", "Local beta", "Remote beta"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q on screen: %v", want, tt.Texts())
		}
	}
	if tt.HasText("Loose local") {
		t.Fatal("Uncategorized is open by default in All computers")
	}
	y := func(s string) float32 {
		f, ok := tt.Find(s)
		if !ok {
			t.Fatalf("no %q on screen", s)
		}
		return f.Y
	}
	la, lb := y("Local alpha"), y("Local beta")
	if la > lb {
		la, lb = lb, la
	}
	if !(y("This Mac") < y("Notes") && y("Notes") < la && lb < y("Quiet local") &&
		y("Quiet local") < y("Uncategorized") && y("Uncategorized") < y("Studio") &&
		y("Studio") < y("tools") && y("tools") < y("Remote alpha") && y("Remote alpha") < y("Remote beta") && y("Remote beta") < y("Quiet remote")) {
		t.Fatalf("sections out of order: This Mac %.1f Notes %.1f Local %.1f/%.1f QuietLocal %.1f Uncat %.1f Studio %.1f tools %.1f Remote %.1f/%.1f QuietRemote %.1f",
			y("This Mac"), y("Notes"), la, lb, y("Quiet local"), y("Uncategorized"),
			y("Studio"), y("tools"), y("Remote alpha"), y("Remote beta"), y("Quiet remote"))
	}
	rcAllShot(t, tt, "rc-all-computers")

	// Uncategorized opens on click, its chats are the ones with no project.
	u, ok := tt.Find("Uncategorized")
	if !ok {
		t.Fatalf("no Uncategorized header: %v", tt.Texts())
	}
	tt.ClickAt(u.X+u.W/2, u.Y+u.H/2)
	rcAllFrame(tt)
	if !tt.HasText("Loose local") {
		t.Fatalf("Uncategorized did not open: %v", tt.Texts())
	}
	u, _ = tt.Find("Uncategorized")
	tt.ClickAt(u.X+u.W/2, u.Y+u.H/2)
	rcAllFrame(tt)
	if tt.HasText("Loose local") {
		t.Fatal("Uncategorized did not fold back")
	}

	// A chat under Studio opens on Studio; All computers stays and the
	// sidebar keeps both computers.
	f, _ := tt.Find("Remote alpha")
	tt.ClickAt(f.X+f.W/2, f.Y+f.H/2)
	rcAllFrame(tt)
	if r.rc.sel != "studio" || k.current != "rt1" || !r.all.on {
		t.Fatalf("click on Remote alpha: sel=%q kid.current=%q all=%v", r.rc.sel, k.current, r.all.on)
	}
	if !tt.HasText("All computers") || !tt.HasText("Local alpha") || !tt.HasText("Quiet local") {
		t.Fatalf("All computers left after a chat was opened: %v", tt.Texts())
	}
	rcAllShot(t, tt, "rc-all-after-open")

	// A chat of this computer's opens here, still in All computers.
	f, ok = tt.Find("Local alpha")
	if !ok {
		t.Fatalf("All computers not kept after opening a Studio chat: %v", tt.Texts())
	}
	tt.ClickAt(f.X+f.W/2, f.Y+f.H/2)
	rcAllFrame(tt)
	if r.rc.sel != "" || r.current != "lt1" || !r.all.on {
		t.Fatalf("click on Local alpha: sel=%q current=%q all=%v", r.rc.sel, r.current, r.all.on)
	}
	if !tt.HasText("Pinned") && !tt.HasText("Quiet remote") {
		t.Fatalf("All computers left after opening a local chat: %v", tt.Texts())
	}

	// A computer's header folds its projects away.
	h, ok := tt.Find("Studio")
	if !ok {
		t.Fatalf("no Studio header: %v", tt.Texts())
	}
	tt.ClickAt(h.X+h.W/2, h.Y+h.H/2)
	rcAllFrame(tt)
	if tt.HasText("Remote alpha") || tt.HasText("tools") {
		t.Fatalf("Studio still open after folding: %v", tt.Texts())
	}
	if !tt.HasText("Local alpha") {
		t.Fatal("folding Studio hid this computer's chats")
	}
	h, _ = tt.Find("Studio")
	tt.ClickAt(h.X+h.W/2, h.Y+h.H/2)
	rcAllFrame(tt)
	if !tt.HasText("Remote alpha") {
		t.Fatal("Studio stayed folded")
	}

	// Pinned on both computers: one Pinned section above them, each row
	// opening on its own computer, the sidebar still All computers.
	slot := 1
	r.threads[0].SidebarPinSlot = &slot
	k.threads[0].SidebarPinSlot = &slot
	r.sbTouch()
	k.sbTouch()
	rcAllFrame(tt)
	pn, ok := tt.Find("Pinned")
	if !ok {
		t.Fatalf("no Pinned section: %v", tt.Texts())
	}
	macY := float32(1e9)
	for _, f := range tt.FindAll("This Mac") {
		if f.X < 120 && f.Y < macY {
			macY = f.Y
		}
	}
	if pn.Y > macY {
		t.Fatalf("Pinned %.1f is not above This Mac's header %.1f", pn.Y, macY)
	}
	// Each computer's pinned chat has a row in Pinned, above This Mac's
	// header. (The projects' rows below may be past the viewport: the
	// list is virtualized.)
	pinnedRow := func(s string) ui.Rect {
		t.Helper()
		for _, f := range rcAllSide(tt, s) {
			if f.Y < macY {
				return f
			}
		}
		t.Fatalf("no pinned row of %q above This Mac's header %.1f: %v", s, macY, tt.Texts())
		return ui.Rect{}
	}
	pinnedRow("Local alpha")
	top := pinnedRow("Remote alpha")
	rcAllShot(t, tt, "rc-all-computers-pinned")
	tt.ClickAt(top.X+top.W/2, top.Y+top.H/2)
	rcAllFrame(tt)
	if r.rc.sel != "studio" || k.current != "rt1" || !r.all.on {
		t.Fatalf("pinned row of Studio: sel=%q kid.current=%q all=%v", r.rc.sel, k.current, r.all.on)
	}
	if !tt.HasText("Pinned") || !tt.HasText("Quiet local") {
		t.Fatalf("All computers left after the pinned row: %v", tt.Texts())
	}
}
