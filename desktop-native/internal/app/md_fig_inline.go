package app

// Inline Markdown conveniences: commit chips, file-location glyphs,
// hex swatches, inference/severity pills and click-to-copy code spans.

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const commitScheme = "alma-commit:"

func isCommitHash(code string) bool {
	if len(code) < 7 || len(code) > 40 {
		return false
	}
	digit, letter := false, false
	for i := 0; i < len(code); i++ {
		c := code[i]
		switch {
		case c >= '0' && c <= '9':
			digit = true
		case c >= 'a' && c <= 'f':
			letter = true
		default:
			return false
		}
	}
	return digit && letter
}

func isFileLocation(code string) bool {
	if code == "" || strings.Contains(code, "://") || strings.HasPrefix(strings.ToLower(code), "www.") {
		return false
	}
	at, slash := 0, false
	switch {
	case strings.HasPrefix(code, "/"):
		at, slash = 1, true
	case strings.HasPrefix(code, "~/"):
		at, slash = 2, true
	default:
		for strings.HasPrefix(code[at:], "./") || strings.HasPrefix(code[at:], "../") {
			if strings.HasPrefix(code[at:], "../") {
				at += 3
			} else {
				at += 2
			}
			slash = true
		}
	}
	segment := at
	for at < len(code) {
		start := at
		for at < len(code) && pathByte(code[at]) {
			at++
		}
		if at == start {
			return false
		}
		segment = start
		if at < len(code) && code[at] == '/' && at+1 < len(code) && pathByte(code[at+1]) {
			at++
			slash = true
			continue
		}
		break
	}
	name := code[segment:at]
	ext := false
	if dot := strings.LastIndexByte(name, '.'); dot > 0 {
		e := name[dot+1:]
		if len(e) >= 1 && len(e) <= 12 && isASCIIAlpha(e[0]) {
			ext = true
			for i := 1; i < len(e); i++ {
				if !isASCIIAlpha(e[i]) && (e[i] < '0' || e[i] > '9') {
					ext = false
					break
				}
			}
		}
	}
	if !slash && !ext {
		return false
	}
	if at >= len(code) || code[at] != ':' {
		return false
	}
	pathEnd := at
	if tsBareDomain.MatchString(code[:pathEnd]) {
		return false
	}
	at++
	line, n, ok := locationNumber(code, at)
	if !ok || line < 1 {
		return false
	}
	at += n
	if at < len(code) && code[at] == ':' {
		if _, n, ok := locationNumber(code, at+1); ok {
			at += 1 + n
		}
	} else if at < len(code) && (code[at] == '-' || strings.HasPrefix(code[at:], "–")) {
		step := 1
		if strings.HasPrefix(code[at:], "–") {
			step = len("–")
		}
		if _, n, ok := locationNumber(code, at+step); ok {
			at += step + n
		}
	}
	return at == len(code)
}

func pathByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
		strings.IndexByte("_.@+-", c) >= 0
}

func isASCIIAlpha(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

func locationNumber(s string, at int) (int, int, bool) {
	n := 0
	for at+n < len(s) && s[at+n] >= '0' && s[at+n] <= '9' && n < 8 {
		n++
	}
	if n == 0 || n > 7 {
		return 0, 0, false
	}
	v, err := strconv.Atoi(s[at : at+n])
	if err != nil {
		return 0, 0, false
	}
	return v, n, true
}

func hexColor(code string) (ui.Color, bool) {
	s := strings.TrimSpace(code)
	if len(s) != 4 && len(s) != 7 && len(s) != 9 || s[0] != '#' {
		return ui.Color{}, false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return ui.Color{}, false
		}
	}
	if len(s) == 4 {
		s = "#" + string([]byte{s[1], s[1], s[2], s[2], s[3], s[3]})
	}
	return ui.Hex(s), true
}

func mdInlineOptions(p *theme.Palette, o *markdown.Options) {
	o.CommitLink = func(code string) string {
		if isCommitHash(code) {
			return commitScheme + code
		}
		return ""
	}
	o.CodePrefix = func(code, dest string, size float32) (markdown.InlineObject, bool) {
		if col, ok := hexColor(code); ok {
			s := size * 0.84
			return markdown.InlineObject{
				Width: s + 3, Height: s,
				Draw: func(pa *ui.Painter, r ui.Rect) {
					sw := ui.Rect{X: r.X, Y: r.Y, W: s, H: s}
					pa.Fill(sw, col, s*0.5)
					pa.Stroke(sw, p.Foreground.Alpha(0.24), s*0.5, 1)
				},
			}, true
		}
		if strings.HasPrefix(dest, commitScheme) || dest == "" && isCommitHash(code) {
			s := size * 0.92
			accent := seriesColors(p)[0]
			return markdown.InlineObject{
				Width: s + 3, Height: s,
				Draw: func(pa *ui.Painter, r ui.Rect) {
					pa.Icon(icCommit, ui.Rect{X: r.X, Y: r.Y, W: s, H: s}, accent)
				},
			}, true
		}
		if isFileLocation(code) {
			s := size * 0.9
			return markdown.InlineObject{
				Width: s + 3, Height: s,
				Draw: func(pa *ui.Painter, r ui.Rect) {
					pa.Icon(icFile, ui.Rect{X: r.X, Y: r.Y, W: s, H: s}, p.MutedForeground)
				},
			}, true
		}
		return markdown.InlineObject{}, false
	}
	o.Badge = func(tag, note string, size float32) (ui.Span, bool) {
		if strings.EqualFold(tag, "INFERENCE") {
			tone := seriesColors(p)[6] // validated violet slot
			return ui.Span{
				Text: "INFERENCE", Font: theme.FontMono, Size: size * 0.78, Weight: 600,
				Color: tone, Background: tone.Alpha(0.13), Radius: 6, BackgroundPadding: 3,
			}, true
		}
		if note != "" {
			return ui.Span{}, false
		}
		tone := ui.Color{}
		switch strings.ToLower(tag) {
		case "high":
			tone = figDanger(p)
		case "medium":
			tone = figWarning(p)
		case "low":
			tone = figSuccess(p)
		default:
			return ui.Span{}, false
		}
		return ui.Span{
			Text: tag, Font: theme.FontMono, Size: size * 0.80, Weight: 600,
			Color: tone, Background: tone.Alpha(0.14), Radius: 6, BackgroundPadding: 3,
		}, true
	}
	o.CopyCode = true
}
