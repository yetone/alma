package app

// What a program in a terminal copies by itself. A full-screen one that
// takes the mouse (Claude Code, tmux, vim) draws the selection and hands
// the text to the terminal with its clipboard sequence (OSC 52); over ssh
// and on another computer that is the only way it can reach the clipboard
// here. Alma dropped it: the program said "copied", and paste gave what was
// there before (yetone/alma-releases#1145).

import (
	"encoding/base64"
	"strings"
	"time"

	mygo "github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
)

// termCopyFresh is how long after the user's last key or click in a
// terminal its program may put text on the clipboard: what it copies later
// is not of their doing, and stays off it.
const termCopyFresh = 10 * time.Second

// termClipboard is the clipboard; tests put their own.
var termClipboard = func(text string) error { return mygo.Clipboard.Write(transfer.TextData(text)) }

// termCopied takes what the program of a terminal last used at used copied.
func termCopied(text string, used time.Time) {
	if text != "" && !used.IsZero() && time.Since(used) < termCopyFresh {
		_ = termClipboard(text)
	}
}

// vtOSC52 is the text an OSC 52 copies ("52;c;base64"): "" when s is
// another sequence, asks what is on the clipboard ("?", never answered), or
// names X11's primary selection alone.
func vtOSC52(s string) string {
	s, ok := strings.CutPrefix(s, "52;")
	if !ok {
		return ""
	}
	to, data, ok := strings.Cut(s, ";")
	if !ok || to != "" && !strings.ContainsAny(to, "cs") {
		return ""
	}
	b, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(data, "="))
	if err != nil {
		return ""
	}
	return strings.ToValidUTF8(string(b), "\uFFFD")
}
