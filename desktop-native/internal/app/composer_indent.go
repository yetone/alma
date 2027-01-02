package app

import (
	"strings"
	"unicode/utf8"
)

const cmpIndentUnit = "\t"

// cmpIndentText indents or outdents plain-text editor content around the
// selection. Tab inserts cmpIndentUnit at the caret; when text is selected it
// indents every selected line. Shift+Tab outdents the selected lines by one
// leading indent unit (a tab, or up to two leading spaces). selStart/selEnd
// are rune offsets.
func cmpIndentText(text string, selStart, selEnd int, shift bool) (next string, newStart, newEnd int, ok bool) {
	runes := []rune(text)
	if selStart < 0 || selEnd < selStart || selEnd > len(runes) {
		return "", 0, 0, false
	}

	lineStart := lineStartForRunes(runes, selStart)
	lineEnd := lineEndForRunes(runes, selEnd)

	// Plain Tab at caret: insert one indent unit.
	if !shift && selStart == selEnd {
		ins := []rune(cmpIndentUnit)
		out := make([]rune, 0, len(runes)+len(ins))
		out = append(out, runes[:selStart]...)
		out = append(out, ins...)
		out = append(out, runes[selEnd:]...)
		pos := selStart + len(ins)
		return string(out), pos, pos, true
	}

	// A non-empty selection that ends exactly at the start of a line should
	// not include that following line.
	blockEnd := lineEnd
	if selEnd > selStart {
		selEndLineStart := lineStartForRunes(runes, selEnd)
		if selEnd == selEndLineStart && selEndLineStart > lineStart {
			blockEnd = selEndLineStart - 1 // end before that line's '\n'
		}
	}

	block := string(runes[lineStart:blockEnd])
	lines := strings.Split(block, "\n")
	firstDelta := 0
	totalDelta := 0
	for i, line := range lines {
		orig := utf8.RuneCountInString(line)
		if shift {
			n := indentPrefixRuneCount(line)
			lines[i] = string([]rune(line)[n:])
		} else {
			lines[i] = cmpIndentUnit + line
		}
		delta := utf8.RuneCountInString(lines[i]) - orig
		if i == 0 {
			firstDelta = delta
		}
		totalDelta += delta
	}

	repl := strings.Join(lines, "\n")
	out := string(runes[:lineStart]) + repl + string(runes[blockEnd:])

	newStart = selStart + firstDelta
	if selStart == lineStart && !shift {
		newStart = lineStart + utf8.RuneCountInString(cmpIndentUnit)
	}
	if newStart < lineStart {
		newStart = lineStart
	}
	newEnd = selEnd + totalDelta
	if newEnd < newStart {
		newEnd = newStart
	}
	return out, newStart, newEnd, true
}

func lineStartForRunes(runes []rune, pos int) int {
	i := pos
	for i > 0 && runes[i-1] != '\n' {
		i--
	}
	return i
}

func lineEndForRunes(runes []rune, pos int) int {
	i := pos
	for i < len(runes) && runes[i] != '\n' {
		i++
	}
	return i
}

func indentPrefixRuneCount(s string) int {
	runes := []rune(s)
	if len(runes) == 0 {
		return 0
	}
	if runes[0] == '\t' {
		return 1
	}
	n := 0
	for n < len(runes) && n < 2 && runes[n] == ' ' {
		n++
	}
	return n
}

// cmpNewlineIndent inserts a newline at the selection and carries the current
// line's leading indentation (the whitespace before the caret) to the new
// line, so pressing Enter in an indented block keeps the indent. ok is false
// when there is no indentation to carry, letting the editor insert a plain
// newline as usual.
func cmpNewlineIndent(text string, selStart, selEnd int) (next string, caret int, ok bool) {
	runes := []rune(text)
	if selStart < 0 || selEnd < selStart || selEnd > len(runes) {
		return "", 0, false
	}
	lineStart := lineStartForRunes(runes, selStart)
	end := lineStart
	for end < selStart && (runes[end] == ' ' || runes[end] == '\t') {
		end++
	}
	if end == lineStart {
		return "", 0, false
	}
	indent := string(runes[lineStart:end])
	ins := "\n" + indent
	out := string(runes[:selStart]) + ins + string(runes[selEnd:])
	return out, selStart + utf8.RuneCountInString(ins), true
}
