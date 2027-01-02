package app

import (
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// Composer automatic spacing (Pangu spacing, issue #879): a single ASCII
// space goes in at each boundary between a Han ideograph and an ASCII
// letter or digit in text the user types or commits from an input
// method. Existing text is never rewritten or trimmed.
//
// Code detection is deliberately conservative: spacing runs only in
// blocks that are confidently plain prose, so Markdown code (inline code
// spans, fenced code blocks and indented code blocks) is never modified.
// Prose that contains code-like markers may be left unspaced.

// panguCommit returns the text to insert in place of the rune range
// start..end of text, with the spaces added at its Han/Latin boundaries,
// and the caret as a rune offset from start. It returns insert unchanged,
// with the caret after it, when the text around the edit is not
// confidently plain prose (see panguSafe).
func panguCommit(text string, start, end int, insert string) (string, int) {
	if insert == "" {
		return "", 0
	}
	runes := utf8.RuneCountInString(insert)
	startByte, endByte := panguByteOffsets(text, start, end)
	result := text[:startByte] + insert + text[endByte:]
	if !panguSafe(result, startByte, startByte+len(insert)) {
		return insert, runes
	}
	var left, right rune
	hasLeft, hasRight := startByte > 0, endByte < len(text)
	if hasLeft {
		left, _ = utf8.DecodeLastRuneInString(text[:startByte])
	}
	if hasRight {
		right, _ = utf8.DecodeRuneInString(text[endByte:])
	}
	var b strings.Builder
	first, _ := utf8.DecodeRuneInString(insert)
	if hasLeft && panguCross(left, first) {
		b.WriteByte(' ')
	}
	var last rune
	firstRune := true
	for _, r := range insert {
		if !firstRune && panguCross(last, r) {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
		last = r
		firstRune = false
	}
	caret := utf8.RuneCountInString(b.String())
	if hasRight && panguCross(last, right) {
		b.WriteByte(' ')
	}
	return b.String(), caret
}

// panguSafe reports whether spacing may be applied around the inserted
// text [start,end) of doc. It is deliberately conservative and does not
// parse Markdown: spacing is skipped when any block the insert touches
// contains a backtick, a tilde or an indented-code line, or when a
// fence-like line above may have left a fence open.
func panguSafe(doc string, start, end int) bool {
	lines := strings.Split(doc, "\n")
	lo := strings.Count(doc[:start], "\n")
	hi := strings.Count(doc[:end-1], "\n")
	for _, b := range panguBlocks(lines) {
		if b[1] < lo || b[0] > hi {
			continue
		}
		for _, line := range lines[b[0] : b[1]+1] {
			if strings.ContainsAny(line, "`~") {
				return false
			}
			if _, indented := panguLineContent(line); indented {
				return false
			}
		}
	}
	for _, line := range lines[:lo] {
		if content, _ := panguLineContent(line); panguFenceLike(content) {
			return false
		}
	}
	return true
}

// panguBlocks splits lines into Markdown blocks at boundaries CommonMark
// guarantees end a paragraph: blank lines, ATX headings, thematic breaks
// and non-empty list items (ordered ones only when they start with 1).
// It never splits at an ambiguous line, so text that may continue the
// same paragraph stays together in one block.
func panguBlocks(lines []string) [][2]int {
	var out [][2]int
	start := 0
	flush := func(end int) {
		if end >= start {
			out = append(out, [2]int{start, end})
		}
	}
	for i, line := range lines {
		switch {
		case panguBlankLine(line):
			flush(i - 1)
			out = append(out, [2]int{i, i})
			start = i + 1
		case panguStandaloneLine(line):
			flush(i - 1)
			out = append(out, [2]int{i, i})
			start = i + 1
		case panguListItemLine(line):
			flush(i - 1)
			start = i
		}
	}
	flush(len(lines) - 1)
	return out
}

// panguStrictRest strips leading blockquote markers (up to three spaces,
// then >, then one optional space or tab, repeated) and up to three
// spaces of indentation. It reports false for tabs or four or more
// spaces, where CommonMark block starts are ambiguous.
func panguStrictRest(line string) (string, bool) {
	for {
		n := 0
		for n < len(line) && line[n] == ' ' {
			n++
		}
		if n > 3 {
			return "", false
		}
		if n < len(line) && line[n] == '\t' {
			return "", false
		}
		if n >= len(line) {
			return "", false
		}
		if line[n] != '>' {
			return line[n:], true
		}
		line = line[n+1:]
		if line != "" && (line[0] == ' ' || line[0] == '\t') {
			line = line[1:]
		}
	}
}

// panguTrimQuotes removes leading whitespace and blockquote markers.
func panguTrimQuotes(line string) string {
	for {
		line = strings.TrimLeft(line, " \t")
		if !strings.HasPrefix(line, ">") {
			return line
		}
		line = line[1:]
		if line != "" && (line[0] == ' ' || line[0] == '\t') {
			line = line[1:]
		}
	}
}

func panguBlankLine(line string) bool {
	return strings.TrimSpace(panguTrimQuotes(line)) == ""
}

// panguStandaloneLine reports whether line is an ATX heading or thematic
// break: a block that both starts and ends there.
func panguStandaloneLine(line string) bool {
	rest, ok := panguStrictRest(line)
	if !ok {
		return false
	}
	if rest == "" || (rest[0] != '#' && rest[0] != '-' && rest[0] != '*' && rest[0] != '_') {
		return false
	}
	if rest[0] == '#' {
		n := 0
		for n < len(rest) && rest[n] == '#' {
			n++
		}
		return n <= 6 && (n == len(rest) || rest[n] == ' ' || rest[n] == '\t')
	}
	c := rest[0]
	n := 0
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case c:
			n++
		case ' ', '\t':
		default:
			return false
		}
	}
	return n >= 3
}

func panguListItemLine(line string) bool {
	rest, ok := panguStrictRest(line)
	if !ok || rest == "" {
		return false
	}
	if rest[0] == '-' || rest[0] == '*' || rest[0] == '+' {
		return panguListContent(rest[1:])
	}
	if len(rest) >= 2 && rest[0] == '1' && (rest[1] == '.' || rest[1] == ')') {
		return panguListContent(rest[2:])
	}
	return false
}

// panguListContent reports whether rest starts list item content after
// one to four spaces. Other layouts are rejected as uncertain.
func panguListContent(rest string) bool {
	n := 0
	for n < len(rest) && rest[n] == ' ' {
		n++
	}
	return n >= 1 && n <= 4 && n < len(rest) && rest[n] != '\t'
}

// panguLineContent strips leading whitespace and container markers
// (blockquote and list item markers) from line and reports whether any
// of the leading whitespace is indented code (4+ spaces or a tab).
func panguLineContent(line string) (string, bool) {
	indented := false
	for {
		spaces := 0
		for spaces < len(line) && line[spaces] == ' ' {
			spaces++
		}
		if spaces < len(line) && line[spaces] == '\t' {
			indented = true
			line = line[spaces+1:]
		} else {
			if spaces >= 4 {
				indented = true
			}
			line = line[spaces:]
		}
		if strings.HasPrefix(line, ">") {
			line = line[1:]
			if line != "" && (line[0] == ' ' || line[0] == '\t') {
				line = line[1:]
			}
			continue
		}
		if n := panguListMarker(line); n > 0 {
			line = line[n:]
			continue
		}
		return line, indented
	}
}

// panguFenceLike reports whether content starts with a fence-like run:
// three or more backticks or tildes.
func panguFenceLike(content string) bool {
	if content == "" || content[0] != '`' && content[0] != '~' {
		return false
	}
	c := content[0]
	n := 0
	for n < len(content) && content[n] == c {
		n++
	}
	return n >= 3
}

// panguListMarker is the length of the list marker t starts with, a bullet
// or an ordered marker followed by a space or tab, or 0 when it has none.
func panguListMarker(t string) int {
	if t == "" {
		return 0
	}
	if (t[0] == '-' || t[0] == '*' || t[0] == '+') && len(t) > 1 && (t[1] == ' ' || t[1] == '\t') {
		return 2
	}
	i := 0
	for i < len(t) && i < 9 && t[i] >= '0' && t[i] <= '9' {
		i++
	}
	if i > 0 && i+1 < len(t) && (t[i] == '.' || t[i] == ')') && (t[i+1] == ' ' || t[i+1] == '\t') {
		return i + 2
	}
	return 0
}

// panguCross reports whether a space goes between two adjacent runes.
func panguCross(a, b rune) bool {
	return panguHan(a) && panguAlnum(b) || panguAlnum(a) && panguHan(b)
}

// panguAlnum reports whether r is an ASCII letter or digit.
func panguAlnum(r rune) bool {
	return r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z'
}

// panguHan reports whether r is a Han ideograph: the CJK Unified
// Ideographs, their extensions A–I, and the compatibility ideographs.
func panguHan(r rune) bool {
	switch {
	case r < 0x3400:
		return false
	case r <= 0x4DBF, r >= 0x4E00 && r <= 0x9FFF, r >= 0xF900 && r <= 0xFAFF:
		return true // Extension A, Unified, Compatibility
	case r >= 0x20000 && r <= 0x2A6DF, r >= 0x2A700 && r <= 0x2B73F,
		r >= 0x2B740 && r <= 0x2B81F, r >= 0x2B820 && r <= 0x2CEAF,
		r >= 0x2CEB0 && r <= 0x2EBEF, r >= 0x2EBF0 && r <= 0x2EE5F,
		r >= 0x2F800 && r <= 0x2FA1F:
		return true // Extensions B–F, I, Compatibility Supplement
	case r >= 0x30000 && r <= 0x3134F, r >= 0x31350 && r <= 0x323AF,
		r >= 0x323B0 && r <= 0x3347F:
		return true // Extensions G, H, J
	}
	return false
}

// panguByteOffsets converts a rune range of text to byte offsets.
func panguByteOffsets(text string, start, end int) (int, int) {
	if start < 0 {
		start = 0
	}
	if end < start {
		end = start
	}
	sb, eb, ri, bi := len(text), len(text), 0, 0
	for {
		if ri == start {
			sb = bi
		}
		if ri == end {
			eb = bi
			break
		}
		if bi >= len(text) {
			eb = len(text)
			break
		}
		_, sz := utf8.DecodeRuneInString(text[bi:])
		bi += sz
		ri++
	}
	return sb, eb
}

// cmpPanguCommit is the composer's OnTextCommit hook: it spaces text
// typed or committed by an input method (chat.autoSpaceCjk).
func (a *App) cmpPanguCommit(tc ui.TextCommit) (string, int) {
	return panguCommit(tc.Text, tc.Start, tc.End, tc.Insert)
}
