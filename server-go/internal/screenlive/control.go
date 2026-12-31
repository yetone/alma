package screenlive

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"math"
	"runtime"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The phone's controls beyond the pointer and keys (screen-live.ts):
// windows, the clipboard, the keyboard focus, the lock screen, the
// scrollbar under the pointer and the cursor's shape.

const (
	windowsTimeout     = 8 * time.Second
	closeWindowTimeout = 5 * time.Second
	focusWindowTimeout = 5 * time.Second
	remoteFocusTimeout = 3 * time.Second
	sessionTimeout     = 3 * time.Second
	lockTimeout        = 5 * time.Second
	unlockTimeout      = 25 * time.Second
	scrollInfoTimeout  = 2 * time.Second
	clipboardPollWin   = 2500 * time.Millisecond
	cursorShapeEvery   = 100 * time.Millisecond
	cursorShapeTimeout = 1500 * time.Millisecond
	// cursorShapeMaxFailures: failed reads in a row (an older helper
	// without the command) before polling stops.
	cursorShapeMaxFailures = 5
	scrollSettle           = 120 * time.Millisecond
	scrollBusy             = 80 * time.Millisecond
	scrollIdle             = time.Second
)

var focusFollowupsAt = [3]time.Duration{120 * time.Millisecond, 400 * time.Millisecond, 900 * time.Millisecond}

// jsLen is a JS string's length (UTF-16 code units).
func jsLen(str string) int {
	n := 0
	for _, r := range str {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// roundOrNull is Math.round on a JSON value; anything not a number is NaN
// (null in JSON).
func roundOrNull(v any) any {
	f, ok := v.(float64)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	return jsRound(f)
}

// jsSame is === on JSON values.
func jsSame(a, b any) bool {
	switch x := a.(type) {
	case nil:
		return b == nil
	case float64:
		y, ok := b.(float64)
		return ok && x == y
	case string:
		y, ok := b.(string)
		return ok && x == y
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	case *jsonx.Object:
		y, ok := b.(*jsonx.Object)
		return ok && x == y
	}
	return false
}

// previousWindow (screen-previous-window.ts): the front window of an app
// other than the focused one's.
func previousWindow(rows []*jsonx.Object) *jsonx.Object {
	if len(rows) == 0 {
		return nil
	}
	front := rows[0]
	for _, r := range rows {
		if r.Val("focused") == true {
			front = r
			break
		}
	}
	for _, r := range rows {
		if !jsSame(r.Val("pid"), front.Val("pid")) && !jsSame(r.Val("id"), front.Val("id")) {
			return r
		}
	}
	return nil
}

// ---- windows ----

func windowRows(r any) []*jsonx.Object {
	o, _ := jsonx.AsObject(r)
	if o == nil {
		return nil
	}
	list, _ := o.Val("windows").([]any)
	out := make([]*jsonx.Object, 0, len(list))
	for _, w := range list {
		if row, ok := jsonx.AsObject(w); ok {
			out = append(out, row)
		}
	}
	return out
}

func (s *Session) screenWindows(own *OwnScreen, icons bool, thumbWidth int) ([]*jsonx.Object, error) {
	if own != nil && own.Windows != nil {
		return own.Windows(s.ctx, icons, thumbWidth)
	}
	r, err := s.call("", "screen_windows", obj("icons", icons, "thumb_width", thumbWidth), windowsTimeout)
	if err != nil {
		return nil, err
	}
	return windowRows(r), nil
}

func windowsHash(windows []any) string {
	sum := sha256.Sum256(jsonx.Marshal(windows))
	return base64.StdEncoding.EncodeToString(sum[:])
}

// listWindowsLocked is listWindows: the phone's window list (light: the
// dock's, no thumbnails; fresh: never "unchanged").
func (s *Session) listWindowsLocked(light, icons, fresh bool) {
	if (light && s.lightListing) || (!light && s.windowsListing) {
		return
	}
	if light {
		s.lightListing = true
	} else {
		s.windowsListing = true
	}
	reply := func(o *jsonx.Object) {
		if light {
			o.Set("light", true)
		}
		s.sendLocked(o)
	}
	done := func() {
		if light {
			s.lightListing = false
		} else {
			s.windowsListing = false
		}
	}
	if !s.windowsListable() {
		reply(obj("type", "windows", "windows", []any{}, "error", "Choosing a window is only available on macOS and Windows"))
		done()
		return
	}
	own := s.own
	startFocusSeq := s.focusSeq
	thumb := 0
	if !light {
		thumb = windowThumbWidth
	}
	go func() {
		rows, err := s.screenWindows(own, icons || !light, thumb)
		s.mu.Lock()
		defer s.mu.Unlock()
		defer done()
		if err != nil {
			reply(obj("type", "windows", "windows", []any{}, "error", errMessage(err)))
			return
		}
		windows := make([]any, 0, len(rows))
		for _, w := range rows {
			c := jsonx.NewObject()
			for _, k := range w.Keys() {
				c.Set(k, w.Val(k))
			}
			c.Set("width", roundOrNull(w.Val("width")))
			c.Set("height", roundOrNull(w.Val("height")))
			windows = append(windows, c)
		}
		switch {
		case light && s.opts.Bin && !fresh && s.focusSeq == startFocusSeq && !s.d.NoWindowsDedup:
			hash := windowsHash(windows)
			if hash == s.lastLightWindowsHash {
				s.sendLocked(obj("type", "windows", "light", true, "unchanged", true))
				return
			}
			s.lastLightWindowsHash = hash
		case !light || s.focusSeq != startFocusSeq:
			s.lastLightWindowsHash = ""
		case light && s.opts.Bin && fresh:
			s.lastLightWindowsHash = windowsHash(windows)
		}
		reply(obj("type", "windows", "windows", windows))
	}()
}

// focusAndBring brings wid to the front (without mu). false: another
// focus came after it, or the session ended.
func (s *Session) focusAndBring(wid int64) (bool, error) {
	s.mu.Lock()
	s.focusSeq++
	turn := s.focusSeq
	s.lastLightWindowsHash = ""
	own := s.own
	s.mu.Unlock()
	err := s.focusOne(own, wid)
	if err == nil && s.stillTurn(turn) && s.bringOntoPhone(wid) {
		// Moved onto the phone's display: raised again there, so macOS's
		// separate Spaces don't leave it behind that display's front window.
		if s.stillTurn(turn) {
			err = s.focusOne(own, wid)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Light window dedup cleared: the phone's optimistic reorder always
	// resolves to the truth.
	s.lastLightWindowsHash = ""
	if err != nil {
		return false, err
	}
	if s.closed || turn != s.focusSeq {
		return false, nil
	}
	s.followFocusLocked("key")
	return true, nil
}

// focusOne brings wid to the front, by the computer's own app or the helper.
func (s *Session) focusOne(own *OwnScreen, wid int64) error {
	if own != nil && own.FocusWindow != nil {
		return own.FocusWindow(s.ctx, wid)
	}
	_, err := s.call("input", "focus_window", obj("window_id", wid), focusWindowTimeout)
	return err
}

// stillTurn: focus turn is the latest, the session open (no lock held).
func (s *Session) stillTurn(turn int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closed && turn == s.focusSeq
}

func (s *Session) windowErrorLocked(err error) {
	if IsWindowClosed(err) {
		s.sendErrorLocked("The window was closed", false, "", false)
	} else {
		s.sendErrorLocked(errMessage(err), false, "", false)
	}
}

func (s *Session) focusWindowLocked(wid int64) {
	if !s.focusable() {
		return
	}
	go func() {
		active, err := s.focusAndBring(wid)
		s.mu.Lock()
		defer s.mu.Unlock()
		if err != nil {
			s.windowErrorLocked(err)
			return
		}
		if active && !s.closed {
			s.listWindowsLocked(true, false, false)
		}
	}()
}

// focusPreviousLocked: the window orb's lower half, back to the app the
// focus was in before.
func (s *Session) focusPreviousLocked() {
	if !s.windowsListable() {
		return
	}
	own := s.own
	go func() {
		rows, err := s.screenWindows(own, false, 0)
		if err == nil {
			prev := previousWindow(rows)
			if prev == nil {
				return
			}
			if wid, ok := intID(prev.Val("id")); ok {
				_, err = s.focusAndBring(wid)
			}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if err != nil {
			s.windowErrorLocked(err)
		}
		// What the orb shows: the two apps the other way round now.
		s.listWindowsLocked(true, false, false)
	}()
}

// closeWindowLocked: the x on a window in the phone's Control panel,
// closed as its own close button would. A window shown alone that goes is
// noticed by its capture.
func (s *Session) closeWindowLocked(wid int64) {
	s.lastLightWindowsHash = ""
	if s.windowCloseKind() == "" {
		return
	}
	own := s.own
	go func() {
		var err error
		if own != nil && own.CloseWindow != nil {
			err = own.CloseWindow(s.ctx, wid)
		} else {
			_, err = s.call("", "close_window", obj("window_id", wid), closeWindowTimeout)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if err != nil && !IsWindowClosed(err) {
			s.sendErrorLocked(errMessage(err), true, "", false)
		}
		s.lastLightWindowsHash = ""
	}()
}

// ---- the clipboard ----
// Text copied on the Mac while the phone watches goes to the phone; the
// phone's clipboard comes over on request (optionally pasted at once).
// Only changes after the socket opened travel.

func (s *Session) watchClipboardLocked() {
	if s.d.DryRun {
		return
	}
	s.clipPollLocked(true)
	s.timers = append(s.timers, s.everyLocked(clipboardEvery(), func() { s.clipPollLocked(false) }))
}

// clipboardEvery: Windows reads the clipboard through a slower process.
func clipboardEvery() time.Duration {
	if runtime.GOOS == "windows" {
		return clipboardPollWin
	}
	return clipboardPoll
}

func (s *Session) clipPollLocked(first bool) {
	if s.clipReading || s.closed {
		return
	}
	// Text typed from the phone through a transient paste is the phone's
	// own typing, not a copy to sync back; without the mark, wait it out.
	if !first && (s.d.ClipboardTransient() || s.now().Sub(s.lastTextAt) < clipboardQuiet) {
		return
	}
	s.clipReading = true
	last := s.lastClip
	go func() {
		text, files, looked, ok := s.lookClipboard(last)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.clipReading = false
		if !ok || s.closed {
			return
		}
		if s.clipFilesLocked(files, looked, first) {
			s.lastClip = &text
			return
		}
		if first {
			if s.lastClip == nil {
				s.lastClip = &text
			}
			return
		}
		if s.lastClip != nil && text == *s.lastClip {
			return
		}
		s.lastClip = &text
		if text != "" && jsLen(text) <= clipboardMaxChars {
			s.sendLocked(obj("type", "clipboard", "text", text))
		}
	}()
}

func (s *Session) acceptClipboardLocked(msg *jsonx.Object) {
	text, _ := msg.Val("text").(string)
	if text == "" || jsLen(text) > clipboardMaxChars {
		return
	}
	paste := msg.Val("paste") == true
	if s.d.DryRun {
		s.d.Logf("[screen-live] dry-run clipboard %s", jsonx.MarshalString(obj("chars", jsLen(text), "paste", paste)))
		return
	}
	s.lastClip = &text // not echoed back to the phone
	// In the input queue, so the paste below (and any key after it) waits
	// for the clipboard to hold the text.
	s.enqueueLocked(func() {
		if err := s.d.WriteClipboard(context.Background(), text); err != nil {
			s.mu.Lock()
			s.sendErrorLocked("Couldn't set the clipboard: "+errMessage(err), false, "", false)
			s.mu.Unlock()
		}
	})
	if paste {
		a := obj("kind", "key", "key", "cmd+v")
		setTarget(a, s.displayID, nil)
		s.remoteNowLocked(a)
	}
}

// ---- the keyboard focus ----
// The phone raises its keyboard when a click (or a key) lands in
// something that takes text, and puts it away when the focus leaves.

type focusState struct{ editable, secure bool }

func (s *Session) focusAvailable() bool { return s.macHelper() && !s.d.DryRun }

// checkFocusLocked asks where the focus is and tells the phone. after
// names what the phone just did ("click", "key"): then the answer goes out
// even unchanged, since clicking a field that already had the focus should
// still bring the keyboard up.
func (s *Session) checkFocusLocked(after string) {
	if s.closed || !s.focusAvailable() || s.locked || s.focusChecking {
		return
	}
	s.focusChecking = true
	landed := s.drainedLocked() // after the click itself has landed
	go func() {
		<-landed
		r, err := s.call("", "remote_focus", jsonx.NewObject(), remoteFocusTimeout)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.focusChecking = false
		if err != nil || s.closed {
			return // an older helper without remote_focus
		}
		o, _ := jsonx.AsObject(r)
		f := focusState{}
		if o != nil {
			f = focusState{editable: o.Val("editable") == true, secure: o.Val("secure") == true}
		}
		changed := s.lastFocus == nil || *s.lastFocus != f
		s.lastFocus = &f
		if changed || after != "" {
			m := obj("type", "focus", "editable", f.editable, "secure", f.secure)
			if after != "" {
				m.Set("after", after)
			}
			s.sendLocked(m)
		}
	}()
}

// followFocusLocked: apps move the focus a moment after the click, so it
// looks a few times.
func (s *Session) followFocusLocked(after string) {
	if !s.focusAvailable() {
		return
	}
	for i := range s.focusFollowups {
		s.focusFollowups[i].cancel()
		s.focusFollowups[i] = nil
	}
	for i, at := range focusFollowupsAt {
		s.afterLocked(at, &s.focusFollowups[i], func() { s.checkFocusLocked(after) })
	}
}

func (s *Session) watchFocusLocked() {
	if !s.focusAvailable() {
		return
	}
	s.timers = append(s.timers, s.everyLocked(focusPoll, func() {
		if s.now().Sub(s.lastInputAt) > focusPoll {
			s.checkFocusLocked("")
		}
	}))
}

// ---- workspaces (Linux: Hyprland, Sway) ----

// workspacePoll is WORKSPACE_POLL_MS: how often the shown monitor's
// workspaces are read (a keyboard shortcut on the desk switches them too).
const workspacePoll = 1500 * time.Millisecond

// checkWorkspacesLocked tells the phone the shown monitor's workspaces when
// they change (or always, force).
func (s *Session) checkWorkspacesLocked(force bool) {
	var list func(context.Context, *int64) ([]*jsonx.Object, error)
	if s.own != nil {
		list = s.own.Workspaces
	}
	if s.closed || list == nil || s.workspaceChecking {
		return
	}
	s.workspaceChecking = true
	var display *int64
	if s.displayID != nil {
		id := *s.displayID
		display = &id
	}
	go func() {
		next, err := list(s.ctx, display)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.workspaceChecking = false
		if s.closed || err != nil || next == nil {
			return
		}
		arr := make([]any, len(next))
		for i, w := range next {
			arr[i] = w
		}
		sig := jsonx.MarshalString(arr)
		if sig == s.lastWorkspaces && !force {
			return
		}
		s.lastWorkspaces = sig
		s.sendLocked(obj("type", "workspaces", "workspaces", arr))
	}()
}

func (s *Session) watchWorkspacesLocked() {
	if s.own == nil || s.own.Workspaces == nil {
		return
	}
	s.checkWorkspacesLocked(true)
	s.timers = append(s.timers, s.everyLocked(workspacePoll, func() { s.checkWorkspacesLocked(false) }))
}

// switchWorkspaceLocked shows a workspace, in turn with the input.
func (s *Session) switchWorkspaceLocked(id string) {
	if s.own == nil || s.own.SwitchWorkspace == nil {
		return
	}
	sw := s.own.SwitchWorkspace
	if s.d.DryRun {
		s.d.Logf("[screen-live] dry-run workspace %s", jsonx.MarshalString(obj("id", id)))
		return
	}
	s.enqueueLocked(func() {
		err := sw(s.ctx, id)
		s.mu.Lock()
		defer s.mu.Unlock()
		if err != nil {
			s.sendErrorLocked("Couldn't switch workspace: "+errMessage(err), true, "", false)
			return
		}
		s.checkWorkspacesLocked(false)
	})
}

// ---- the lock screen ----

func (s *Session) watchLockLocked() {
	if (s.ownGrabs && s.winLock() == nil) || (!s.ownGrabs && !s.helper) {
		return
	}
	s.checkLockLocked(true)
	s.timers = append(s.timers, s.everyLocked(lockPoll, func() { s.checkLockLocked(false) }))
}

// checkLockLocked polls session_state, one at a time: the polls share the
// helper with the captures, and a pile of them only makes each later.
func (s *Session) checkLockLocked(wake bool) {
	win := s.winLock()
	if s.closed || (s.ownGrabs && win == nil) || (!s.ownGrabs && !s.helper) || s.lockChecking {
		return
	}
	s.lockChecking = true
	args := jsonx.NewObject()
	if wake {
		args.Set("wake", true)
	}
	go func() {
		var now bool
		var err error
		if win != nil {
			var locked, service bool
			locked, service, err = win.SessionState(s.ctx)
			// No service: never "locked" here, the shots say it.
			now = service && locked
		} else {
			var r any
			r, err = s.call("session", "session_state", args, sessionTimeout)
			now = lockedIn(r)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.lockChecking = false
		if err != nil || s.closed {
			return // an older helper without session_state (an older app without /screen/state): never "locked"
		}
		changed := now != s.locked
		clearedAtComputer := win != nil && now && s.lockedAtComputer != ""
		if !changed && !clearedAtComputer {
			return
		}
		s.locked = now
		if clearedAtComputer {
			s.lockedAtComputer = ""
		}
		if changed {
			s.lastSentData = ""
			state := "unlocked"
			if now {
				state = "locked"
			}
			s.d.Logf("[screen-live] session %s", state)
		}
		if win != nil {
			// The phone typed the password itself (its keyboard on the
			// lock screen, not the unlock card): it unlocked it.
			if changed && !now && s.now().Sub(s.lastInputAt) < 10*time.Second {
				s.unlockedByPhone = true
			}
			if now {
				s.notOursToRelockLocked()
			}
			s.sendStatusLocked(nil)
			return
		}
		if now {
			// Locked again (by hand, or the Mac's own timeout): a later
			// unlock at the desk is not ours to undo when the phone leaves.
			s.notOursToRelockLocked()
			if !wake {
				go func() {
					_, _ = s.d.Helper.Call(context.Background(), "session", "session_state", obj("wake", true), sessionTimeout)
				}()
			}
		}
		s.lockFlippedLocked()
	}()
}

// lockFlippedLocked: the picture starts over for the lock screen, or for
// what it hid.
func (s *Session) lockFlippedLocked() {
	// The bridge's display capture goes dark behind the lock screen and
	// comes back after it: start again so the video uses whichever source
	// sees the screen now.
	if !s.ownGrabs && s.rtc != nil && s.locked == s.rtcNative {
		s.stopRtcLocked("closed", nil)
	}
	s.sendStatusLocked(nil)
	s.pump.cancel()
	s.pump = nil
	s.scheduleLocked(0)
}

func (s *Session) unlockLocked(password string) {
	result := func(ok bool, outcome any, errText string) {
		m := obj("type", "unlock_result", "ok", ok)
		if outcome != nil {
			m.Set("outcome", outcome)
		}
		if errText != "" {
			m.Set("error", errText)
		}
		s.sendLocked(m)
	}
	if s.unlocking {
		return
	}
	if s.d.DryRun {
		s.d.Logf("[screen-live] dry-run unlock %s", jsonx.MarshalString(obj("chars", jsLen(password))))
		result(false, "error", "Input is in dry-run mode")
		return
	}
	win := s.winLock()
	// A Linux lock screen can't be seen, but it takes keys: the password
	// is typed into it as the phone's keyboard would, then Return, and the
	// picture coming back says it took.
	typeIn := s.ownGrabs && win == nil && s.linuxOwn() && s.own != nil
	if (s.ownGrabs && win == nil && !typeIn) || (!s.ownGrabs && !s.helper) {
		result(false, "error", "Unlocking is only available on macOS and Windows")
		return
	}
	if wait := s.unlockPausedUntil.Sub(s.now()); wait > 0 {
		result(false, "error", fmt.Sprintf("Too many wrong passwords. Try again in %ds", int(math.Ceil(float64(wait.Milliseconds())/1000))))
		return
	}
	s.unlocking = true
	go func() {
		var outcome any
		var err error
		if win != nil {
			var out string
			out, err = win.Unlock(context.Background(), password)
			outcome = out
		} else if typeIn {
			outcome = s.typeUnlock(password)
		} else {
			var r any
			r, err = s.d.Helper.Call(context.Background(), "unlock", "unlock_screen", obj("password", password), unlockTimeout)
			if o, _ := jsonx.AsObject(r); o != nil {
				outcome = o.Val("outcome")
			}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.unlocking = false
		if err != nil {
			result(false, "error", errMessage(err))
			s.checkLockLocked(false)
			return
		}
		unlockedNow := false
		switch outcome {
		case "unlocked":
			s.unlockFailures = 0
			s.unlockedByPhone = true
			unlockedNow = true
		case "not_locked":
			s.unlockFailures = 0
			unlockedNow = true
		case "still_locked":
			s.unlockFailures++
			if s.unlockFailures >= unlockMaxFailures {
				s.unlockFailures = 0
				s.unlockPausedUntil = s.now().Add(unlockCooldown)
			}
		}
		result(outcome != "still_locked", outcome, "")
		if unlockedNow && s.locked && !s.closed {
			s.locked = false
			s.lockedAtComputer = ""
			s.lastSentData = ""
			s.d.Logf("[screen-live] session unlocked")
			s.lockFlippedLocked()
		}
		if !unlockedNow {
			s.checkLockLocked(false)
		}
	}()
}

// linuxUnlockWait is LINUX_UNLOCK_WAIT_MS: how long a password typed into
// a Linux lock screen gets to bring the picture back.
const linuxUnlockWait = 8 * time.Second

// typeUnlock types the password into a Linux lock screen and waits for the
// picture to come back (the pump clears lockedAtComputer).
func (s *Session) typeUnlock(password string) string {
	s.mu.Lock()
	if s.lockedAtComputer == "" {
		s.mu.Unlock()
		return "not_locked"
	}
	in := func(kv ...any) *jsonx.Object {
		a := obj(kv...)
		if s.displayID != nil {
			a.Set("display_id", *s.displayID)
		}
		return a
	}
	s.remoteNowLocked(in("kind", "text", "text", password))
	s.remoteNowLocked(in("kind", "key", "key", "return"))
	typed := s.drainedLocked()
	s.mu.Unlock()
	<-typed
	until := s.now().Add(linuxUnlockWait)
	for {
		s.mu.Lock()
		cleared, closed := s.lockedAtComputer == "", s.closed
		s.mu.Unlock()
		if cleared {
			return "unlocked"
		}
		if closed || !s.now().Before(until) {
			return "still_locked"
		}
		tick := make(chan struct{})
		s.d.AfterFunc(250*time.Millisecond, func() { close(tick) })
		<-tick
	}
}

func (s *Session) lockLocked() {
	win := s.winLock()
	if s.d.DryRun || (win == nil || win.Lock == nil) && (s.ownGrabs || !s.helper) {
		return
	}
	s.notOursToRelockLocked()
	go func() {
		var err error
		if win != nil && win.Lock != nil {
			err = win.Lock(context.Background())
		} else {
			_, err = s.d.Helper.Call(context.Background(), "unlock", "lock_screen", jsonx.NewObject(), lockTimeout)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if err != nil {
			s.sendErrorLocked(errMessage(err), false, "", false)
			return
		}
		s.checkLockLocked(false)
	}()
}

// ---- the scrollbar under the phone's pointer (ScrollInfoWatch) ----
// One read at a time; a reason to read while one is out runs another
// after it. An older helper that doesn't know the request stops the
// watch: the phone keeps its strip.

type scrollWatch struct {
	running, reading, again, dead bool
	shown                         *ScrollInfo
	timer                         *timer
	due                           time.Time
	idle                          *timer
	lastReadAt                    time.Time
}

func (s *Session) scrollStartLocked() {
	w := &s.scroll
	if w.running || w.dead {
		return
	}
	w.running = true
	w.shown = nil
	w.idle = s.everyLocked(scrollIdle, s.scrollKickLocked)
	s.scrollAtLocked(0)
}

func (s *Session) scrollStopLocked() {
	w := &s.scroll
	if !w.running {
		return
	}
	w.running = false
	w.timer.cancel()
	w.timer = nil
	w.idle.cancel()
	w.idle = nil
	// The phone forgets it too: back on, it starts from nothing.
	if w.shown != nil {
		s.sendLocked(ScrollInfoMessage(nil))
	}
	w.shown = nil
}

// scrollMovedLocked: the pointer moved, read once it rests.
func (s *Session) scrollMovedLocked() {
	w := &s.scroll
	if !w.running {
		return
	}
	w.timer.cancel()
	w.timer = nil
	s.scrollAtLocked(scrollSettle)
}

// scrollScrolledLocked: it scrolled, read now and then while it goes on,
// and once after.
func (s *Session) scrollScrolledLocked() {
	w := &s.scroll
	if !w.running {
		return
	}
	wait := w.lastReadAt.Add(scrollBusy).Sub(s.now())
	if wait < 0 {
		wait = 0
	}
	s.scrollAtLocked(wait)
}

// scrollNoteLocked: what a scroll_to left it at, straight from the helper.
func (s *Session) scrollNoteLocked(raw any) {
	if !s.scroll.running {
		return
	}
	if info := ParseScrollInfo(raw); info != nil {
		s.scrollShowLocked(info)
	}
	s.scrollScrolledLocked()
}

func (s *Session) scrollAtLocked(d time.Duration) {
	w := &s.scroll
	due := s.now().Add(d)
	if w.timer != nil && !due.Before(w.due) {
		return
	}
	w.timer.cancel()
	w.due = due
	s.afterLocked(d, &w.timer, s.scrollKickLocked)
}

func (s *Session) scrollKickLocked() {
	w := &s.scroll
	if !w.running || w.dead {
		return
	}
	if w.reading {
		w.again = true
		return
	}
	w.reading = true
	w.lastReadAt = s.now()
	if s.locked || !s.macHelper() {
		s.scrollReadLocked(nil, nil)
		return
	}
	args := obj("x", s.pointerAt[0], "y", s.pointerAt[1])
	var displayID, win *int64
	if s.windowID != nil {
		win = s.windowID
		if s.window != nil {
			d := s.window.DisplayID
			displayID = &d
		}
	} else {
		displayID = s.displayID
	}
	setTarget(args, displayID, win)
	go func() {
		r, err := s.call("aside", "remote_scroll_info", args, scrollInfoTimeout)
		var raw any
		if o, ok := jsonx.AsObject(r); ok {
			raw = o.Val("scroll")
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.closed {
			return
		}
		s.scrollReadLocked(ParseScrollInfo(raw), err)
	}()
}

func (s *Session) scrollReadLocked(info *ScrollInfo, err error) {
	w := &s.scroll
	if err != nil {
		// An older helper: it never will. Anything else (a reset
		// connection, a window that closed) is the next read's to see.
		if strings.Contains(err.Error(), "unknown cmd") {
			w.dead = true
			s.scrollStopLocked()
		}
	} else if w.running {
		s.scrollShowLocked(info)
	}
	w.reading = false
	if w.again {
		w.again = false
		s.scrollKickLocked()
	}
}

func (s *Session) scrollShowLocked(info *ScrollInfo) {
	w := &s.scroll
	if SameScrollInfo(w.shown, info) {
		return
	}
	w.shown = info
	s.sendLocked(ScrollInfoMessage(info))
}

// ---- the Mac's cursor shape ----
// The pointer the phone draws in mouse mode takes the shape the Mac's
// cursor has now (an I-beam over text, a hand over a link), read by the
// helper and sent only when it changes. One poll serves every socket.

func (s *Session) watchCursorShapeLocked(on bool) {
	if !s.d.HelperAvailable() {
		return
	}
	if !on {
		s.hub.watchCursorShape(s.id, nil)
		return
	}
	if first := s.hub.watchCursorShape(s.id, func(shape *jsonx.Object) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.sendLocked(shape)
	}); first != nil {
		s.sendLocked(first)
	}
}

// watchCursorShape adds (deliver set) or drops a watcher; the shape known
// already comes back for a new one to send itself.
func (h *Hub) watchCursorShape(who int, deliver func(*jsonx.Object)) *jsonx.Object {
	h.mu.Lock()
	defer h.mu.Unlock()
	var first *jsonx.Object
	if deliver != nil {
		_, had := h.shapeWatchers[who]
		h.shapeWatchers[who] = deliver
		if !had {
			first = h.shape
		}
	} else {
		delete(h.shapeWatchers, who)
	}
	if len(h.shapeWatchers) > 0 && h.shapeTimer == nil {
		h.shapeFailures = 0
		h.shapeTimer = h.everyLocked(cursorShapeEvery, h.readCursorShapeLocked)
		h.readCursorShapeLocked()
	} else if len(h.shapeWatchers) == 0 && h.shapeTimer != nil {
		h.shapeTimer.cancel()
		h.shapeTimer = nil
	}
	return first
}

// everyLocked is the hub's setInterval: f runs with h.mu held.
func (h *Hub) everyLocked(dur time.Duration, f func()) *timer {
	iv := &timer{}
	var cur *timer
	stopped := false
	var arm func()
	arm = func() {
		c := &timer{}
		cur = c
		c.stop = h.d.AfterFunc(dur, func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			if stopped || cur != c {
				return
			}
			arm()
			f()
		})
	}
	iv.stop = func() bool {
		stopped = true
		return cur.stop()
	}
	arm()
	return iv
}

func (h *Hub) readCursorShapeLocked() {
	if h.shapeReading || h.d.Helper == nil {
		return
	}
	h.shapeReading = true
	args := jsonx.NewObject()
	if h.shape != nil {
		args.Set("known", h.shape.Val("id"))
	}
	go func() {
		r, err := h.d.Helper.Call(context.Background(), "", "remote_cursor_shape", args, cursorShapeTimeout)
		h.mu.Lock()
		h.shapeReading = false
		o, _ := jsonx.AsObject(r)
		id := ""
		if o != nil {
			id, _ = o.Val("id").(string)
		}
		if err != nil || o == nil || !jsonx.Truthy(o.Val("ok")) || id == "" {
			h.shapeFailures++
			if h.shapeFailures >= cursorShapeMaxFailures && h.shapeTimer != nil {
				h.shapeTimer.cancel()
				h.shapeTimer = nil
			}
			h.mu.Unlock()
			return
		}
		h.shapeFailures = 0
		png, _ := o.Val("png").(string)
		if (h.shape != nil && id == h.shape.Val("id")) || png == "" {
			h.mu.Unlock()
			return
		}
		scale := num(o.Val("scale"))
		if scale == 0 {
			scale = 1
		}
		h.shape = obj("type", "cursor", "id", id, "png", png,
			"width", num(o.Val("width")), "height", num(o.Val("height")),
			"hot_x", num(o.Val("hot_x")), "hot_y", num(o.Val("hot_y")),
			// Accessibility's pointer size: the phone draws it as big as the Mac does.
			"scale", scale)
		shape := h.shape
		delivers := make([]func(*jsonx.Object), 0, len(h.shapeWatchers))
		for _, d := range h.shapeWatchers {
			delivers = append(delivers, d)
		}
		h.mu.Unlock()
		for _, d := range delivers {
			d(shape)
		}
	}()
}
