package compaction

// A large widget's HTML left out of the replayed history: the Go port of
// electron/widget-history.ts. widgetRenderer's input is the page itself, so
// every later request carried it again as the call's arguments; one card of
// 1.1 million characters was over the 1,048,576 a provider takes in one
// string, and no later message in the thread got an answer. The model reads
// a note in its place; the stored message is not touched.

import (
	"strconv"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// widgetInputMaxChars is WIDGET_INPUT_MAX_CHARS: the longest arguments a
// replayed widget keeps whole, in UTF-16 units of their JSON.
const widgetInputMaxChars = 64 * 1024

// omittedWidgetHTMLNote is omittedWidgetHtmlNote.
func omittedWidgetHTMLNote(chars int, toolCallID string) string {
	return "[Widget HTML left out of the history to save context: " + strconv.Itoa(chars) +
		" chars. The user still sees the widget in full. To read or change it, take the HTML of tool call " + toolCallID +
		" from `alma thread messages \"$ALMA_THREAD_ID\" --json` (add a limit and --offset for older messages), saved to a file." +
		" Never send this note as a widget's html.]"
}

// WithoutLargeWidgetHTML is withoutLargeWidgetHtml over one assistant
// message's parts: a new slice when one changed (true), else parts itself.
func WithoutLargeWidgetHTML(parts []any) ([]any, bool) {
	var out []any
	for i, part := range parts {
		p, ok := part.(*jsonx.Object)
		if !ok || p == nil {
			continue
		}
		if t := p.Val("type"); t != "tool-widgetRenderer" && !(t == "dynamic-tool" && p.Val("toolName") == "widgetRenderer") {
			continue
		}
		next := p
		// A call that failed validation has its input in rawInput.
		for _, key := range []string{"input", "rawInput"} {
			input, ok := p.Val(key).(*jsonx.Object)
			if !ok || input == nil {
				continue
			}
			html, ok := input.Val("html").(string)
			if !ok || jsLen(jsonx.MarshalString(input)) <= widgetInputMaxChars {
				continue
			}
			id, _ := p.Val("toolCallId").(string)
			input = input.Clone()
			input.Set("html", omittedWidgetHTMLNote(jsLen(html), id))
			if next == p {
				next = p.Clone()
			}
			next.Set(key, input)
		}
		if next == p {
			continue
		}
		if out == nil {
			out = append([]any(nil), parts...)
		}
		out[i] = next
	}
	if out == nil {
		return parts, false
	}
	return out, true
}
