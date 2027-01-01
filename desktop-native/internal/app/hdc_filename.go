package app

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// An agent names a file it made by its whole path, because in a terminal
// that is the only way to point at one. Here the path is a link, so the text
// says what a person would: the file's name, with its icon. The path is under
// the pointer, in the menu, and in what a copy of the reply gives. Code keeps
// its path: where it is is what is being said.

// hdcFileNamed is whether a link to dest is written as the file's name.
func hdcFileNamed(dest string) bool { return hdcNamedFile(dest) != "" }

// hdcNamedFile is the path of the file dest links to when it is one to call
// by its name, or "".
func hdcNamedFile(dest string) string {
	if !strings.HasPrefix(dest, hdcFileScheme) && !strings.HasPrefix(dest, "file://") {
		return ""
	}
	p, line, _, ok := hdcLinkLoc(dest)
	if !ok || p == "" || line > 0 {
		return ""
	}
	switch kind := msgFileKind(p); kind {
	case "image", "document", "html", "json", "yaml", "toml":
		if !rcIsAbs(p) && !fileLinkHomeRel(p) {
			return "" // docs/plan.md is a place in the project
		}
		if kind != "image" && !hdcDeliverable(p, "") {
			return ""
		}
	default:
		if !hdcDeliverable(p, "") {
			return ""
		}
	}
	return p
}

// hdcFileLinkLabel is Options.LinkLabel in an agent's reply.
func hdcFileLinkLabel(dest, text string) string {
	p := hdcNamedFile(dest)
	if p == "" {
		return msgLinkLabel(dest, text)
	}
	name := rcBase(p)
	if !strings.ContainsAny(text, `/\`) || rcBase(strings.TrimSpace(text)) != name {
		return "" // the agent's own words for it
	}
	switch strings.ToLower(strings.TrimSuffix(name, "."+msgExt(name))) {
	case "readme", "index", "skill", "changelog", "main": // says nothing by itself
		if dir := rcBase(hdcDirName(p)); dir != "" && dir != "." && dir != "/" {
			return dir + "/" + name
		}
	}
	return name
}

// hdcFileLinkIcon is Options.LinkIcon there: the file's icon, or what next
// has for the link.
func hdcFileLinkIcon(ink ui.Color, next func(dest string, size float32) (markdown.InlineObject, bool)) func(dest string, size float32) (markdown.InlineObject, bool) {
	type key struct {
		icon *ui.SVG
		size float32
	}
	objs := map[key]markdown.InlineObject{}
	return func(dest string, size float32) (markdown.InlineObject, bool) {
		path := hdcNamedFile(dest)
		if path == "" {
			if next == nil {
				return markdown.InlineObject{}, false
			}
			return next(dest, size)
		}
		k := key{replyFileGlyph(path, false), size}
		if o, ok := objs[k]; ok {
			return o, true
		}
		g := size * .96
		o := markdown.InlineObject{Width: g + .3*size, Height: g - .13*size, Depth: .13 * size, Draw: func(p *ui.Painter, r ui.Rect) {
			p.Icon(k.icon, ui.Rect{X: r.X, Y: r.Y + r.H - g, W: g, H: g}, ink)
		}}
		objs[k] = o
		return o, true
	}
}
