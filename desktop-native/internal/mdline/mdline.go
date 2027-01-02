// Package mdline makes one line of plain words out of Markdown, for the
// places that have room for a line and draw no Markdown: an inbox row, a
// notification.
//
// The same rules are in electron/plain-line.ts and, for the desktop app,
// desktop-native/internal/mdline; shared/lib/plainLine.cases.json holds all
// three to them.
package mdline

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// most is how many characters are looked at: a line has room for about 110.
const most = 2000

// Opening is how a text begins: its first paragraph that says anything.
func Opening(md string) string { return line(md, false, false) }

// All is the whole text in a line.
func All(md string) string { return line(md, true, false) }

// line is the text in a line, up to the first paragraph's end or all of it.
// cut: it was cut off before it came here.
func line(md string, all, cut bool) string {
	n := 0
	for i := range md {
		if n++; n > most {
			md, cut = md[:i], true
			break
		}
	}
	out := ""
	say := func(s string, item bool) {
		if s = flat(s); s == "" {
			return
		}
		last, _ := utf8.DecodeLastRuneInString(out)
		switch {
		case out == "":
		case strings.ContainsRune("，、；：。！？", last): // has its own room
		case item && !strings.ContainsRune(",;:.!?…", last):
			out += " · "
		default:
			out += " "
		}
		out += s
	}
	var block []string
	item := false
	flush := func() {
		say(inline([]rune(strings.Join(block, " ")), cut), item)
		block, item = nil, false
	}
	fence := ""
	for l := range strings.Lines(md) {
		l = strings.TrimSpace(l)
		if fence != "" {
			if strings.HasPrefix(l, fence) && strings.Trim(l, fence[:1]) == "" {
				fence = ""
			} else {
				say(l, false)
			}
			continue
		}
		for strings.HasPrefix(l, ">") {
			l = strings.TrimSpace(l[1:])
		}
		if l == "" {
			if flush(); out != "" && !all {
				return out
			}
			continue
		}
		if f := fenceOf(l); f != "" {
			flush()
			fence = f
			continue
		}
		if ruler(l) {
			flush()
			continue
		}
		switch rest, kind := lead(l); kind {
		case heading:
			flush()
			block = append(block, rest)
			flush()
			continue
		case bullet:
			flush()
			l, item = rest, true
		case number:
			flush()
		case row:
			flush()
			l = rest
		}
		block = append(block, l)
	}
	if flush(); out == "" {
		return flat(md) // nothing but marks: better than no words at all
	}
	return out
}

func flat(s string) string { return strings.Join(strings.Fields(s), " ") }

// fenceOf is the marks that open a block of code, which also close it.
func fenceOf(l string) string {
	for _, c := range []string{"`", "~"} {
		if rest := strings.TrimLeft(l, c); len(l)-len(rest) >= 3 && !strings.Contains(rest, "`") {
			return l[:len(l)-len(rest)]
		}
	}
	return ""
}

// ruler is a line of marks alone: a rule, the line under a heading, the one
// between a table's head and its rows.
func ruler(l string) bool {
	s := strings.ReplaceAll(l, " ", "")
	if strings.Contains(s, "|") && strings.Contains(s, "-") && strings.Trim(s, "|:-") == "" {
		return true
	}
	return len(s) >= 3 && strings.ContainsRune("-*_=", rune(s[0])) && strings.Trim(s, s[:1]) == ""
}

const (
	heading = iota + 1
	bullet
	number
	row
)

// lead is what kind of line it is, and the line without the marks that say so.
func lead(l string) (rest string, kind int) {
	if s := strings.TrimLeft(l, "#"); len(l)-len(s) <= 6 && s != l && (s == "" || s[0] == ' ') {
		return strings.TrimSpace(s), heading
	}
	if len(l) > 1 && strings.Contains("-*+", l[:1]) && (l[1] == ' ' || l[1] == '\t') {
		s := strings.TrimSpace(l[1:])
		for _, box := range []string{"[ ] ", "[x] ", "[X] "} {
			s = strings.TrimPrefix(s, box)
		}
		return strings.TrimSpace(s), bullet
	}
	if s := strings.TrimLeft(l, "0123456789"); s != l && len(l)-len(s) <= 3 && len(s) > 1 && strings.Contains(".)", s[:1]) && s[1] == ' ' {
		return l, number
	}
	if len(l) > 2 && l[0] == '|' && l[len(l)-1] == '|' {
		var cells []string
		for c := range strings.SplitSeq(l[1:len(l)-1], "|") {
			if c = strings.TrimSpace(c); c != "" {
				cells = append(cells, c)
			}
		}
		return strings.Join(cells, " · "), row
	}
	return l, 0
}

// piece is words, or a run of marks that may be emphasis.
type piece struct {
	text        string
	mark        rune
	n           int
	open, close bool
}

// inline takes the marks out of a block's words: emphasis, code, links. What
// is in code stays as it is, and so does a mark that is none (a * b, a_b).
// cut: the text was cut off, so what it never closed was open.
func inline(s []rune, cut bool) string {
	var ps []piece
	text := func(t string) { ps = append(ps, piece{text: t}) }
	for i := 0; i < len(s); {
		switch c := s[i]; {
		case c == '\\' && i+1 < len(s) && s[i+1] < 0x80 && (unicode.IsPunct(s[i+1]) || unicode.IsSymbol(s[i+1])):
			text(string(s[i+1]))
			i += 2
		case c == '`':
			n := run(s, i)
			end := i + n
			for end < len(s) && (s[end] != '`' || run(s, end) != n) {
				if s[end] == '`' {
					end += run(s, end)
				} else {
					end++
				}
			}
			if end < len(s) {
				text(strings.TrimSpace(string(s[i+n : end])))
				i = end + n
				continue
			}
			if !cut {
				text(string(s[i : i+n]))
			}
			i += n
		case c == '[' || c == '!' && i+1 < len(s) && s[i+1] == '[':
			at := i
			if c == '!' {
				at++
			}
			mid := closing(s, at, '[', ']')
			if mid < 0 || mid+1 >= len(s) || s[mid+1] != '(' {
				text(string(s[i : at+1]))
				i = at + 1
				continue
			}
			end := closing(s, mid+1, '(', ')')
			if end < 0 {
				if !cut {
					text(string(s[i : at+1]))
					i = at + 1
					continue
				}
				end = len(s) - 1
			}
			text(inline(s[at+1:mid], false))
			i = end + 1
		case c == '<':
			end := i + 1
			for end < len(s) && s[end] != '>' && !unicode.IsSpace(s[end]) {
				end++
			}
			in := ""
			if end < len(s) {
				in = string(s[i+1 : end])
			}
			switch {
			case strings.HasPrefix(in, "http://") || strings.HasPrefix(in, "https://"):
				text(in)
				i = end + 1
			case s[min(end, len(s)-1)] == '>' && (in == "br" || in == "br/"):
				text(" ")
				i = end + 1
			default:
				text("<")
				i++
			}
		case c == '*' || c == '_' || c == '~':
			n := run(s, i)
			var before, after rune = ' ', ' '
			if i > 0 {
				before = s[i-1]
			}
			if i+n < len(s) {
				after = s[i+n]
			}
			p := piece{mark: c, n: n, open: !unicode.IsSpace(after), close: !unicode.IsSpace(before)}
			if c == '_' {
				p.open, p.close = p.open && !inWord(before), p.close && !inWord(after)
			}
			if c == '~' && n != 2 {
				p.open, p.close = false, false
			}
			ps = append(ps, p)
			i += n
		default:
			j := i + 1
			for j < len(s) && !strings.ContainsRune("\\`[!<*_~", s[j]) {
				j++
			}
			text(string(s[i:j]))
			i = j
		}
	}
	// A closing run takes the nearest open one of its kind, and what was open
	// between the two was no emphasis.
	var opens []int
	for i := range ps {
		p := &ps[i]
		if p.mark == 0 {
			continue
		}
		for j := len(opens) - 1; p.close && p.n > 0 && j >= 0; {
			o := &ps[opens[j]]
			if o.mark != p.mark {
				j--
				continue
			}
			n := 1
			if o.n > 1 && p.n > 1 {
				n = 2
			}
			o.n, p.n = o.n-n, p.n-n
			opens = opens[:j+1]
			if o.n == 0 {
				opens = opens[:j]
				j--
			}
		}
		if p.open && p.n > 0 {
			opens = append(opens, i)
		}
	}
	if cut {
		for _, i := range opens {
			if ps[i].n > 1 {
				ps[i].n = 0
			}
		}
	}
	var out strings.Builder
	for _, p := range ps {
		out.WriteString(p.text)
		for range p.n {
			out.WriteRune(p.mark)
		}
	}
	return out.String()
}

// run is how many of the same mark stand from i on.
func run(s []rune, i int) int {
	n := 1
	for i+n < len(s) && s[i+n] == s[i] {
		n++
	}
	return n
}

// closing is where the bracket opened at i is closed, -1 for nowhere.
func closing(s []rune, i int, open, shut rune) int {
	deep := 0
	for ; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case open:
			deep++
		case shut:
			if deep--; deep == 0 {
				return i
			}
		}
	}
	return -1
}

func inWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
