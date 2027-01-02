package parser

import (
	"strings"
	"testing"
)

// One reply mixes local paths written with spaces, without spaces and
// with %20. In the first three the entire Markdown used to show as text.
func TestFileLinksInReply(t *testing.T) {
	const root = "file:///Users/me/notes/"
	const docs = root + "计划、记录与归档/"
	tests := []struct{ label, dest string }{
		{"示例项目与 AI 工具", root + "示例项目与 AI 工具"},
		{"季度计划", docs + "2026-09-10 季度 计划 梳理（草稿）.md"},
		{"设计评审记录", docs + "2026-05-02 设计评审（归档）.md"},
		{"每日笔记", "file:///Users/me/notes/2026-12-07.md"},
		{"界面／布局 框架", "file:///Users/me/Cloud%20Docs/界面／布局%20框架.md"},
		{"交互 方案.html", "file:///Users/me/App%20Data/交互%20方案.html"},
	}
	var links, labels []string
	for _, tc := range tests {
		links = append(links, "["+tc.label+"]("+tc.dest+")")
		labels = append(labels, tc.label)
	}
	d := Parse("包括（" + strings.Join(links, "、") + "）等。")
	in := d.Inlines(1)
	if got, want := PlainText(in), "包括（"+strings.Join(labels, "、")+"）等。"; got != want {
		t.Errorf("visible text = %q, want %q", got, want)
	}
	count := 0
	for _, n := range in {
		if n.Kind == Link {
			if count >= len(tests) || n.Dest != tests[count].dest {
				t.Errorf("link %d = %q", count, n.Dest)
			}
			count++
		}
	}
	if count != len(tests) {
		t.Errorf("got %d links, want %d", count, len(tests))
	}
}

func TestFileLinkSpaces(t *testing.T) {
	for _, tc := range []struct {
		src, dest, title string
		kind             InlineKind
	}{
		{`[a](file:///tmp/My%20Doc (part (1 2)).md#L10-L20)`, "file:///tmp/My%20Doc (part (1 2)).md#L10-L20", "", Link},
		{`[a](file:///tmp/dir (1)/a  b.md  )`, "file:///tmp/dir (1)/a  b.md", "", Link},
		{`[a](file:///tmp/My \(draft\).md)`, "file:///tmp/My (draft).md", "", Link},
		{`![a](file:///C:/My Photos/图 (2).png "caption")`, "file:///C:/My Photos/图 (2).png", "caption", Image},
		{`[a](file:///tmp/a b.md 'title')`, "file:///tmp/a b.md", "title", Link},
		{`[a](file:///tmp/a.md (title))`, "file:///tmp/a.md", "title", Link},
		{`[a](file:///tmp/a b.md (a title))`, "file:///tmp/a b.md", "a title", Link},
		{`[a](file:///tmp/a b.md "a ) title")`, "file:///tmp/a b.md", "a ) title", Link},
		{`[a](<file:///tmp/My Folder (2)>)`, "file:///tmp/My Folder (2)", "", Link},
		{`[a](<file:///tmp/a b.md> "title")`, "file:///tmp/a b.md", "title", Link},
		{`[a](url "title")`, "url", "title", Link},
		{`[a](url 'title')`, "url", "title", Link},
		{`[a](url (title))`, "url", "title", Link},
	} {
		d := Parse(tc.src)
		in := d.Inlines(1)
		if len(in) != 2 || in[0].Kind != tc.kind || in[0].Dest != tc.dest || in[0].Title != tc.title ||
			in[0].End != len(tc.src) || PlainText(in) != "a" {
			t.Errorf("%s: got %+v", tc.src, in)
		}
	}
	for _, src := range []string{
		"[a](not a url)", "[a](https://example.org/a b)", "[a](/tmp/a b)", "[a](file:///tmp/a b",
		"[a](file://host/tmp/a b)", "`[a](file:///tmp/a b)`",
		"[a](file:///tmp/a\tb)", "[a](file:///tmp/a\nb)", "[a](file:///tmp/a (b.md)",
	} {
		for _, n := range Parse(src).Inlines(1) {
			if n.Kind == Link && !n.Auto {
				t.Errorf("%q became an inline link to %q", src, n.Dest)
			}
		}
	}
	const src = "[a](file:///tmp/a b)"
	strict := New(0)
	strict.Set(src)
	if got := PlainText(strict.Inlines(1)); got != src {
		t.Errorf("CommonMark: got %q, want %q", got, src)
	}
	if got := Parse("[a](file:///tmp/a%20b c.md#L3)").HTML(); !strings.Contains(got, `href="file:///tmp/a%20b%20c.md#L3"`) {
		t.Errorf("HTML escaped the link incorrectly: %s", got)
	}
	if got := Parse("[a][id]\n\n[id]: file:///tmp/a b").HTML(); strings.Contains(got, "<a ") {
		t.Errorf("reference definition accepted spaces: %s", got)
	}
}

func TestFileLinkSpacesStreaming(t *testing.T) {
	const dest = "file:///tmp/My%20Files/测试 (1 2)/报告（草稿）.md#L10-L20"
	for _, kind := range []InlineKind{Link, Image} {
		d := New(Default)
		d.SetStreaming(true)
		if kind == Image {
			d.Append("!")
		}
		d.Append("[报告](")
		for _, r := range dest {
			d.Append(string(r))
			in := d.Inlines(1)
			if len(in) != 2 || in[0].Kind != kind || !in[0].Pending || PlainText(in) != "报告" {
				t.Fatalf("%q: expected pending %s, got %+v", d.Source(), kind, in)
			}
		}
		d.Append(")。")
		for _, streaming := range []bool{true, false} {
			d.SetStreaming(streaming)
			in := d.Inlines(1)
			if len(in) != 3 || in[0].Kind != kind || in[0].Pending || in[0].Dest != dest || PlainText(in) != "报告。" {
				t.Errorf("streaming=%t: got %+v", streaming, in)
			}
		}
	}
}
