package turns

// Hashline mode (Settings → tools.hashlineEdit): Read prefixes each line with
// LINE#HASH, and the Edit tool is edit.ts's hashlineEditTool, which edits by
// those references. Node tags that tool "EditHashline" and sends a
// `hashline` config with the native tools while the mode is on
// (ALMA_NODE_HASHLINE_TOOLS=1 leaves both in Node).
//
// This is hashline.ts (computeLineHash, parseTag, applyHashlineEdits,
// HashlineMismatchError) and hashlineEditTool's execute. Every path where
// Node throws -- a bad reference, a line out of range, an inverted range, a
// missing file -- goes to Node, which produces its own error text; so does a
// line whose hash Go might compute differently (a code point Go's Unicode
// tables do not know, where JS's \p{L}/\p{N} may).

import (
	"crypto/md5"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/htmlmd"
)

const hashNibbles = "ZPMQVRWSNKTXJBYH"

// goAssigned: r has a general category in Go's Unicode tables.
func goAssigned(r rune) bool {
	return unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.P, unicode.S, unicode.Z, unicode.Cc, unicode.Cf, unicode.Co, unicode.Cs)
}

// hashLine is computeLineHash; ok=false sends the call to Node.
func hashLine(idx int, line string) (string, bool) {
	line = strings.TrimSuffix(line, "\r")
	var b strings.Builder
	significant := false
	for _, r := range line {
		if !goAssigned(r) {
			return "", false
		}
		if isJSSpace(r) {
			continue
		}
		b.WriteRune(r)
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			significant = true
		}
	}
	seed := 0
	if !significant {
		seed = idx
	}
	sum := md5.Sum([]byte(strconv.Itoa(seed) + ":" + b.String()))
	return string([]byte{hashNibbles[sum[0]>>4], hashNibbles[sum[0]&0x0f]}), true
}

// hashLineTag is read.ts's hashline formatLine: `LINE#HASH:TEXT`.
func hashLineTag(line string, n int) (string, bool) {
	h, ok := hashLine(n, line)
	if !ok {
		return "", false
	}
	return strconv.Itoa(n) + "#" + h + ":" + line, true
}

type hlAnchor struct {
	line int
	hash string
}

// parseHashTag is parseTag; ok=false where it throws.
func parseHashTag(ref string) (hlAnchor, bool) {
	rs := []rune(ref)
	i := 0
	skipSpace := func() {
		for i < len(rs) && isJSSpace(rs[i]) {
			i++
		}
	}
	skipSpace()
	for i < len(rs) && (rs[i] == '>' || rs[i] == '+' || rs[i] == '-') {
		i++
	}
	skipSpace()
	start := i
	for i < len(rs) && rs[i] >= '0' && rs[i] <= '9' {
		i++
	}
	if i == start || i-start > 9 {
		return hlAnchor{}, false
	}
	n, _ := strconv.Atoi(string(rs[start:i]))
	skipSpace()
	if i >= len(rs) || rs[i] != '#' {
		return hlAnchor{}, false
	}
	i++
	skipSpace()
	if i+2 > len(rs) || !strings.ContainsRune(hashNibbles, rs[i]) || !strings.ContainsRune(hashNibbles, rs[i+1]) {
		return hlAnchor{}, false
	}
	if n < 1 {
		return hlAnchor{}, false
	}
	return hlAnchor{line: n, hash: string(rs[i : i+2])}, true
}

type hlEdit struct {
	op       string // replace | append | prepend
	pos, end *hlAnchor
	lines    []string
}

type hlNoop struct {
	editIndex int
	loc       string
	current   string
}

type hlResult struct {
	lines      string
	firstLine  int // 0: none
	warnings   []string
	noops      []hlNoop
	mismatch   string // HashlineMismatchError's message
	editsAfter int    // len(edits) after the dedup (the caller's array is spliced)
}

// applyHashlineEdits; ok=false where it throws anything but a mismatch.
func applyHashlineEdits(text string, edits []hlEdit) (hlResult, bool) {
	if len(edits) == 0 {
		return hlResult{lines: text}, true
	}
	fileLines := strings.Split(text, "\n")
	original := slices.Clone(fileLines)
	type mm struct{ line int }
	var mismatches []mm
	thrown := false
	validate := func(ref *hlAnchor) bool {
		if ref.line < 1 || ref.line > len(fileLines) {
			thrown = true
			return false
		}
		h, ok := hashLine(ref.line, fileLines[ref.line-1])
		if !ok {
			thrown = true
			return false
		}
		if h == ref.hash {
			return true
		}
		mismatches = append(mismatches, mm{ref.line})
		return false
	}
	for i := range edits {
		e := &edits[i]
		switch e.op {
		case "replace":
			if e.end != nil {
				s := validate(e.pos)
				if thrown {
					return hlResult{}, false
				}
				en := validate(e.end)
				if thrown {
					return hlResult{}, false
				}
				if !s || !en {
					continue
				}
				if e.pos.line > e.end.line {
					return hlResult{}, false
				}
			} else if !validate(e.pos) {
				if thrown {
					return hlResult{}, false
				}
				continue
			}
		case "append", "prepend":
			if e.pos != nil && !validate(e.pos) {
				if thrown {
					return hlResult{}, false
				}
				continue
			}
			if len(e.lines) == 0 {
				e.lines = []string{""}
			}
		}
	}
	if len(mismatches) > 0 {
		lines := make([]int, len(mismatches))
		for i, m := range mismatches {
			lines[i] = m.line
		}
		msg, ok := hashlineMismatchMessage(lines, fileLines)
		if !ok {
			return hlResult{}, false
		}
		return hlResult{mismatch: msg}, true
	}

	var warnings []string
	// Auto-correct escaped tab indentation.
	for i := range edits {
		e := &edits[i]
		if len(e.lines) == 0 {
			continue
		}
		hasEscaped, hasReal := false, false
		for _, l := range e.lines {
			hasEscaped = hasEscaped || strings.Contains(l, `\t`)
			hasReal = hasReal || strings.Contains(l, "\t")
		}
		if !hasEscaped || hasReal {
			continue
		}
		count := 0
		corrected := make([]string, len(e.lines))
		for j, l := range e.lines {
			k := 0
			for strings.HasPrefix(l[2*k:], `\t`) {
				k++
			}
			count += k
			corrected[j] = strings.Repeat("\t", k) + l[2*k:]
		}
		if count == 0 {
			continue
		}
		e.lines = corrected
		warnings = append(warnings, `Auto-corrected escaped tab indentation: converted leading \t to real tab characters`)
	}

	// Deduplicate identical edits.
	seen := map[string]bool{}
	var deduped []hlEdit
	for _, e := range edits {
		var key string
		switch e.op {
		case "replace":
			if e.end != nil {
				key = "r:" + strconv.Itoa(e.pos.line) + ":" + strconv.Itoa(e.end.line)
			} else {
				key = "s:" + strconv.Itoa(e.pos.line)
			}
		case "append":
			if e.pos != nil {
				key = "i:" + strconv.Itoa(e.pos.line)
			} else {
				key = "ieof"
			}
		case "prepend":
			if e.pos != nil {
				key = "ib:" + strconv.Itoa(e.pos.line)
			} else {
				key = "ibef"
			}
		}
		key += ":" + strings.Join(e.lines, "\n")
		if seen[key] {
			continue
		}
		seen[key] = true
		deduped = append(deduped, e)
	}
	edits = deduped

	type ann struct {
		e                     hlEdit
		idx, sortLine, preced int
	}
	anns := make([]ann, len(edits))
	for i, e := range edits {
		a := ann{e: e, idx: i}
		switch e.op {
		case "replace":
			a.sortLine = e.pos.line
			if e.end != nil {
				a.sortLine = e.end.line
			}
		case "append":
			a.sortLine, a.preced = len(fileLines)+1, 1
			if e.pos != nil {
				a.sortLine = e.pos.line
			}
		case "prepend":
			a.sortLine, a.preced = 0, 2
			if e.pos != nil {
				a.sortLine = e.pos.line
			}
		}
		anns[i] = a
	}
	slices.SortStableFunc(anns, func(a, b ann) int {
		if a.sortLine != b.sortLine {
			return b.sortLine - a.sortLine
		}
		if a.preced != b.preced {
			return a.preced - b.preced
		}
		return a.idx - b.idx
	})

	first := 0
	track := func(l int) {
		if first == 0 || l < first {
			first = l
		}
	}
	splice := func(at, del int, ins []string) {
		out := make([]string, 0, len(fileLines)-del+len(ins))
		out = append(out, fileLines[:at]...)
		out = append(out, ins...)
		out = append(out, fileLines[at+del:]...)
		fileLines = out
	}
	// at: fileLines[i]?.trimEnd() (nil: undefined)
	at := func(i int) *string {
		if i < 0 || i >= len(fileLines) {
			return nil
		}
		s := strings.TrimRightFunc(fileLines[i], isJSSpace)
		return &s
	}
	var noops []hlNoop
	for _, a := range anns {
		e := a.e
		switch e.op {
		case "replace":
			if e.end == nil {
				if len(e.lines) == 1 && e.lines[0] == original[e.pos.line-1] {
					noops = append(noops, hlNoop{a.idx, strconv.Itoa(e.pos.line) + "#" + e.pos.hash, original[e.pos.line-1]})
					break
				}
				splice(e.pos.line-1, 1, e.lines)
				track(e.pos.line)
				break
			}
			count := e.end.line - e.pos.line + 1
			newLines := slices.Clone(e.lines)
			if len(newLines) > 0 {
				trailing := strings.TrimRightFunc(newLines[len(newLines)-1], isJSSpace)
				if next := at(e.end.line); next != nil && hlAutocorrect(trailing, *next) {
					if cur := at(e.end.line - 1); cur == nil || *cur != trailing {
						newLines = newLines[:len(newLines)-1]
						warnings = append(warnings, `Auto-corrected range replace: removed trailing line "`+trailing+`" that duplicated next surviving line`)
					}
				}
			}
			if len(newLines) > 0 {
				leading := strings.TrimRightFunc(newLines[0], isJSSpace)
				if prev := at(e.pos.line - 2); prev != nil && hlAutocorrect(leading, *prev) {
					if cur := at(e.pos.line - 1); cur == nil || *cur != leading {
						newLines = newLines[1:]
						warnings = append(warnings, `Auto-corrected range replace: removed leading line "`+leading+`" that duplicated preceding surviving line`)
					}
				}
			}
			splice(e.pos.line-1, count, newLines)
			track(e.pos.line)
		case "append":
			if len(e.lines) == 0 {
				loc, cur := "EOF", ""
				if e.pos != nil {
					loc, cur = strconv.Itoa(e.pos.line)+"#"+e.pos.hash, original[e.pos.line-1]
				}
				noops = append(noops, hlNoop{a.idx, loc, cur})
				break
			}
			if e.pos != nil {
				splice(e.pos.line, 0, e.lines)
				track(e.pos.line + 1)
			} else if len(fileLines) == 1 && fileLines[0] == "" {
				splice(0, 1, e.lines)
				track(1)
			} else {
				splice(len(fileLines), 0, e.lines)
				track(len(fileLines) - len(e.lines) + 1)
			}
		case "prepend":
			if len(e.lines) == 0 {
				loc, cur := "BOF", ""
				if e.pos != nil {
					loc, cur = strconv.Itoa(e.pos.line)+"#"+e.pos.hash, original[e.pos.line-1]
				}
				noops = append(noops, hlNoop{a.idx, loc, cur})
				break
			}
			if e.pos != nil {
				splice(e.pos.line-1, 0, e.lines)
				track(e.pos.line)
			} else {
				if len(fileLines) == 1 && fileLines[0] == "" {
					splice(0, 1, e.lines)
				} else {
					splice(0, 0, e.lines)
				}
				track(1)
			}
		}
	}
	return hlResult{lines: strings.Join(fileLines, "\n"), firstLine: first, warnings: warnings, noops: noops, editsAfter: len(edits)}, true
}

// hlAutocorrect is shouldAutocorrect (line and other already trimEnd'ed).
func hlAutocorrect(line, other string) bool {
	if line == "" || line != other {
		return false
	}
	line = jsTrim(line)
	if htmlmd.UTF16Len(line) < 2 {
		return strings.HasSuffix(line, "}") || strings.HasSuffix(line, ")")
	}
	return true
}

// hashlineMismatchMessage is HashlineMismatchError.formatMessage.
func hashlineMismatchMessage(mismatches []int, fileLines []string) (string, bool) {
	isMismatch := map[int]bool{}
	display := map[int]bool{}
	for _, l := range mismatches {
		isMismatch[l] = true
		for i := max(1, l-2); i <= min(len(fileLines), l+2); i++ {
			display[i] = true
		}
	}
	sorted := make([]int, 0, len(display))
	for l := range display {
		sorted = append(sorted, l)
	}
	slices.Sort(sorted)
	var out []string
	if len(mismatches) > 1 {
		out = append(out, strconv.Itoa(len(mismatches))+" lines have changed since last read. Use the updated LINE#ID references shown below (>>> marks changed lines).")
	} else {
		out = append(out, "1 line has changed since last read. Use the updated LINE#ID references shown below (>>> marks changed lines).")
	}
	out = append(out, "")
	prev := -1
	for _, l := range sorted {
		if prev != -1 && l > prev+1 {
			out = append(out, "    ...")
		}
		prev = l
		text := fileLines[l-1]
		h, ok := hashLine(l, text)
		if !ok {
			return "", false
		}
		prefix := strconv.Itoa(l) + "#" + h
		if isMismatch[l] {
			out = append(out, ">>> "+prefix+":"+text)
		} else {
			out = append(out, "    "+prefix+":"+text)
		}
	}
	return strings.Join(out, "\n"), true
}

// editHashline is hashlineEditTool's execute (local workspace, under the
// path lock).
func (w *nativeWorkspace) editHashline(in *jsjson.Object, resolved string) (any, error) {
	path, ok := stringField(in, "path")
	if !ok {
		return nil, errNativeFallback
	}
	rawEdits, ok := in.Get("edits")
	list, isList := rawEdits.([]any)
	if !ok || !isList || len(list) == 0 {
		return nil, errNativeFallback
	}
	edits := make([]hlEdit, 0, len(list))
	for _, re := range list {
		o, ok := re.(*jsjson.Object)
		if !ok || o == nil {
			return nil, errNativeFallback
		}
		op, _ := stringField(o, "op")
		e := hlEdit{op: op, lines: []string{}}
		if v, present := o.Get("lines"); present && v != nil && !jsjson.IsUndefined(v) {
			arr, ok := v.([]any)
			if !ok {
				return nil, errNativeFallback
			}
			for _, x := range arr {
				s, ok := x.(string)
				if !ok {
					return nil, errNativeFallback
				}
				e.lines = append(e.lines, s)
			}
		}
		anchor := func(k string) (*hlAnchor, bool) {
			v, present := o.Get(k)
			if !present || v == nil || jsjson.IsUndefined(v) {
				return nil, true
			}
			s, isStr := v.(string)
			if !isStr {
				return nil, false
			}
			if s == "" {
				return nil, true // falsy: no anchor
			}
			a, ok := parseHashTag(s)
			if !ok {
				return nil, false
			}
			return &a, true
		}
		var aok bool
		if e.pos, aok = anchor("pos"); !aok {
			return nil, errNativeFallback
		}
		switch op {
		case "replace":
			if e.pos == nil {
				return nil, errNativeFallback
			}
			if e.end, aok = anchor("end"); !aok {
				return nil, errNativeFallback
			}
		case "append", "prepend":
		default:
			return nil, errNativeFallback
		}
		edits = append(edits, e)
	}

	if !w.isRegularFile(resolved) {
		return nil, errNativeFallback
	}
	data, err := w.readAll(resolved)
	if err != nil || !utf8.Valid(data) {
		return nil, errNativeFallback
	}
	orig := string(data)
	norm := normalizeLineEndings(orig)
	r, ok := applyHashlineEdits(norm, edits)
	if !ok {
		return nil, errNativeFallback
	}
	if r.mismatch != "" {
		return jsjson.Obj("result", r.mismatch, "changed", false), nil
	}
	if norm == r.lines {
		diag := "No changes made to " + path + "."
		if len(r.noops) > 0 {
			parts := make([]string, len(r.noops))
			for i, n := range r.noops {
				parts[i] = "Edit " + strconv.Itoa(n.editIndex) + ": identical content at " + n.loc
			}
			diag += "\n" + strings.Join(parts, "\n") + "\nRe-read the file to see current state."
		}
		return jsjson.Obj("result", diag, "changed", false), nil
	}
	final := r.lines
	if strings.Contains(orig, "\r\n") {
		final = strings.ReplaceAll(final, "\n", "\r\n")
	}
	diff, ok := editDiff(norm, r.lines, func(line string, n int) (string, bool) {
		h, ok := hashLine(n, line)
		return strconv.Itoa(n) + "#" + h, ok
	})
	if !ok {
		return nil, errNativeFallback
	}
	if diff != "" {
		diff = "\nThe change, with the file's current LINE#ID tags:\n" + diff
	}
	if err := w.writeAll(resolved, []byte(final), false); err != nil {
		return nil, errNativeFallback
	}
	added := strings.Count(r.lines, "\n") - strings.Count(norm, "\n")
	sign := ""
	if added >= 0 {
		sign = "+"
	}
	warn := ""
	if len(r.warnings) > 0 {
		warn = "\nWarnings: " + strings.Join(r.warnings, "; ")
	}
	out := jsjson.Obj("result", "Applied "+strconv.Itoa(r.editsAfter)+" edit(s) to "+w.rel(resolved)+" (net "+sign+strconv.Itoa(added)+" lines)"+warn+diff, "changed", true)
	if r.firstLine > 0 {
		out.Set("firstChangedLine", float64(r.firstLine))
	}
	return out, nil
}
