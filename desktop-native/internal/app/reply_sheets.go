package app

import (
	"encoding/json"
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A file a reply hands over is shown as itself: its first page as a small
// sheet of paper, a picture as the picture. The computer that has the file
// draws the page (server-go/internal/fileface); notes and data are set here,
// from their first lines, because Quick Look follows the dark mode and would
// print them on black paper.
//
// One file stands with its name and what was said of it at its side, the way
// a work hangs beside its label. Several stand on a shelf, each over its
// label, bottom edges level. A file whose page can't be shown (an archive, an
// installer, a computer that can't draw it) is a quiet line (reply_rows.go).

const (
	sheetH      = 160 // the height of a page
	sheetSmallH = 120 // and among several, each with something said of it
	sheetMinH   = 108 // and on a shelf in a narrow window
	sheetGap    = 24
	sheetCellW  = 84 // the narrowest a label under a sheet gets
	sheetMax    = 8  // more than these are lines
	sheetA4     = 210. / 297
	sheetEase   = 160 * time.Millisecond
)

// replyFile is a file as a reply shows it.
type replyFile struct {
	item    replyItem // the line that stands in for it when it has no face
	run     func()    // a click on it
	path    string
	chat    string // the herdr chat whose computer has it, "" for this client's own server
	face    string // where its first page, or the picture it is, comes from
	picture bool   // face is the file itself
	text    string // where its first lines come from, for a note
	local   bool   // on this computer: it can be dragged out
	size    int64  // 0 when not known
}

// sheetPages are the files a server can draw the first page of; which of
// them it really does depends on its system (fileface.Can).
const sheetPages = " pdf doc docx xls xlsx ppt pptx key pages numbers rtf odt csv tsv epub psd ai eps mp4 mov m4v "

const sheetNotes = " md markdown txt json yaml yml toml "

// sheetAir is what sets a sheet off from the text above it, past the gap
// between the parts of a reply.
const sheetAir = 8

// faceOf sets where f's face comes from; base makes a server path into an
// address on the computer that has the file.
func (f *replyFile) faceOf(base func(path string) string) {
	ext := " " + strings.ToLower(msgExt(f.path)) + " "
	q := herdr.EncodeURIComponent(f.path)
	switch {
	case ext == "  ":
	case msgFileKind(f.path) == "image":
		f.face, f.picture = base("/api/files-abs-binary?path="+q), true
	case strings.Contains(sheetNotes, ext):
		f.text = base("/api/files-abs?maxBytes=4096&path=" + q)
	case strings.Contains(sheetPages, ext):
		f.face = base("/api/files-abs-face?path=" + q)
	}
	if f.local {
		if f.face != "" {
			f.face = hdcImageVersioned(f.face, f.path, "")
		}
		if f.text != "" {
			f.text = hdcImageVersioned(f.text, f.path, "")
		}
	}
	if f.chat != "" {
		for _, u := range []string{f.face, f.text} {
			if u != "" {
				hdcLbChats[u] = f.chat // gwImageClient asks that chat's computer
			}
		}
	}
}

func (f *replyFile) wide() bool {
	switch strings.ToLower(msgExt(f.path)) {
	case "ppt", "pptx", "key", "odp", "mp4", "mov", "m4v":
		return true
	}
	return false
}

func (f *replyFile) video() bool { return !f.picture && f.face != "" && cvIsVideo("", f.path) }

// sheetPeek is the first lines of a file, or that it isn't there.
type sheetPeek struct {
	done, there bool
	at          time.Time
	size        int64
	lines       []sheetLine
}

type sheetState struct {
	peeks map[string]*sheetPeek
	// noFace is what a computer last had no page for, by address and kind
	// of file: such a file is a line from the start, not a blank sheet that
	// then folds up.
	noFace map[string]bool
	room   float32 // how wide the last shelf was
	over   string  // the file whose name in the reply the pointer is on
}

// sheetPointed is told of a file's name in a reply: the pointer on the name
// lifts its sheet below, so it is plain which is which.
func (a *App) sheetPointed(l ui.Element, path string) {
	if l.Hovered() || l.FocusVisible() {
		a.sheets().over = path
	}
}

var sheetStates = map[*App]*sheetState{}

func (a *App) sheets() *sheetState {
	s := sheetStates[a]
	if s == nil {
		s = &sheetState{peeks: map[string]*sheetPeek{}, noFace: map[string]bool{}}
		sheetStates[a] = s
	}
	return s
}

// sheetPeek asks for the first lines of the file at u, once; a file that
// wasn't there is asked for again after a while, as an agent may be about to
// write it.
func (a *App) sheetPeek(u, path string) *sheetPeek {
	s := a.sheets()
	k := s.peeks[u]
	if k != nil && (!k.done || k.there || time.Since(k.at) < 8*time.Second) {
		return k
	}
	client := a.gwImageClient(u)
	if client == nil {
		return &sheetPeek{}
	}
	if k == nil {
		if len(s.peeks) >= 512 {
			clear(s.peeks)
		}
		k = &sheetPeek{}
		s.peeks[u] = k
	}
	k.at = time.Now()
	again := k.done
	k.done = again // known missing until it answers otherwise
	go func() {
		n, lines, there := sheetFetch(a, client, u, path)
		a.update(func() {
			k.done, k.there, k.at, k.size, k.lines = true, there, time.Now(), n, lines
		})
	}()
	return k
}

func sheetFetch(a *App, client *api.Client, u, path string) (int64, []sheetLine, bool) {
	b, _, err := client.GwFetch(a.ctx, u)
	if err != nil {
		return 0, nil, false
	}
	var r struct {
		Content string `json:"content"`
		Size    int64  `json:"size"`
	}
	if json.Unmarshal(b, &r) != nil {
		return 0, nil, false
	}
	var lines []sheetLine
	if strings.Contains(sheetNotes, " "+strings.ToLower(msgExt(path))+" ") {
		lines = sheetLines(r.Content, path)
	}
	return r.Size, lines, true
}

// sheetFace is what is on the paper so far.
type sheetFace struct {
	wait  bool
	src   ui.ImageSource
	w, h  float32 // its own size, or its proportions
	lines []sheetLine
}

// sheetFaceOf is f's face; ok is false when f is told in a line instead.
func (a *App) sheetFaceOf(f *replyFile) (face sheetFace, ok bool) {
	if f.face == "" && f.text == "" {
		return face, false
	}
	face.w, face.h = sheetA4, 1
	if f.wide() {
		face.w = 16. / 9
	}
	s := a.sheets()
	host := f.chat
	if i := strings.IndexByte(host, ':'); i >= 0 {
		host = host[:i]
	}
	kind := host + "|" + strings.ToLower(msgExt(f.path))
	if f.text != "" {
		k := a.sheetPeek(f.text, f.path)
		if k.done && (!k.there || len(k.lines) == 0) {
			return face, false
		}
		if k.size > 0 {
			f.size = k.size
		}
		face.wait, face.lines = !k.done, k.lines
		return face, true
	}
	pic := a.gwThumbFit(f.face, 3.2*sheetH, 2*sheetH)
	switch {
	case pic.failed:
		if !f.picture {
			s.noFace[kind] = true
		}
		return face, false
	case pic.src != nil && pic.w > 0 && pic.h > 0:
		delete(s.noFace, kind)
		face.src, face.w, face.h = pic.src, pic.w, pic.h
		return face, true
	}
	face.wait = true
	likely := !f.local || runtime.GOOS == "darwin" || f.picture || strings.EqualFold(msgExt(f.path), "pdf")
	return face, likely && !s.noFace[kind]
}

// sheetFit is the size a face w by h is drawn at, at most maxH high.
//
// Sheets are as large as each other, not as tall: a slide has the area of the
// page beside it, as paper cut from the same stock would.
func sheetFit(f *replyFile, face sheetFace, maxH float32) (w, h float32) {
	area := maxH * maxH * sheetA4
	k := min(float32(math.Sqrt(float64(area/(face.w*face.h)))), maxH/face.h, 1.6*maxH/face.w)
	if f.picture && face.src != nil {
		k = min(k, 1) // an icon isn't blown up
	}
	return max(face.w*k, 16), max(face.h*k, 16)
}

// replyFiles shows the files a reply hands over.
func (a *App) replyFiles(c *ui.Context, p *theme.Palette, files []replyFile) {
	type shown struct {
		f    *replyFile
		face sheetFace
	}
	var sheets []shown
	var lines []*replyFile
	said := false
	for i := range files {
		f := &files[i]
		if len(sheets) < sheetMax {
			if face, ok := a.sheetFaceOf(f); ok {
				sheets = append(sheets, shown{f, face})
				said = said || f.item.caption != ""
				continue
			}
		}
		lines = append(lines, f)
	}
	ui.Column(c).FillWidth().MinWidth(0).Gap(chatBlock).Children(func() {
		switch {
		case len(sheets) == 1 || said:
			maxH := float32(sheetH)
			if len(sheets) > 1 {
				maxH = sheetSmallH
			}
			var col float32
			for _, s := range sheets {
				w, _ := sheetFit(s.f, s.face, maxH)
				col = max(col, w)
			}
			ui.Column(c.Key("beside")).FillWidth().Margin(sheetAir, 0, 0, 0).Gap(sheetGap).AlignItems(ui.Start).Children(func() {
				for _, s := range sheets {
					a.sheetCell(c.Key(s.f.path), p, s.f, s.face, maxH, col, true)
				}
			})
		case len(sheets) > 1:
			shelf := ui.Row(c.Key("shelf")).FillWidth().Margin(sheetAir, 0, 0, 0).Wrap().AlignItems(ui.Start)
			room := shelf.Bounds().W
			if st := a.sheets(); room > 0 {
				st.room = room
			} else {
				room = st.room // drawn for the first time: as wide as the last one
			}
			// As large as lets them stand side by side.
			maxH, gap := float32(sheetH), float32(sheetGap)
			for ; maxH > sheetMinH && room > 0; maxH -= 4 {
				if maxH < 136 {
					gap = 16
				}
				all := gap * float32(len(sheets)-1)
				for _, s := range sheets {
					w, _ := sheetFit(s.f, s.face, maxH)
					all += max(w, sheetCellW)
				}
				if all <= room {
					break
				}
			}
			var row float32
			for _, s := range sheets {
				_, h := sheetFit(s.f, s.face, maxH)
				row = max(row, h)
			}
			shelf.Gap(gap).Children(func() {
				for _, s := range sheets {
					a.sheetCell(c.Key(s.f.path), p, s.f, s.face, maxH, row, false)
				}
			})
		}
		if len(lines) > 0 {
			replyRows(c.Key("lines"), p, len(lines), func(i int) {
				if f := lines[i]; replyRowView(c.Key(f.path), p, f.item) {
					f.run()
				}
			})
		}
	})
}

// sheetCell is one file: its sheet, and its label at its side (room is then
// the width sheets have there) or under it (room is the height).
func (a *App) sheetCell(c *ui.Context, p *theme.Palette, f *replyFile, face sheetFace, maxH, room float32, beside bool) {
	w, h := sheetFit(f, face, maxH)
	b := ui.ButtonBase(c).Label(f.item.label).AlignSelf(ui.Start).MaxWidthPercent(100).MinWidth(0).
		Justify(ui.Start).AlignItems(ui.Stretch).FocusRing(false)
	meta := f.meta()
	loc := replyLoc(f.path)
	about := meta
	if loc != "" {
		about = loc + " · " + about
	}
	if beside {
		meta = about // a label on a shelf has no room for it
	}
	if f.item.caption != "" {
		about = f.item.caption + ", " + about
	}
	b.Description(about)
	if f.item.menu != nil {
		b.ContextMenu(f.item.menu)
	}
	if f.local {
		a.ux59DragFile(b, f.path)
	}
	on := b.Hovered() || a.sheets().over == f.path || b.FocusVisible() || b.FocusWithin() && !b.Focused()
	acted := false
	b.Children(func() {
		if beside {
			ui.Row(c).Gap(sheetGap - 2).AlignItems(ui.End).MinWidth(0).Children(func() {
				ui.Row(c.Key("at")).MinWidth(room).Shrink(0).Children(func() {
					sheetPaper(c, p, b, f, face, w, h, on)
				})
				ui.Column(c.Key("label")).Shrink(1).MinWidth(0).MaxWidth(440).Padding(0, 0, 1, 0).Children(func() {
					ui.Text(c, f.name()).FontSize(13.5).LineHeight(replyLineH / 13.5).FontWeight(500).TextColor(p.Foreground).
						MaxLines(2).Ellipsis("…").TextAlign(ui.Start).Tooltip(f.path)
					if f.item.caption != "" {
						ui.Text(c, f.item.caption).FontSize(replySub).LineHeight(18 / replySub).TextColor(p.MutedForeground).TextAlign(ui.Start)
					}
					acted = sheetMeta(c, p, b, f, meta, on, 4)
				})
			})
			return
		}
		ui.Column(c).Width(max(w, sheetCellW)).MinWidth(0).Children(func() {
			ui.Row(c.Key("at")).Height(room).AlignItems(ui.End).Children(func() {
				sheetPaper(c, p, b, f, face, w, h, on)
			})
			ui.Text(c, f.name()).FontSize(12.5).LineHeight(17/12.5).FontWeight(500).TextColor(p.Foreground).
				MaxLines(2).Ellipsis("…").TextAlign(ui.Start).Margin(10, 0, 0, 0).Tooltip(f.path)
			acted = sheetMeta(c, p, b, f, meta, on, 1)
		})
	})
	if b.Clicked() && !acted {
		f.run()
	}
}

// name is the file's, without the ending its label says anyway.
func (f *replyFile) name() string {
	t := f.item.title
	if e := filepath.Ext(t); e != "" && len(e) < len(t) && strings.EqualFold(e[1:], msgExt(f.path)) {
		return t[:len(t)-len(e)]
	}
	return t
}

func (f *replyFile) meta() string {
	m := strings.ToUpper(msgExt(f.path))
	n := f.size
	if n == 0 && f.local {
		n, _ = hdcFileSize(f.path)
	}
	if n > 0 {
		m += " · " + w1FormatBytes(n)
	}
	return m
}

// sheetMeta is the last line of a label: the kind and size, and the file's
// own button, whose room is always there.
func sheetMeta(c *ui.Context, p *theme.Palette, b ui.Element, f *replyFile, meta string, on bool, top float32) (acted bool) {
	ui.Row(c.Key("meta")).Height(16).Margin(top, 0, 0, 0).Gap(4).AlignItems(ui.Center).Children(func() {
		ui.Text(c, meta).FontSize(11.5).LineHeight(16 / 11.5).TextColor(p.MutedForeground).NoWrap()
		act := f.item.act
		if act == nil {
			return
		}
		show := fadeValue(b, "act", boolf(on), hoverDuration)
		ar := ui.ButtonBase(c.Key("act")).Size(replyAct, replyAct).Margin(-4, 0).Radius(radiusMd - 2).Opacity(show).
			Justify(ui.Center).AlignItems(ui.Center).Label(act.label).Tooltip(act.label)
		bg, fg := p.Foreground.Alpha(0), p.MutedForeground
		if ar.Hovered() {
			bg, fg = p.Foreground.Alpha(.08), p.Foreground
		}
		ar.Background(bg).Transition(colorFade(hoverDuration))
		if ar.Clicked() {
			acted = true
			act.run()
		}
		ar.Children(func() { ui.Icon(c, act.icon).Size(13, 13).TextColor(fg) })
	})
	return acted
}

// sheetPaper is the sheet itself. It lies on the page; the pointer lifts it a
// little, a press puts it back down.
func sheetPaper(c *ui.Context, p *theme.Palette, b ui.Element, f *replyFile, face sheetFace, w, h float32, on bool) {
	up, down := boolf(on), float32(0)
	if b.Pressed() {
		up, down = 0, 1
	}
	up = b.AnimateWith("up", up, sheetEase, a2PulseEase)
	down = b.AnimateWith("down", down, 100*time.Millisecond, a2PulseEase)
	lift := float32(3)
	if c.Preferences().ReduceMotion {
		lift, down = 0, 0 // the light and the shadow say it alone
	}
	r := float32(3)
	if f.picture || f.video() {
		r = 6
	}
	s := ui.Box(c.Key("sheet")).Shrink(0).Radius(r).TransformOrigin(.5, .5)
	w = s.AnimateWith("w", w, rowDuration, a2PulseEase)
	h = s.AnimateWith("h", h, rowDuration, a2PulseEase)
	s.Size(w, h).Scale(1-.02*down, 1-.02*down).Translate(0, -lift*up)
	black := ui.RGB(0, 0, 0)
	paper := ui.RGB(255, 255, 255)
	if f.picture || f.video() {
		paper = p.Foreground.Alpha(.05)
	}
	s.Background(paper)
	edge := black.Alpha(.12)
	if p.Dark {
		s.Shadow(0, 1, 3, 0, black.Alpha(.35)).Shadow(0, 4+4*up, 14+8*up, -2, black.Alpha(.30+.12*up))
		edge = ui.RGB(255, 255, 255).Alpha(.08)
	} else {
		s.Shadow(0, 1, 2, 0, black.Alpha(.05)).Shadow(0, 3+4*up, 10+10*up, -2, black.Alpha(.06+.05*up))
	}
	in := fadeValue(s, "in", boolf(!face.wait), rowDuration)
	s.Children(func() {
		switch {
		case face.src != nil:
			ui.Image(c.Key("face"), face.src).Size(w, h).Fit(ui.Cover).Radius(r).Opacity(in)
		case len(face.lines) > 0:
			sheetText(c.Key("face"), face.lines, w, h, in)
		}
		if f.video() && !face.wait {
			ui.Box(c.Key("play")).Absolute().Left((w-28)/2).Top((h-28)/2).Size(28, 28).Radius(14).Background(black.Alpha(.45)).
				AlignItems(ui.Center).Justify(ui.Center).Opacity(in).Children(func() {
				ui.Icon(c, mdIcPlay).Size(12, 12).TextColor(ui.RGB(255, 255, 255))
			})
		}
	})
	ring := b.FocusVisible()
	// Paper at full white is the brightest thing on a dark page: it is dimmed
	// a little until it is looked at.
	dim := float32(0)
	if p.Dark {
		dim = .10 * (1 - up)
	}
	s.DrawOver(func(pt *ui.Painter, box ui.Rect) {
		if dim > 0 {
			pt.Fill(box, black.Alpha(dim), r)
		}
		pt.Stroke(ui.Rect{X: box.X + .25, Y: box.Y + .25, W: box.W - .5, H: box.H - .5}, edge, r, .5)
		if ring {
			pt.FocusRing(box, [4]float32{r, r, r, r})
		}
	})
}

// sheetLine is a line of a note, set as on a printed page.
type sheetLine struct {
	text   string
	size   float32
	weight int
	gap    float32 // above it
	indent float32
	mono   bool
}

// sheetLines sets the first page of a note.
func sheetLines(text, path string) []sheetLine {
	text = strings.TrimPrefix(text, "\uFEFF")
	if i := strings.LastIndexByte(text, '\n'); i > 0 && len(text) >= 4096 {
		text = text[:i] // cut in the middle of a line, or of a letter
	}
	md := false
	switch strings.ToLower(msgExt(path)) {
	case "md", "markdown":
		md = true
	}
	mono := false
	switch strings.ToLower(msgExt(path)) {
	case "json", "yaml", "yml", "toml":
		mono = true
	}
	var out []sheetLine
	src := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if md && len(src) > 2 && strings.TrimSpace(src[0]) == "---" { // front matter
		for i := 1; i < len(src); i++ {
			if strings.TrimSpace(src[i]) == "---" {
				src = src[i+1:]
				break
			}
		}
	}
	code, gap := false, float32(0)
	for _, l := range src {
		if len(out) >= 24 {
			break
		}
		t := strings.TrimSpace(l)
		if t == "" {
			if len(out) > 0 {
				gap = 3
			}
			continue
		}
		if md && (strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~")) {
			code = !code
			continue
		}
		n := sheetLine{text: t, size: 4.6, weight: 400, gap: gap}
		gap = 0
		lead := len(l) - len(strings.TrimLeft(l, " \t"))
		switch {
		case mono || code:
			n.text, n.size, n.mono, n.indent = t, 4.1, true, float32(min(lead, 12))*1.6
		case md:
			sheetMark(&n, t, lead)
			if n.text == "" {
				continue
			}
		}
		if r := []rune(n.text); len(r) > 320 {
			n.text = string(r[:320])
		}
		if len(out) == 0 {
			n.gap = 0
		}
		out = append(out, n)
	}
	return out
}

var sheetMarks = strings.NewReplacer("**", "", "__", "", "`", "")

// sheetMark reads a line of Markdown: enough for a page this small.
func sheetMark(n *sheetLine, t string, lead int) {
	switch {
	case strings.HasPrefix(t, "#"):
		h := len(t) - len(strings.TrimLeft(t, "#"))
		n.text, n.weight = strings.TrimSpace(t[h:]), 600
		switch h {
		case 1:
			n.size, n.gap = 8.5, max(n.gap, 5)
		case 2:
			n.size, n.gap = 6, max(n.gap, 5)
		default:
			n.size, n.gap = 5, max(n.gap, 3)
		}
	case strings.HasPrefix(t, "- "), strings.HasPrefix(t, "* "), strings.HasPrefix(t, "+ "):
		n.text, n.indent, n.gap = "•  "+t[2:], float32(min(lead, 8))*1.5, max(n.gap, 1)
	case strings.HasPrefix(t, ">"):
		n.text, n.indent = strings.TrimSpace(strings.TrimLeft(t, "> ")), 5
	case strings.HasPrefix(t, "|"):
		if strings.Trim(t, "|-: ") == "" {
			n.text = ""
			return
		}
		n.text = strings.Join(strings.FieldsFunc(t, func(r rune) bool { return r == '|' }), "  ")
	case strings.Trim(t, "-*_ ") == "":
		n.text = ""
		return
	}
	n.text = strings.TrimSpace(sheetMarks.Replace(n.text))
}

// sheetText prints them on a sheet w by h.
func sheetText(c *ui.Context, lines []sheetLine, w, h, in float32) {
	ink := ui.RGB(28, 28, 30)
	ui.Column(c).Size(w, h).Clip().Padding(10, 10, 0, 10).PassThrough().Opacity(in).Children(func() {
		for i, l := range lines {
			t := ui.Text(c.Key(i), l.text).FontSize(l.size).LineHeight(1.5).FontWeight(l.weight).TextColor(ink.Alpha(.82)).
				Margin(l.gap, 0, 0, l.indent).Shrink(0).TextAlign(ui.Start)
			if l.weight >= 600 {
				t.TextColor(ink).LineHeight(1.25)
			}
			if l.mono {
				t.Font(theme.FontMono).NoWrap()
			}
		}
	})
}
