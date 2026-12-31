package turns

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
)

// What an Edit tells the model about the file it changed (#1629): a unified
// diff whose lines carry the file's line numbers, and, for an old_string that
// is not in the file, an error naming the closest lines. Mirrors
// electron/tools/editDiff.ts: both give the same text for the same edit
// (testdata/edit_diff_fixture.json). Lengths are UTF-16 units, as in JS.

const (
	editDiffContext  = 3    // unchanged lines around a change
	editDiffMaxRows  = 80   // a diff stays small: the model wrote most of it
	editDiffMaxChars = 4000 //
	editDiffMaxLine  = 300  // of one line; a minified file is one line
	editDiffMaxEdits = 1000 // past this many changed lines it is not worked out
	editMaxClosest   = 20   // lines shown of the text closest to old_string
)

func editCount(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + one + "s"
}

func isLowSurrogate(u uint16) bool { return u >= 0xdc00 && u <= 0xdfff }

// editClipLine is the part of a line from `from` on, with a mark where
// something is left out.
func editClipLine(line string, from int) string {
	if from == 0 && len(line) <= editDiffMaxLine {
		return line // no more units than bytes
	}
	u := utf16.Encode([]rune(line))
	if from == 0 && len(u) <= editDiffMaxLine {
		return line
	}
	start := from
	if from > 0 && from < len(u) && isLowSurrogate(u[from]) {
		start--
	}
	end := min(len(u), start+editDiffMaxLine)
	if end < len(u) && isLowSurrogate(u[end]) {
		end--
	}
	out := ""
	if start > 0 {
		out = "[" + editCount(start, "character") + "]…"
	}
	out += string(utf16.Decode(u[start:end]))
	if end < len(u) {
		out += "…[" + editCount(len(u)-end, "more character") + "]"
	}
	return out
}

// editClipFrom is where to start showing a long line and the one it became:
// near what differs.
func editClipFrom(a, b string) int {
	if len(a) <= editDiffMaxLine && len(b) <= editDiffMaxLine {
		return 0
	}
	x, y := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	if len(x) <= editDiffMaxLine && len(y) <= editDiffMaxLine {
		return 0
	}
	same := 0
	for same < min(len(x), len(y)) && x[same] == y[same] {
		same++
	}
	if same > 200 {
		return same - 100
	}
	return 0
}

// editLinesOf is the lines of an LF text, and whether its last one ends in a
// newline.
func editLinesOf(text string) ([]string, bool) {
	if text == "" {
		return nil, true
	}
	lines := strings.Split(text, "\n")
	if lines[len(lines)-1] == "" {
		return lines[:len(lines)-1], true
	}
	return lines, false
}

// editChangedLines is which lines of a went and which of b are new: Myers'
// shortest edit, or ok=false past editDiffMaxEdits.
func editChangedLines(a, b []string) (removed, added []bool, ok bool) {
	removed, added = make([]bool, len(a)), make([]bool, len(b))
	if len(a) == 0 || len(b) == 0 {
		for i := range removed {
			removed[i] = true
		}
		for i := range added {
			added[i] = true
		}
		return removed, added, true
	}
	limit := min(len(a)+len(b), editDiffMaxEdits)
	mid := limit + 1
	v := make([]int32, 2*limit+3)
	// trace[d]: v[k] for k in -d-1..d+1, as round d found it.
	var trace [][]int32
	rounds := -1
	for d := 0; d <= limit && rounds < 0; d++ {
		trace = append(trace, append([]int32(nil), v[mid-d-1:mid+d+2]...))
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[mid+k-1] < v[mid+k+1]) {
				x = int(v[mid+k+1])
			} else {
				x = int(v[mid+k-1]) + 1
			}
			y := x - k
			for x < len(a) && y < len(b) && a[x] == b[y] {
				x++
				y++
			}
			v[mid+k] = int32(x)
			if x >= len(a) && y >= len(b) {
				rounds = d
				break
			}
		}
	}
	if rounds < 0 {
		return nil, nil, false
	}
	x, y := len(a), len(b)
	for d := rounds; d > 0; d-- {
		at := func(k int) int { return int(trace[d][k+d+1]) }
		k := x - y
		if k == -d || (k != d && at(k-1) < at(k+1)) {
			x = at(k + 1)
			y = x - (k + 1)
			added[y] = true
		} else {
			x = at(k - 1)
			y = x - (k - 1)
			removed[x] = true
		}
	}
	return removed, added, true
}

type editDiffRow struct {
	op   byte // ' ', '-', '+'
	line int
	text string
	from int // where a long line starts to show
	next int // the current file's line there
}

// editDiff is the change from before to after (LF texts) as a unified diff:
// `-12:` is line 12 of the old file, `+12:` and ` 12:` are lines of the file
// as it is now. tag writes a current line's reference (hashline mode) in
// place of the number; nil: the number. "" when no line changed. ok=false: a
// tag could not be written.
func editDiff(before, after string, tag func(line string, n int) (string, bool)) (string, bool) {
	a, hadNewline := editLinesOf(before)
	b, hasNewline := editLinesOf(after)
	shortest := min(len(a), len(b))
	head := 0
	for head < shortest && a[head] == b[head] {
		head++
	}
	tail := 0
	for tail < shortest-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	aEnd, bEnd := len(a)-tail, len(b)-tail

	var out []string
	if head < aEnd || head < bEnd {
		removed, added, ok := editChangedLines(a[head:aEnd], b[head:bEnd])
		if !ok {
			return "[Too many changed lines to show. The change is in lines " + strconv.Itoa(head+1) + "-" + strconv.Itoa(bEnd) + " of the file: Read them if you need to see it.]", true
		}

		var rows []editDiffRow
		for i := max(0, head-editDiffContext); i < head; i++ {
			rows = append(rows, editDiffRow{' ', i + 1, b[i], 0, i + 1})
		}
		i, j := head, head
		for i < aEnd || j < bEnd {
			gone, fresh := i, j
			for i < aEnd && removed[i-head] {
				i++
			}
			for j < bEnd && added[j-head] {
				j++
			}
			for n := gone; n < i; n++ {
				from := 0
				if fresh+n-gone < j {
					from = editClipFrom(a[n], b[fresh+n-gone])
				}
				rows = append(rows, editDiffRow{'-', n + 1, a[n], from, fresh + 1})
			}
			for n := fresh; n < j; n++ {
				from := 0
				if gone+n-fresh < i {
					from = editClipFrom(a[gone+n-fresh], b[n])
				}
				rows = append(rows, editDiffRow{'+', n + 1, b[n], from, n + 1})
			}
			if i < aEnd && j < bEnd {
				rows = append(rows, editDiffRow{' ', j + 1, b[j], 0, j + 1})
				i++
				j++
			}
		}
		for n := bEnd; n < min(len(b), bEnd+editDiffContext); n++ {
			rows = append(rows, editDiffRow{' ', n + 1, b[n], 0, n + 1})
		}

		// Only the unchanged lines next to a change are shown.
		near := make([]bool, len(rows))
		for n, last := 0, math.MinInt/2; n < len(rows); n++ {
			if rows[n].op != ' ' {
				last = n
			}
			near[n] = n-last <= editDiffContext
		}
		for n, last := len(rows)-1, math.MaxInt/2; n >= 0; n-- {
			if rows[n].op != ' ' {
				last = n
			}
			near[n] = near[n] || last-n <= editDiffContext
		}

		chars, shown := 0, -1
		for n, row := range rows {
			if !near[n] {
				continue
			}
			ref := strconv.Itoa(row.line)
			if tag != nil && row.op != '-' {
				if ref, ok = tag(row.text, row.line); !ok {
					return "", false
				}
			}
			line := string(row.op) + ref + ":" + editClipLine(row.text, row.from)
			size := utf16Len(line)
			if len(out) >= editDiffMaxRows || (len(out) > 0 && chars+size > editDiffMaxChars) {
				hidden := 0
				for _, r := range rows[n:] {
					if r.op != ' ' {
						hidden++
					}
				}
				if hidden > 0 {
					out = append(out, "["+editCount(hidden, "more changed line")+" not shown: Read the file from line "+strconv.Itoa(row.next)+" if you need to see the rest.]")
				}
				break
			}
			if shown >= 0 && n > shown+1 {
				out = append(out, "...")
			}
			out = append(out, line)
			chars += size
			shown = n
		}
	}
	if hadNewline != hasNewline {
		if hasNewline {
			out = append(out, "[The file now ends in a newline.]")
		} else {
			out = append(out, "[The file no longer ends in a newline.]")
		}
	}
	return strings.Join(out, "\n"), true
}

// editNoMatchMessage is what an Edit whose old_string is not in the file
// says; original and oldStr are LF texts. The result of a call is checked for
// credentials on its way to the model and an error is not, so the lines
// quoted here are checked here; ok=false: Node checks them.
func editNoMatchMessage(file, original, oldStr string) (string, bool) {
	missing := "old_string was not found in " + file + ", so nothing was changed."
	lines, _ := editLinesOf(original)
	wanted, _ := editLinesOf(oldStr)
	wanted = append([]string(nil), wanted...)
	places := map[string][]int{}
	for j, l := range wanted {
		wanted[j] = trimAllSpace(l)
		if utf16Len(wanted[j]) < 4 {
			continue // `}` is everywhere
		}
		if at := places[wanted[j]]; len(at) < 20 {
			places[wanted[j]] = append(at, j)
		}
	}
	// The shift that puts the most lines of old_string on their like.
	votes := map[int]int{}
	squashed := make([]string, len(lines))
	for i, l := range lines {
		squashed[i] = trimAllSpace(l)
		for _, j := range places[squashed[i]] {
			votes[i-j]++
		}
	}
	shift, most := 0, 0
	for at, n := range votes {
		if n > most || (n == most && at < shift) {
			shift, most = at, n
		}
	}
	if most == 0 {
		return missing + " Nothing close to it is there either: Read the file again, its text may have changed or be in another file.", true
	}

	start, end := max(0, shift), min(len(lines), shift+len(wanted))
	differs := 0
	for differs < len(wanted) && shift+differs >= 0 && shift+differs < len(lines) && squashed[shift+differs] == wanted[differs] {
		differs++
	}
	at := shift + differs
	inside := at >= start && at < end
	from := start
	if inside && end-start > editMaxClosest {
		from = max(start, min(at-editDiffContext, end-editMaxClosest))
	}
	to := min(end, from+editMaxClosest)
	quoted := make([]string, 0, to-from)
	for n := from; n < to; n++ {
		quoted = append(quoted, strconv.Itoa(n+1)+":"+editClipLine(lines[n], 0))
	}
	text, ok := RedactSecretText(strings.Join(quoted, "\n"))
	if !ok {
		return "", false
	}
	where := "lines " + strconv.Itoa(start+1) + "-" + strconv.Itoa(end)
	if end-start == 1 {
		where = "line " + strconv.Itoa(start+1)
	}
	if inside {
		where += ", and line " + strconv.Itoa(at+1) + " is the first that differs"
	}
	return missing + " The closest text there is at " + where + ":\n" + text + "\nWrite old_string as the file has it, without these line numbers.", true
}
