package app

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPanguCommit(t *testing.T) {
	for _, tc := range []struct {
		name       string
		text       string
		start, end int
		insert     string
		want       string
		wantCaret  int // -1: after the returned text
	}{
		{
			name: "issue example as one IME commit",
			text: "", insert: "打开alma的settings页面",
			want: "打开 alma 的 settings 页面", wantCaret: -1,
		},
		{
			name: "typing Latin after Han", text: "打开", start: 2, end: 2, insert: "a",
			want: " a", wantCaret: 2,
		},
		{
			name: "typing Han after Latin", text: "abc", start: 3, end: 3, insert: "中",
			want: " 中", wantCaret: 2,
		},
		{
			name: "typing digit after Han", text: "第", start: 1, end: 1, insert: "1",
			want: " 1", wantCaret: 2,
		},
		{
			name: "typing uppercase after Han", text: "版本", start: 2, end: 2, insert: "V",
			want: " V", wantCaret: 2,
		},
		{
			name: "typing Han after digit", text: "100", start: 3, end: 3, insert: "个",
			want: " 个", wantCaret: 2,
		},
		{
			name: "internal boundaries of a multi-character commit",
			text: "", insert: "中文abc数字123测试",
			want: "中文 abc 数字 123 测试", wantCaret: -1,
		},
		{
			name: "trailing space when typing before Han", text: "文", start: 0, end: 0, insert: "a",
			want: "a ", wantCaret: 1,
		},
		{
			name: "leading and trailing spaces around inserted Latin", text: "中文", start: 1, end: 1, insert: "a",
			want: " a ", wantCaret: 2,
		},
		{
			name: "existing space is not doubled", text: "中 ", start: 2, end: 2, insert: "a",
			want: "a", wantCaret: 1,
		},
		{
			name: "typing after existing space", text: "中 a", start: 3, end: 3, insert: "b",
			want: "b", wantCaret: 1,
		},
		{
			name: "typing Han after spaced Latin", text: "a 中", start: 3, end: 3, insert: "文",
			want: "文", wantCaret: 1,
		},
		{
			name: "typing before an existing space", text: "中 a", start: 1, end: 1, insert: "b",
			want: " b", wantCaret: 2, // "中 b a"
		},
		{
			name: "no number-unit spacing", text: "重", start: 1, end: 1, insert: "10kg",
			want: " 10kg", wantCaret: 5,
		},
		{
			name: "tokens stay intact", text: "", insert: "3.14 v2 utf8 100ms",
			want: "3.14 v2 utf8 100ms", wantCaret: -1,
		},
		{
			name: "decimal after Han", text: "中", start: 1, end: 1, insert: "3.14",
			want: " 3.14", wantCaret: 5,
		},
		{
			name: "full-width punctuation is neither class", text: "", insert: "中文，abc。测试",
			want: "中文，abc。测试", wantCaret: -1,
		},
		{
			name: "ascii punctuation and quotes stay attached", text: "", insert: "中文\"abc\"",
			want: "中文\"abc\"", wantCaret: -1,
		},
		{
			name: "ascii quotes around Han and Latin", text: "", insert: "\"中文\"abc",
			want: "\"中文\"abc", wantCaret: -1,
		},
		{
			name: "urls and paths keep their punctuation", text: "打开https://alma.now/docs页面",
			insert: "打开https://alma.now/docs页面",
			want:   "打开 https://alma.now/docs 页面", wantCaret: -1,
		},
		{
			name: "identifier after Han", text: "使用", start: 2, end: 2, insert: "ModelContext",
			want: " ModelContext", wantCaret: 13,
		},
		{
			name: "path after Han", text: "查看", start: 2, end: 2, insert: "src/app.ts",
			want: " src/app.ts", wantCaret: 11,
		},
		{
			name: "emoji is neither class", text: "中😀", start: 2, end: 2, insert: "a",
			want: "a", wantCaret: 1,
		},
		{
			name: "emoji inside commit", text: "", insert: "中🎉a文",
			want: "中🎉a 文", wantCaret: -1,
		},
		{
			name: "extended han ideograph", text: "a", start: 1, end: 1, insert: "𠀀",
			want: " 𠀀", wantCaret: 2,
		},
		{
			name: "compatibility ideograph", text: "", insert: "豈a",
			want: "豈 a", wantCaret: -1,
		},
		{
			name: "selection replaced by Latin", text: "打开abc测试", start: 2, end: 5, insert: "xyz",
			want: " xyz ", wantCaret: 4,
		},
		{
			name: "selection replaced by Han", text: "x中y", start: 1, end: 2, insert: "文",
			want: " 文 ", wantCaret: 2,
		},
		{
			name: "selection replaced after Han", text: "中文abc", start: 2, end: 5, insert: "def",
			want: " def", wantCaret: 4,
		},
		{
			name: "selection replaced after space", text: "中文 abc", start: 3, end: 6, insert: "def",
			want: "def", wantCaret: 3,
		},
		{
			name: "selection replaced by space", text: "中abc文", start: 1, end: 4, insert: " ",
			want: " ", wantCaret: 1,
		},
		{
			name: "empty insert", text: "中文", start: 1, end: 2, insert: "",
			want: "", wantCaret: 0,
		},
		{
			name: "empty text and insert", text: "", start: 0, end: 0, insert: "",
			want: "", wantCaret: 0,
		},
		{
			name: "clamped range", text: "中", start: 9, end: 12, insert: "a",
			want: " a", wantCaret: 2,
		},
		// Code blocks and spans.
		{
			name: "inline code span untouched", text: "看 `中文` 的",
			start: 5, end: 5, insert: "a", // after 文, inside the span
			want: "a", wantCaret: 1,
		},
		{
			name: "inline code span untouched before Han", text: "看 `中文a` 的",
			start: 4, end: 4, insert: "b", // after 中, before 文
			want: "b", wantCaret: 1,
		},
		{
			name: "after inline code span is skipped", text: "`x`中", start: 4, end: 4, insert: "a",
			want: "a", wantCaret: 1,
		},
		{
			name: "escaped backtick is skipped", text: "\\`中文", start: 4, end: 4, insert: "a",
			want: "a", wantCaret: 1,
		},
		{
			name: "double backtick span with a single backtick inside", text: "``中`文``",
			start: 5, end: 5, insert: "a", // after 文, before closing ``
			want: "a", wantCaret: 1,
		},
		{
			name: "fenced code block untouched", text: "```\n中文\n```\n",
			start: 6, end: 6, insert: "a", // after 文 inside the fence
			want: "a", wantCaret: 1,
		},
		{
			name: "after fenced code block is skipped", text: "```\n中文\n```\n中",
			start: 12, end: 12, insert: "a",
			want: "a", wantCaret: 1,
		},
		{
			name: "tilde fence untouched", text: "~~~\n中文\n~~~",
			start: 6, end: 6, insert: "a",
			want: "a", wantCaret: 1,
		},
		{
			name: "fence with info string untouched", text: "```go\n中文",
			start: 9, end: 9, insert: "a",
			want: "a", wantCaret: 1,
		},
		{
			name: "unclosed fence untouched", text: "```\n中",
			start: 6, end: 6, insert: "a",
			want: "a", wantCaret: 1,
		},
		{
			name: "text after a fence is skipped", text: "```\n`中\n```\na文",
			start: 15, end: 15, insert: "b",
			want: "b", wantCaret: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, caret := panguCommit(tc.text, tc.start, tc.end, tc.insert)
			if got != tc.want {
				t.Fatalf("panguCommit(%q, %d, %d, %q) = %q, want %q", tc.text, tc.start, tc.end, tc.insert, got, tc.want)
			}
			wantCaret := tc.wantCaret
			if wantCaret < 0 {
				wantCaret = utf8.RuneCountInString(tc.want)
			}
			if caret != wantCaret {
				t.Fatalf("caret = %d, want %d", caret, wantCaret)
			}
		})
	}
}

// A fence inside a blockquote or a list item, and prose after it, are
// skipped.
func TestPanguFencesInContainers(t *testing.T) {
	for _, tc := range []struct {
		name  string
		text  string
		after string
	}{
		{"blockquote", "> ```\n> 中文\n> ```\n", "文"},
		{"nested blockquote", "> > ```\n> > 中文\n> > ```\n", "文"},
		{"bullet list", "- ```\n  中文\n  ```\n", "文"},
		{"ordered list", "1. ```\n   中文\n   ```\n", "文"},
		{"blockquote in list", "- > ~~~\n  > 中文\n  > ~~~\n", "文"},
		{"list in blockquote", "> - ```\n>   中文\n>   ```\n", "文"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pos := panguAfter(t, tc.text, tc.after)
			if got, caret := panguCommit(tc.text, pos, pos, "a"); got != "a" || caret != 1 {
				t.Fatalf("inside fence: got %q caret %d, want %q at 1", got, caret, "a")
			}
		})
	}
	for _, tc := range []struct {
		name string
		text string
	}{
		{"after blockquote fence", "> ```\n> 中文\n> ```\n中"},
		{"after bullet list fence", "- ```\n  中文\n  ```\n中"},
		{"after ordered list fence", "1. ~~~\n   中文\n   ~~~\n中"},
		{"after nested container fence", "> - ```\n>   中文\n>   ```\n中"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pos := utf8.RuneCountInString(tc.text)
			if got, caret := panguCommit(tc.text, pos, pos, "a"); got != "a" || caret != 1 {
				t.Fatalf("after fence: got %q caret %d, want %q at 1", got, caret, "a")
			}
		})
	}
}

// Inline code spans end with their paragraph, so an unmatched backtick does
// not disable spacing in the paragraphs after it.
func TestPanguCodeSpanAcrossParagraph(t *testing.T) {
	for _, text := range []string{
		"`abc\n\n中",
		"> `abc\n>\n> 中",
		"- `abc\n\n  中",
	} {
		pos := utf8.RuneCountInString(text)
		if got, caret := panguCommit(text, pos, pos, "a"); got != " a" || caret != 2 {
			t.Errorf("panguCommit(%q) = %q at %d, want %q at 2", text, got, caret, " a")
		}
	}
	// A code span over two lines of one paragraph is still code.
	text := "`中\n文`"
	for _, after := range []string{"中", "文"} {
		pos := panguAfter(t, text, after)
		if got, caret := panguCommit(text, pos, pos, "a"); got != "a" || caret != 1 {
			t.Errorf("inside multiline code span after %q: got %q at %d, want %q at 1", after, got, caret, "a")
		}
	}
}

// A multi-character commit that itself introduces a code span or fence is
// left alone.
func TestPanguCommitIntroducesCode(t *testing.T) {
	if got, caret := panguCommit("", 0, 0, "`中文abc`"); got != "`中文abc`" || caret != 7 {
		t.Errorf("inline code commit = %q at %d, want %q at 7", got, caret, "`中文abc`")
	}
	if got, caret := panguCommit("", 0, 0, "```\n中文abc\n```"); got != "```\n中文abc\n```" {
		t.Errorf("fenced code commit = %q at %d, want unchanged", got, caret)
	}
	if got, _ := panguCommit("", 0, 0, "中文`abc`中文abc"); got != "中文`abc`中文abc" {
		t.Errorf("commit with code and prose = %q, want unchanged", got)
	}
	if got, _ := panguCommit("", 0, 0, "    中文abc"); got != "    中文abc" {
		t.Errorf("indented code commit = %q, want unchanged", got)
	}
	if got, _ := panguCommit("", 0, 0, "\t中文abc"); got != "\t中文abc" {
		t.Errorf("tab indented code commit = %q, want unchanged", got)
	}
	if got, _ := panguCommit("", 0, 0, "> ```\n> 中文abc\n> ```"); got != "> ```\n> 中文abc\n> ```" {
		t.Errorf("blockquoted fence commit = %q, want unchanged", got)
	}
	if got, _ := panguCommit("", 0, 0, "- ```\n  中文abc\n  ```"); got != "- ```\n  中文abc\n  ```" {
		t.Errorf("list fence commit = %q, want unchanged", got)
	}
	// Text typed before an existing closing backtick joins the span the
	// edit completes, so its boundaries are inside code too.
	if got, _ := panguCommit("`", 1, 1, "中文abc`"); got != "中文abc`" {
		t.Errorf("commit closing a span = %q, want %q", got, "中文abc`")
	}
	if got, _ := panguCommit("`中文", 3, 3, "abc`"); got != "abc`" {
		t.Errorf("commit closing existing span = %q, want %q", got, "abc`")
	}
	if got, _ := panguCommit("`x`中文", 6, 6, "abc"); got != "abc" {
		t.Errorf("commit in block with code = %q, want %q", got, "abc")
	}
}

// Replacing a selection across paragraphs computes the boundary from the
// text left after the edit, and still skips code that remains.
func TestPanguSelectionAcrossParagraphs(t *testing.T) {
	if got, caret := panguCommit("中\n第一段", 1, 5, "a"); got != " a" || caret != 2 {
		t.Fatalf("multi-paragraph selection = %q at %d, want %q at 2", got, caret, " a")
	}
	if got, caret := panguCommit("中\n`x`", 1, 3, "a"); got != "a" || caret != 1 {
		t.Fatalf("selection before code = %q at %d, want %q at 1", got, caret, "a")
	}
}

// Literal fence-like lines inside open code, indented or with container
// markers, never make the guard treat code as prose.
func TestPanguLiteralFenceLikeCode(t *testing.T) {
	text := "- ```\n  中文\n  - ```\n  中文"
	pos := utf8.RuneCountInString(text)
	if got, caret := panguCommit(text, pos, pos, "a"); got != "a" || caret != 1 {
		t.Fatalf("after literal fence-like line: got %q at %d, want %q at 1", got, caret, "a")
	}
	text = "- ```\n  中文\n  - ```\n  ```\n  中文"
	pos = utf8.RuneCountInString(text)
	if got, caret := panguCommit(text, pos, pos, "a"); got != "a" || caret != 1 {
		t.Fatalf("after real closing fence: got %q at %d, want %q at 1", got, caret, "a")
	}
	text = "> ```\n>   > ```\n>  中文"
	pos = utf8.RuneCountInString(text)
	if got, caret := panguCommit(text, pos, pos, "a"); got != "a" || caret != 1 {
		t.Fatalf("after literal blockquote fence-like line: got %q at %d, want %q at 1", got, caret, "a")
	}
	for _, text := range []string{
		"- ```\n  中文\n    ```\n  中文",
		"> ```\n>     ```\n> 中文",
		"```\n     ```\n中文",
	} {
		pos = utf8.RuneCountInString(text)
		if got, caret := panguCommit(text, pos, pos, "a"); got != "a" || caret != 1 {
			t.Errorf("after indented fence-like line in %q: got %q at %d, want %q at 1", text, got, caret, "a")
		}
	}
}

// An unmatched backtick does not carry over a list item, heading or
// thematic break into the next block.
func TestPanguCodeSpanAcrossBlocks(t *testing.T) {
	for _, text := range []string{
		"- `abc\n- 中",
		"# `abc\n中",
		"`abc\n---\n中",
	} {
		pos := utf8.RuneCountInString(text)
		if got, caret := panguCommit(text, pos, pos, "a"); got != " a" || caret != 2 {
			t.Errorf("panguCommit(%q) = %q at %d, want %q at 2", text, got, caret, " a")
		}
	}
	// A code span may still span lines within one list item paragraph.
	text := "- `中\n  文`"
	for _, after := range []string{"中", "文"} {
		pos := panguAfter(t, text, after)
		if got, caret := panguCommit(text, pos, pos, "a"); got != "a" || caret != 1 {
			t.Errorf("inside list item code span after %q: got %q at %d, want %q at 1", after, got, caret, "a")
		}
	}
}

// The conservative guard skips anything that may be code and still spaces
// confidently plain prose.
func TestPanguConservativeGuard(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
	}{
		{"indented code spaces", "    中文"},
		{"indented code tab", "\t中文"},
		{"indented code in blockquote", ">     中文"},
		{"indented code in list", "-     中文"},
		{"tilde in block", "a~中"},
		{"backtick in block", "中文 `code` 中文"},
		{"literal fence-like line in list fence", "- ```\n  中文\n    ```\n  中文"},
		{"literal fence-like line in blockquote fence", "> ```\n>     ```\n> 中文"},
		{"unmatched backtick before interrupting fence", "`abc\n```\n中文"},
		{"unmatched backtick before list fence", "- `abc\n  ```\n  中文"},
		{"unmatched backtick before blockquote fence", "> `abc\n> ```\n> 中文"},
		{"lazy blockquote continuation", "> `中文\n中"},
		{"lazy blockquote continuation code span", "> `中文\n文`中"},
		{"blockquote depth increase", "> `中文\n> > 中"},
		{"blockquote depth decrease", "> > `中文\n> 中"},
		{"unclosed fence in list item", "- ```\n  中文\n\n  中文"},
		{"unclosed fence above list item", "- ```\n  中文\n\n- 中"},
		{"unclosed fence in list item before next item", "- ```\n  中文\n- 中"},
		{"text after closed fence", "```\n中文\n```\n中文"},
		{"text after inline code", "`x`中"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pos := utf8.RuneCountInString(tc.text)
			got, caret := panguCommit(tc.text, pos, pos, "a")
			if got != "a" || caret != 1 {
				t.Fatalf("panguCommit(%q) = %q at %d, want %q at 1", tc.text, got, caret, "a")
			}
		})
	}
	// Replacing a selection inside an inline code span is skipped too.
	if got, caret := panguCommit("`中文abc`", 1, 3, "x"); got != "x" || caret != 1 {
		t.Fatalf("selection in inline code = %q at %d, want %q at 1", got, caret, "x")
	}
	// Text typed into a block whose preceding line has an unmatched backtick
	// and a following paragraph-interrupting fence is skipped.
	if got, caret := panguCommit("`abc\n```\n中文", 4, 4, "中"); got != "中" || caret != 1 {
		t.Fatalf("typing after unmatched backtick = %q at %d, want %q at 1", got, caret, "中")
	}
	// Lines that look like block starts but cannot interrupt a paragraph
	// stay in the paragraph, so the code span still covers the insert.
	for _, tc := range []struct {
		name, text, after string
	}{
		{"indented heading-like line in code span", "`abc\n    # 中\nbar`", "中"},
		{"ordered list not starting at one in code span", "`abc\n2. 中\nbar`", "中"},
		{"empty list item in code span", "`abc\n- \n中\nbar`", "中"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pos := panguAfter(t, tc.text, tc.after)
			if got, caret := panguCommit(tc.text, pos, pos, "a"); got != "a" || caret != 1 {
				t.Fatalf("panguCommit(%q) = %q at %d, want %q at 1", tc.text, got, caret, "a")
			}
		})
	}
	// Confidently plain prose still gets spaces.
	for _, tc := range []struct {
		name string
		text string
	}{
		{"plain", "中"},
		{"plain list item", "- 中"},
		{"plain blockquote", "> 中"},
		{"three-space indent is prose", "   中"},
		{"after heading", "# 标题\n中"},
		{"after blank line with backtick", "`abc\n\n中"},
		{"after blank line with tilde", "a~b\n\n中"},
		{"after blockquote blank line", "> `abc\n>\n> 中"},
		{"after thematic break", "`abc\n---\n中"},
		{"after non-empty list item with unmatched backtick", "- `abc\n- 中"},
		{"after heading with unmatched backtick", "# `abc\n中"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pos := utf8.RuneCountInString(tc.text)
			got, caret := panguCommit(tc.text, pos, pos, "a")
			if got != " a" || caret != 2 {
				t.Fatalf("panguCommit(%q) = %q at %d, want %q at 2", tc.text, got, caret, " a")
			}
		})
	}
}

func panguAfter(t *testing.T, text, sub string) int {
	t.Helper()
	i := strings.Index(text, sub)
	if i < 0 {
		t.Fatalf("%q does not contain %q", text, sub)
	}
	return utf8.RuneCountInString(text[:i+len(sub)])
}
