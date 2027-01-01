package herdr

import (
	"bytes"
	"encoding/base64"
	"unicode/utf8"
)

// The hold sees live PTY bytes that pane.read's rendered rows cannot
// carry. Only accept UTF-8 clipboard writes, never queries or clears.
const maxClipboard = 64 << 10

type osc52 struct {
	drawn bool
	match int
	data  []byte
	esc   bool
	write func(string)
}

// feed runs under the hold lock. Both the attach redraw boundary and
// escape sequences can straddle arbitrary core frames.
func (o *osc52) feed(p []byte) {
	const prefix = "]52;"
	for _, b := range p {
		if !o.drawn {
			if o.match == len(paintEnd) {
				o.drawn = b == 'h' || b == 'l'
			} else if b == paintEnd[o.match] {
				o.match++
				continue
			}
			o.match = 0
			if b == '\x1b' {
				o.match = 1
			}
			continue
		}
		if o.write == nil {
			return
		}
		if o.esc {
			if b == '\\' {
				o.finish()
			} // ST
			o.data, o.esc = nil, false
			if b == ']' {
				o.data = append(o.data, b)
				continue
			}
		}
		switch {
		case b == '\x1b':
			o.esc = true
		case len(o.data) == 0:
			continue
		case b == '\a':
			o.finish()
			o.data = nil
		case len(o.data) < len(prefix) && b != prefix[len(o.data)]:
			o.data = nil
		case b < ' ' || len(o.data) >= len(prefix)+2+base64.StdEncoding.EncodedLen(maxClipboard):
			o.data = nil
		default:
			o.data = append(o.data, b)
		}
	}
}

func (o *osc52) finish() {
	data, ok := bytes.CutPrefix(o.data, []byte("]52;c;"))
	if !ok {
		data, ok = bytes.CutPrefix(o.data, []byte("]52;;"))
	}
	if !ok || len(data) == 0 {
		return
	}
	n, err := base64.StdEncoding.Strict().Decode(data, data)
	if err == nil && n > 0 && n <= maxClipboard && utf8.Valid(data[:n]) && bytes.IndexByte(data[:n], 0) < 0 {
		o.write(string(data[:n]))
	}
}

// A parked hold outlives its viewer. Never carry an unfinished write or
// the previous viewer's socket across a focus or ownership change.
func (h *CoreHold) setClipboard(write func(string)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.clipboard.write = write
	h.clipboard.esc, h.clipboard.data = false, nil
}
