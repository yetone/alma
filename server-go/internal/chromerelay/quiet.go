package chromerelay

// What keeps an agent's work out of the user's way that the extension can't
// do alone: it isn't told when an agent's turn ends, and it can't put
// another app in front of the browser.

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// firstDone is the first version that hears session.done.
const firstDone = "2.1.2"

// Done says an agent's turn is over (session: a chat's id, "herdr:<pane>"),
// so the extension lets the agent's tabs go, and Chrome takes its debugging
// bar down, without waiting for the clock a pause between two calls has. A
// session that used no browser since is no news to it.
func (h *Hub) Done(session string) {
	h.mu.Lock()
	worked := h.worked[session]
	delete(h.worked, session)
	hears := worked && h.cur != nil && h.cur.version != "" && !older(h.cur.version, firstDone)
	h.mu.Unlock()
	if !hears {
		return
	}
	p := jsonx.NewObject()
	p.Set("session", session)
	go func() { _, _ = h.Request("session.done", p) }()
}

// workedLocked notes the agent a request is from (h.mu held).
func (h *Hub) workedLocked(method string, params *jsonx.Object) {
	if s, _ := params.Val("session").(string); s != "" && method != "session.done" {
		h.worked[s] = true
	}
}

// giveBackFront puts the app the user was in in front again, after a page
// opened a window of the browser's over it.
func (h *Hub) giveBackFront() {
	h.mu.Lock()
	busy := h.givingBack
	h.givingBack = true
	h.mu.Unlock()
	if busy {
		return
	}
	defer func() {
		h.mu.Lock()
		h.givingBack = false
		h.mu.Unlock()
	}()
	if err := h.cfg.GiveBackFront(); err != nil {
		h.cfg.Logf("[ChromeRelay] giving the front back: %v", err)
	}
}

// chromiums are the browsers the extension runs in, by bundle id: each
// starts with one of these (Chrome's Beta and Canary add to Chrome's).
var chromiums = []string{
	"com.google.Chrome", "com.google.chrome.for.testing", "org.chromium.Chromium", "com.microsoft.edgemac", "com.brave.Browser",
	"com.vivaldi.Vivaldi", "com.operasoftware.Opera", "company.thebrowser.", "ai.perplexity.comet",
}

// frontScript puts the app whose window is next behind the browser's in
// front. macOS has the windows in their order; asking it for them, and for
// an app to come up, takes no permission of the user's. The list of bundle
// ids is its argument: with any other app in front it does nothing.
const frontScript = `function run(argv) {
  ObjC.import('AppKit');
  ObjC.import('CoreGraphics');
  const front = $.NSWorkspace.sharedWorkspace.frontmostApplication;
  const id = ObjC.unwrap(front.bundleIdentifier) || '';
  if (!argv.some((b) => id.startsWith(b))) return 'not a browser';
  const all = ObjC.deepUnwrap(ObjC.castRefToObject($.CGWindowListCopyWindowInfo(1 | 16, 0))) || [];
  const next = all.find((w) => w.kCGWindowLayer === 0 && w.kCGWindowOwnerPID !== front.processIdentifier && w.kCGWindowAlpha !== 0);
  if (!next) return 'nothing behind';
  const app = $.NSRunningApplication.runningApplicationWithProcessIdentifier(next.kCGWindowOwnerPID);
  return String(app.activateWithOptions(0));
}`

func giveBackFront() error {
	// elsewhere a page's window doesn't come over another app's
	if runtime.GOOS != "darwin" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/osascript", append([]string{"-l", "JavaScript", "-"}, chromiums...)...)
	cmd.Stdin = strings.NewReader(frontScript)
	return cmd.Run()
}
