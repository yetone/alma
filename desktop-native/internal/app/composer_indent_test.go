package app

import "testing"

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
