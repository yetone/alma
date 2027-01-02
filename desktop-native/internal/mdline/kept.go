package mdline

import "strings"

// keptItem is a list item in the middle of a line, after the words over the
// list.
var keptItem = strings.NewReplacer("** - ", "**\n- ", ": - ", ":\n- ", "： - ", "：\n- ")

// Kept is a line that was put together, and cut at its end, with its marks:
// what an inbox row was before its words were plain.
func Kept(s string) string {
	body, cut := strings.CutSuffix(s, "…")
	out := line(keptItem.Replace(body), true, cut)
	if cut && out != "" {
		out += "…"
	}
	return out
}
