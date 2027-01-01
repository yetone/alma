package compaction

import (
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func whPart(t *testing.T, typ, key, html string) *jsonx.Object {
	t.Helper()
	in := jsonx.NewObject()
	in.Set("title", "Sales")
	in.Set("html", html)
	p := tcToolPart("w1", "ok")
	p.Set("type", typ)
	p.Set("toolName", "widgetRenderer")
	p.Set(key, in)
	return p
}

// The same cases as electron/widget-history.test.ts.
func TestWithoutLargeWidgetHTML(t *testing.T) {
	for _, c := range []struct {
		name, typ, key, html string
		omitted              bool
	}{
		{"small", "tool-widgetRenderer", "input", "<p>v1</p>", false},
		{"under the limit", "tool-widgetRenderer", "input", strings.Repeat("x", 40_000), false},
		{"over it once escaped", "tool-widgetRenderer", "input", strings.Repeat(`"`, 40_000), true},
		{"CJK counts characters, not bytes", "tool-widgetRenderer", "input", strings.Repeat("字", 40_000), false},
		{"dynamic tool", "dynamic-tool", "input", strings.Repeat("x", 80_000), true},
		{"failed call", "tool-widgetRenderer", "rawInput", strings.Repeat("x", 80_000), true},
		{"another tool", "tool-Write", "input", strings.Repeat("x", 80_000), false},
	} {
		p := whPart(t, c.typ, c.key, c.html)
		before := jsonx.MarshalString(p)
		out, changed := WithoutLargeWidgetHTML([]any{p})
		if changed != c.omitted {
			t.Errorf("%s: changed %v", c.name, changed)
			continue
		}
		if jsonx.MarshalString(p) != before {
			t.Errorf("%s: the stored part changed", c.name)
		}
		if !changed {
			if out[0] != any(p) {
				t.Errorf("%s: a new part", c.name)
			}
			continue
		}
		in := out[0].(*jsonx.Object).Val(c.key).(*jsonx.Object)
		if in.Val("title") != "Sales" || in.Val("html") != omittedWidgetHTMLNote(len(c.html), "w1") {
			t.Errorf("%s: %s", c.name, jsonx.MarshalString(in))
		}
	}
}

// The note is widget-history.ts's, character for character: Node and Go
// build the same request (electron/widget-history.test.ts has the same text).
func TestOmittedWidgetHTMLNote(t *testing.T) {
	const want = "[Widget HTML left out of the history to save context: 70000 chars. The user still sees the widget in full. To read or change it, take the HTML of tool call w1 from `alma thread messages \"$ALMA_THREAD_ID\" --json` (add a limit and --offset for older messages), saved to a file. Never send this note as a widget's html.]"
	if got := omittedWidgetHTMLNote(70000, "w1"); got != want {
		t.Errorf("got %s", got)
	}
}
