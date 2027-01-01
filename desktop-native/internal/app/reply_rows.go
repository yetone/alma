package app

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// What a chat shows between its words. A thing with a face shows its face: a
// file's own first page, a picture (reply_sheets.go). A thing without one is
// told in a quiet line of the conversation: its mark, its name, and after the
// name where it is and how it stands. No box holds a line, because nothing in
// it needs holding; the pointer on it is what shows how far it reaches. The
// herdr chats a reply handed work to (n3a_herdrcards.go), files without a face
// and pages (w5_resources.go, hdc_filecards.go), an agent's background jobs,
// its subagents and the messages of its teammates (hdc_items.go,
// hdc_subagents.go) are all such lines.

const (
	replyRowH   = 32 // a line on its own, and as much room as a click wants
	replyRowOut = 8  // how far its fill reaches past the text's edges
	replyMark   = 16 // the agent's mark or the file's icon, bare
	replyRowGap = 10
	replyRowIn  = replyMark + replyRowGap // where names start, from the text's edge
	replyLineH  = 20
	replySub    = 12.0 // the size of all but the name
	replyAct    = 24   // a line's own button
)

// replyList is the column a group of lines stands in. Their marks are at the
// edge of the text around them, their fills a little outside it.
func replyList(c *ui.Context) ui.Element {
	return ui.Column(c).AlignSelf(ui.Stretch).MinWidth(0).Margin(0, -replyRowOut)
}

// replyRows is n lines, one under another.
func replyRows(c *ui.Context, p *theme.Palette, n int, row func(i int)) {
	replyList(c).Children(func() {
		for i := range n {
			row(i)
		}
	})
}

// replyItem is one line.
type replyItem struct {
	mark    func() // replyMark square
	title   string
	tip     func(title ui.Element) // the title's tooltip
	fault   string                 // what went wrong, after the title, in red
	place   string                 // where it is or what kind, after that; both give way first
	caption string                 // what was said it is, in full under the title
	voice   bool                   // an agent: how it stands and where are a line of their own, under the title
	label   string                 // the line's name to assistive technology
	about   string                 // and what else it says, read after the name
	state   func()                 // how it stands, nil when that is not known
	quiet   bool                   // it only happened: its title is no louder than the steps'
	closed  bool                   // it is gone: nothing to open
	still   bool                   // it is all there is: nothing to open either, but not gone
	folds   bool                   // a click opens it in place, where open is whether it is
	open    bool                   // and its title shows in full
	act     *replyAction           // a button of its own, where the line's click does something else
	menu    func(m *ui.Menu)
}

type replyAction struct {
	icon  *ui.SVG
	label string
	run   func()
}

// replyRowView draws it, as wide as what it says, and reports a click on the
// line, not on its button.
func replyRowView(c *ui.Context, p *theme.Palette, it replyItem) bool {
	b := ui.ButtonBase(c).AlignSelf(ui.Start).MaxWidthPercent(100).MinWidth(0).MinHeight(replyRowH).
		Padding((replyRowH-replyLineH)/2, replyRowOut).Gap(replyRowGap).Radius(radiusMd).
		AlignItems(ui.Start).Justify(ui.Start).Label(it.label).Disabled(it.closed)
	if it.about != "" {
		b.Description(it.about)
	}
	if it.menu != nil {
		b.ContextMenu(it.menu)
	}
	if it.folds {
		b.Expanded(it.open)
	}
	// Or the keyboard is on it, or on its button.
	on := !it.closed && !it.still && (b.Hovered() || b.FocusVisible() || b.FocusWithin() && !b.Focused())
	bg := p.Foreground.Alpha(0)
	switch {
	case it.closed:
		b.Opacity(.5).M3DisabledUndimmed()
	case it.still:
		b.Cursor(ui.CursorDefault)
	case b.Pressed():
		bg = p.Foreground.Alpha(.07)
	case b.Hovered():
		bg = p.Foreground.Alpha(.04)
	}
	b.Background(bg).Transition(colorFade(hoverDuration))
	fg, weight := p.Foreground, 500
	if it.quiet && it.fault == "" {
		fg = p.Foreground.Alpha(.72)
	}
	if it.quiet {
		weight = 400
	}
	acted := false
	b.Children(func() {
		ui.Box(c).Size(replyMark, replyMark).Shrink(0).Margin((replyLineH-replyMark)/2, 0, 0, 0).Children(it.mark)
		ui.Column(c).Shrink(1).MinWidth(0).Children(func() {
			ui.Row(c).Gap(10).AlignItems(ui.Start).MinWidth(0).Children(func() {
				line := ui.Row(c).Shrink(1).MinWidth(0).Gap(8).AlignItems(ui.Baseline)
				if !it.open {
					line.Height(replyLineH) // two sizes on one baseline are a point higher
				}
				line.Children(func() {
					t := ui.Text(c, it.title).FontSize(13.5).LineHeight(replyLineH / 13.5).FontWeight(weight).TextColor(fg).
						Shrink(1).MinWidth(0).TextAlign(ui.Start)
					if !it.open {
						t.MaxLines(1).Ellipsis("…")
					}
					if it.tip != nil {
						it.tip(t)
					}
					if !it.voice && (it.fault != "" || it.place != "") {
						replyPlace(c, p, it)
					}
				})
				acted = replyRowEnd(c, p, b, it, on)
			})
			if it.voice && (it.state != nil || it.place != "") {
				// How it stands comes first, so several agents can be compared
				// down one edge.
				ui.Row(c.Key("stands")).Height(replyLineH).MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
					if it.state != nil {
						it.state()
					}
					if it.place != "" {
						text := it.place
						if it.state != nil {
							text = "·  " + text
						}
						ui.Text(c, text).FontSize(replySub).LineHeight(16 / replySub).TextColor(p.MutedForeground).
							SingleLine().Ellipsis("…").Shrink(1).MinWidth(0).TextAlign(ui.Start)
					}
				})
			}
			if it.caption != "" {
				ui.Text(c, it.caption).FontSize(replySub).LineHeight(18 / replySub).TextColor(p.MutedForeground).MaxWidth(560).TextAlign(ui.Start)
			}
		})
	})
	return b.Clicked() && !acted && !it.closed && !it.still
}

// replyPlace is what stands after the title: what went wrong and where.
func replyPlace(c *ui.Context, p *theme.Palette, it replyItem) {
	pl := ui.Box(c.Key("place")).Shrink(1e7).MinWidth(0).Clip() // all of it before the title loses a letter
	if r := pl.Bounds(); r.H > 0 && r.W < 20 {
		pl.Opacity(0) // room for the "…" alone
	}
	pl.Children(func() {
		fg, text := p.MutedForeground, it.place
		if it.fault != "" {
			fg, text = msgRed(p), it.fault
			if it.place != "" {
				text += " · " + it.place
			}
		}
		ui.Text(c, text).FontSize(replySub).LineHeight(replyLineH / replySub).TextColor(fg).
			SingleLine().Ellipsis("…").MinWidth(0).TextAlign(ui.Start)
	})
}

// replyFold is what a line that opens in place has under it: indented to its
// title, along a hairline that comes down from its mark.
func replyFold(c *ui.Context, p *theme.Palette, open bool, body func()) {
	hdcReveal(c, "reveal", open, func() { replyFoldBody(c, p, body) })
}

func replyFoldBody(c *ui.Context, p *theme.Palette, body func()) {
	ui.Column(c).FillWidth().Padding(2, replyRowOut, 8, replyRowOut+replyRowIn).Children(func() {
		ui.Box(c.Key("rule")).Absolute().Left(replyRowOut + replyMark/2 - .5).Top(2).Bottom(8).Width(1).Background(p.Border)
		body()
	})
}

// replyAside is prose that is not the conversation's own words (a recap, a
// long notice): a quiet line that names it, when it has a name, and the words
// along the hairline a fold has.
func replyAside(c *ui.Context, p *theme.Palette, icon *ui.SVG, title string, body func()) {
	replyList(c).Children(func() {
		if title != "" {
			ui.Row(c.Key("head")).Height(replyRowH).Padding(0, replyRowOut).Gap(replyRowGap).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icon).Size(replyMark, replyMark).Shrink(0).TextColor(p.MutedForeground)
				ui.Text(c, title).FontSize(13.5).LineHeight(replyLineH / 13.5).TextColor(p.Foreground.Alpha(.72)).NoWrap()
			})
		}
		replyFoldBody(c, p, body)
	})
}

// replyRowEnd is what a line ends with: how the thing stands, and what a
// click does, fainter until the pointer or the keyboard is on the line.
func replyRowEnd(c *ui.Context, p *theme.Palette, b ui.Element, it replyItem, on bool) (acted bool) {
	opens, state := !it.closed && !it.still, it.state
	if it.voice {
		state = nil // on the line under the title
	}
	if state == nil && !opens {
		return false
	}
	ui.Row(c.Key("end")).Height(replyLineH).Shrink(0).Gap(8).AlignItems(ui.Center).Children(func() {
		if state != nil {
			ui.Row(c.Key("state")).Gap(6).AlignItems(ui.Center).Children(state)
		}
		if !opens {
			return
		}
		show := float32(.4)
		if on {
			show = .85
		}
		show = fadeValue(b, "end", show, hoverDuration)
		switch {
		case it.folds:
			hdcChevron(c, "chev", it.open, 12, p.Foreground.Alpha(show))
		case it.act == nil:
			ui.Icon(c, msgIcArrowUpRight).Size(12, 12).Shrink(0).TextColor(p.Foreground.Alpha(show))
		default:
			const out = (replyAct - replyLineH) / 2 // its box past the line's, its icon level with the other lines' ends
			// What else can be done with it comes with the pointer: the line
			// at rest says only what it is.
			show = fadeValue(b, "act", boolf(on)*.85, hoverDuration)
			ar := ui.ButtonBase(c.Key("act")).Size(replyAct, replyAct).Margin(-out, -out, -out, -out-2).Radius(radiusMd - 2).
				Justify(ui.Center).AlignItems(ui.Center).Label(it.act.label).Tooltip(it.act.label)
			abg := p.Foreground.Alpha(0)
			if ar.Hovered() {
				show, abg = 1, p.Foreground.Alpha(.08)
			}
			ar.Background(abg).Transition(colorFade(hoverDuration))
			if ar.Clicked() {
				acted = true
				it.act.run()
			}
			ar.Children(func() {
				ui.Icon(c, it.act.icon).Size(13, 13).TextColor(p.Foreground.Alpha(show))
			})
		}
	})
	return acted
}

// replyWord is a word of the line's end.
func replyWord(c *ui.Context, s string, col ui.Color) {
	ui.Text(c, s).FontSize(replySub).LineHeight(16 / replySub).TextColor(col).NoWrap().Shrink(0)
}

// replyFilePlace is what a file's line says after its name: what kind of file
// it is ("Document", with "· PDF" when the name doesn't end in it), else the
// folder it is in. home, "" for another computer's file, is written ~.
func replyFilePlace(path, title, home string) string {
	ext := strings.ToUpper(msgExt(path))
	kind := ""
	if ext != "" {
		switch msgFileKind(path) {
		case "artifactDocument", "document", "pdf":
			kind = i18n.T("chat.endResource.documentFileType", "Document · {{extension}}", "extension", ext)
		case "spreadsheet":
			kind = i18n.T("chat.endResource.spreadsheetFileType", "Spreadsheet · {{extension}}", "extension", ext)
		case "presentation":
			kind = i18n.T("chat.endResource.presentationFileType", "Slides · {{extension}}", "extension", ext)
		case "image":
			kind = i18n.T("chat.endResource.imageFileType", "Image · {{extension}}", "extension", ext)
		case "folder":
			kind = i18n.T("chat.endResource.archiveFileType", "Archive · {{extension}}", "extension", ext)
		}
		if strings.HasSuffix(strings.ToUpper(title), "."+ext) {
			kind = strings.TrimSuffix(kind, " · "+ext)
		}
	}
	if kind != "" {
		return kind
	}
	dir := hdcDirName(path)
	switch {
	case dir == ".":
		return ""
	case home != "" && (dir == home || strings.HasPrefix(dir, home+string(filepath.Separator))):
		return "~" + dir[len(home):]
	}
	return dir
}

// replyFileLoc is replyFilePlace with a word for a file in a temporary or a
// settings folder.
func replyFileLoc(path, title, home string) string {
	place, loc := replyFilePlace(path, title, home), replyLoc(path)
	if place != "" && loc != "" {
		return place + " · " + loc
	}
	return place + loc
}

// replyLoc is that word: the file is in a place one wouldn't take for granted.
func replyLoc(path string) string {
	switch msgLocation(path) {
	case "temp":
		return i18n.T("chat.endResource.locationTemp", "Temp")
	case "global":
		return i18n.T("chat.endResource.locationGlobal", "Global")
	}
	return ""
}

// replyFileSized is place with the size of the file at path, on this
// computer, when it is known.
func replyFileSized(place, path string) string {
	n, ok := hdcFileSize(path)
	switch {
	case !ok:
		return place
	case place == "":
		return w1FormatBytes(n)
	}
	return place + " · " + w1FormatBytes(n)
}

var replyIcArchive = lucide(`<rect width="20" height="5" x="2" y="3" rx="1"/><path d="M4 8v11a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8"/><path d="M10 12h4"/>`)

// replyFileGlyph is the mark of a file in a reply: what kind of thing it is
// in one thin line, as a name in the text has it. The colours of the file
// tree's icons tell files apart in a list of many; here they would be the
// loudest thing in the answer.
func replyFileGlyph(path string, dir bool) *ui.SVG {
	switch msgFileKind(path) {
	case "image":
		return luImage
	case "folder":
		if dir || msgExt(path) == "" {
			return luFolder
		}
		return replyIcArchive
	}
	if dir {
		return luFolder
	}
	return icFile
}

func replyFileMark(c *ui.Context, p *theme.Palette, path string, dir bool) func() {
	return func() {
		ui.Icon(c, replyFileGlyph(path, dir)).Size(replyMark-1, replyMark-1).TextColor(p.MutedForeground)
	}
}
