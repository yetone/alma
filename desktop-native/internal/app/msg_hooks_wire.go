package app

import "github.com/yetone/alma/desktop-native/internal/api"

// Wires the message area's optional hooks to the secondary windows:
// image clicks open the Lightbox window (gw_lightbox.go), as Electron's
// openImageInLightbox; the Strudel card's Play opens Live Coding with its
// code (gwlive_window.go); the sidebar counts each thread's waiting
// approvals and questions. msgOpenSnippet stays nil: the selection
// toolbar's text snippet dialog is msgChromeSnippetDialog, while
// pjOpenSnippetDialog snapshots whole turns.
func init() {
	msgOpenLightboxWindow = func(a *App, imgs []api.GwImage, index int, annotate bool) bool {
		if a.win == nil {
			return false // headless: the in-window lightbox
		}
		// The regular chat preview must stay in the main window. Opening a
		// secondary native window is asynchronous, and a window that is being
		// restored, closing, or unavailable can otherwise consume the click
		// without showing anything. The in-window lightbox is immediate and
		// still supports zoom, paging, copy, and save. Annotation keeps using
		// the dedicated window because it needs the drawing editor.
		if !annotate {
			return false
		}
		a.gwOpenLightboxAnnotate(imgs, index)
		return true
	}
	msgLiveCodingOpen = func(a *App, code string, play bool) {
		a.gwlOpenLiveCoding(code)
	}
	// The sidebar's waiting badge: the pending approvals and questions of
	// the thread, from the same watcher the approval cards use
	// (usePendingToolApprovalsByThread / usePendingUserQuestionsByThread).
	sbWaitingCounts = func(a *App, threadID string) (approvals, questions int) {
		s := a.msgPending()
		for _, r := range s.approvals {
			if r.ThreadID == threadID {
				approvals++
			}
		}
		for _, q := range s.questions {
			if q.ThreadID == threadID {
				questions++
			}
		}
		return approvals, questions
	}
}
