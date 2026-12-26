package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCmpIndentText(t *testing.T) {
	cases := []struct {
		name      string
		text      string
		start     int
		end       int
		shift     bool
		wantText  string
		wantStart int
		wantEnd   int
		wantOK    bool
	}{
		{name: "tab inserts at caret", text: "hello", start: 2, end: 2, wantText: "he\tllo", wantStart: 3, wantEnd: 3, wantOK: true},
		{name: "tab inserts at line start", text: "hello", start: 0, end: 0, wantText: "\thello", wantStart: 1, wantEnd: 1, wantOK: true},
		{name: "tab indents selected line", text: "hello", start: 0, end: 5, wantText: "\thello", wantStart: 1, wantEnd: 6, wantOK: true},
		{name: "tab indents multiple lines", text: "a\nb", start: 0, end: 3, wantText: "\ta\n\tb", wantStart: 1, wantEnd: 5, wantOK: true},
		{name: "shift-tab outdents tabbed line", text: "\thello", start: 1, end: 1, shift: true, wantText: "hello", wantStart: 0, wantEnd: 0, wantOK: true},
		{name: "shift-tab outdents spaces", text: "  hello", start: 2, end: 2, shift: true, wantText: "hello", wantStart: 0, wantEnd: 0, wantOK: true},
		{name: "shift-tab outdents block", text: "\ta\n\tb", start: 1, end: 4, shift: true, wantText: "a\nb", wantStart: 0, wantEnd: 2, wantOK: true},
		{name: "shift-tab no indent noop", text: "hello", start: 0, end: 0, shift: true, wantText: "hello", wantStart: 0, wantEnd: 0, wantOK: true},
		{name: "tab on multiline selection excludes trailing line start", text: "a\nb\nc", start: 0, end: 2, wantText: "\ta\nb\nc", wantStart: 1, wantEnd: 3, wantOK: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotText, gotStart, gotEnd, gotOK := cmpIndentText(tc.text, tc.start, tc.end, tc.shift)
			if gotOK != tc.wantOK || gotText != tc.wantText || gotStart != tc.wantStart || gotEnd != tc.wantEnd {
				t.Fatalf("cmpIndentText(%q,%d,%d,shift=%v)\n got (%q,%d,%d,%v)\nwant (%q,%d,%d,%v)", tc.text, tc.start, tc.end, tc.shift, gotText, gotStart, gotEnd, gotOK, tc.wantText, tc.wantStart, tc.wantEnd, tc.wantOK)
			}
		})
	}
}

func TestCmpNewlineIndent(t *testing.T) {
	cases := []struct {
		name      string
		text      string
		start     int
		end       int
		wantText  string
		wantCaret int
		wantOK    bool
	}{
		{name: "tab indent kept", text: "\tfoo", start: 4, end: 4, wantText: "\tfoo\n\t", wantCaret: 6, wantOK: true},
		{name: "spaces indent kept", text: "  foo", start: 5, end: 5, wantText: "  foo\n  ", wantCaret: 8, wantOK: true},
		{name: "indent from line not previous line", text: "\tfoo\n  bar", start: 10, end: 10, wantText: "\tfoo\n  bar\n  ", wantCaret: 13, wantOK: true},
		{name: "caret inside indent keeps only before caret", text: "\t  foo", start: 1, end: 1, wantText: "\t\n\t  foo", wantCaret: 3, wantOK: true},
		{name: "mid-line split keeps indent", text: "\tfoo bar", start: 4, end: 4, wantText: "\tfoo\n\t bar", wantCaret: 6, wantOK: true},
		{name: "replaces selection", text: "\tfoo bar", start: 4, end: 8, wantText: "\tfoo\n\t", wantCaret: 6, wantOK: true},
		{name: "no indent falls back to plain newline", text: "foo", start: 3, end: 3, wantOK: false},
		{name: "empty line falls back", text: "\tfoo\n", start: 5, end: 5, wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotText, gotCaret, gotOK := cmpNewlineIndent(tc.text, tc.start, tc.end)
			if gotOK != tc.wantOK || gotOK && (gotText != tc.wantText || gotCaret != tc.wantCaret) {
				t.Fatalf("cmpNewlineIndent(%q,%d,%d) = (%q,%d,%v), want (%q,%d,%v)", tc.text, tc.start, tc.end, gotText, gotCaret, gotOK, tc.wantText, tc.wantCaret, tc.wantOK)
			}
		})
	}
}

// TestComposerExpandEnterKeepsIndent: Enter in an indented expanded box puts
// the same leading indent on the new line.
func TestComposerExpandEnterKeepsIndent(t *testing.T) {
	a, tt := expandApp(t, 1200, 800, "\thello")
	expandOpen(t, tt, alField)
	tt.Key(0, ui.KeyEnter)
	tt.Type("world")
	tt.Frame()
	if got := a.draft["t1"]; got != "\thello\n\tworld" {
		t.Errorf("draft %q", got)
	}
}

// TestComposerExpandEnterKeepsListIndent: list continuation and following
// Enter both keep the item's indent.
func TestComposerExpandEnterKeepsListIndent(t *testing.T) {
	a, tt := expandApp(t, 1200, 800, "  - one")
	expandOpen(t, tt, alField)
	tt.Key(0, ui.KeyEnter)
	tt.Type("two")
	tt.Frame()
	if got := a.draft["t1"]; got != "  - one\n  - two" {
		t.Errorf("draft %q", got)
	}
}
