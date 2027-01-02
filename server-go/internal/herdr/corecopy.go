package herdr

// What a program in a herdr-core terminal copies. A full-screen program
// takes the mouse, draws the selection itself and hands the text over with
// the terminal's clipboard sequence (OSC 52, `ESC ] 52 ; c ; base64 BEL`):
// that is how Claude Code copies over ssh and in a terminal on another
// computer. The screen is read as a picture, which has none of it, so the
// text was lost: "copied", and nothing on the clipboard
// (yetone/alma-releases#1145). The hold of a terminal view hears all the
// terminal puts out; its bytes are looked through here.

import (
	"bytes"
	"encoding/base64"
	"strings"
)

const copyOpen = "\x1b]52;"

// copyMax is the longest copy taken, in base64 bytes.
const copyMax = 1 << 20

// copyScan finds the copies in a terminal's output, in pieces as they come.
type copyScan struct {
	at   int // how much of copyOpen came
	in   bool
	esc  bool   // in one: an ESC came, its end if a backslash follows
	over bool   // in one longer than copyMax: dropped
	buf  []byte // in one: what came of it
}

// scan looks through b; got runs for each text copied.
func (s *copyScan) scan(b []byte, got func(text string)) {
	for i := 0; i < len(b); i++ {
		c := b[i]
		if !s.in {
			if s.at == 0 {
				j := bytes.IndexByte(b[i:], 0x1b)
				if j < 0 {
					return
				}
				i += j
				s.at = 1
				continue
			}
			switch {
			case c == copyOpen[s.at]:
				if s.at++; s.at == len(copyOpen) {
					*s = copyScan{in: true, buf: s.buf[:0]}
				}
			case c == 0x1b:
				s.at = 1
			default:
				s.at = 0
			}
			continue
		}
		switch {
		case s.esc && c != '\\': // cut off by another sequence
			*s = copyScan{at: 1, buf: s.buf[:0]}
			i--
		case s.esc, c == 0x07:
			if text := copiedText(string(s.buf)); text != "" && !s.over {
				got(text)
			}
			*s = copyScan{}
		case c == 0x1b:
			s.esc = true
		case c == 0x18, c == 0x1a: // cancelled
			*s = copyScan{}
		case len(s.buf) >= copyMax:
			s.over = true
		default:
			s.buf = append(s.buf, c)
		}
	}
}

// copiedText is the text of an OSC 52's `selections;base64`: "" for a
// question ("?", never answered: what is on the clipboard is not the
// program's to read), one for X11's primary selection alone, and one that
// clears the clipboard.
func copiedText(s string) string {
	to, data, ok := strings.Cut(s, ";")
	if !ok || to != "" && !strings.ContainsAny(to, "cs") {
		return ""
	}
	data = strings.TrimRight(strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == ' ' {
			return -1
		}
		return r
	}, data), "=")
	b, err := base64.RawStdEncoding.DecodeString(data)
	if err != nil {
		return ""
	}
	return strings.ToValidUTF8(string(b), "\uFFFD")
}

// copyHold is a hold that says what the terminal's program copies.
type copyHold interface{ OnCopy(func(text string)) }

// hearCopies has f told what h's program copies (nil: nobody).
func hearCopies(h ScreenHold, f func(text string)) {
	if c, ok := h.(copyHold); ok {
		c.OnCopy(f)
	}
}

// OnCopy has f told what the program copies from now on (nil: nobody).
func (h *CoreHold) OnCopy(f func(text string)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.copied = f
}
