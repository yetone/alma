package app

// The Changes tab: WorkspaceDiffViewer (git/WorkspaceDiffViewer.tsx), the
// thread's AI file writes and edits, each expandable to its content or a
// unified line diff. The rows come from artState's 5s poll of
// /api/threads/:id/file-writes; the tab fetches once itself on entry and
// on Refresh.

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// artDiffState is the tab's own state.
type artDiffState struct {
	thread   string
	loaded   bool
	busy     bool
	failed   bool
	expanded map[string]bool
	sc       ui.ScrollState
	restoreY float32 // the remembered scroll, applied once the rows are in

	// parsed rows, cached by the raw slice they came from
	rawLen  int
	raw0    string
	changes []artDiffChange
	files   []artDiffFile // changes by file, in the order first touched
	diffs   map[string]*artDiffResult
	nextAt  time.Time // the 5s refreshInterval (artifacts_a3.go)
}

// artDiffChange is a ThreadFileChange row.
type artDiffChange struct {
	Type            string  `json:"type"`
	FilePath        string  `json:"filePath"`
	Content         string  `json:"content"`
	PreviousContent *string `json:"previousContent"`
	BytesWritten    int     `json:"bytesWritten"`
	OldString       string  `json:"oldString"`
	NewString       string  `json:"newString"`
	ReplaceAll      bool    `json:"replaceAll"`
	ToolCallID      string  `json:"toolCallId"`
}

func (ch *artDiffChange) key() string { return ch.Type + "-" + ch.FilePath + "-" + ch.ToolCallID }

// artDiffFile is one file's row: every write and edit of it, oldest
// first. A file the agent wrote and then edited three times is one row
// with the four changes' counts summed (Lifesign, 2026-11-21: "6 changes"
// for two files read as six).
type artDiffFile struct {
	path    string
	changes []*artDiffChange
}

func (f *artDiffFile) key() string { return "file-" + f.path }

// artDiffGroup groups changes by path, keeping the order each path first
// shows up in.
func artDiffGroup(changes []artDiffChange) []artDiffFile {
	var files []artDiffFile
	at := map[string]int{}
	for i := range changes {
		ch := &changes[i]
		j, ok := at[ch.FilePath]
		if !ok {
			j = len(files)
			at[ch.FilePath] = j
			files = append(files, artDiffFile{path: ch.FilePath})
		}
		files[j].changes = append(files[j].changes, ch)
	}
	return files
}

// artDiffKinds is a file's tag: its changes' kinds, each with its count
// when there are more than one ("write + edit ×3").
func artDiffKinds(f *artDiffFile) string {
	var order []string
	n := map[string]int{}
	for _, ch := range f.changes {
		k := artDiffKind(ch)
		if n[k] == 0 {
			order = append(order, k)
		}
		n[k]++
	}
	parts := make([]string, len(order))
	for i, k := range order {
		parts[i] = k
		if n[k] > 1 {
			parts[i] += " ×" + itoa(n[k])
		}
	}
	return strings.Join(parts, " + ")
}

func artDiffKind(ch *artDiffChange) string {
	switch {
	case ch.Type == "edit":
		return "edit"
	case ch.PreviousContent != nil:
		return "rewrite"
	}
	return "write"
}

func (st *artDiffState) bind(a *App, s *artState) {
	st.remember(s)
	*st = artDiffState{thread: s.threadID, expanded: map[string]bool{}, diffs: map[string]*artDiffResult{}}
	if m, ok := s.diffMem[s.threadID]; ok && s.threadID != "" {
		for k, v := range m.expanded {
			st.expanded[k] = v
		}
		st.restoreY = m.y
	}
	a.artDiffFetch(s)
}

func (st *artDiffState) leave(a *App, s *artState) {
	st.remember(s)
	*st = artDiffState{}
}

// artDiffMem is what the Changes tab showed of a thread: the files opened
// and how far it was scrolled, back when the thread is (T3Code #35090).
type artDiffMem struct {
	expanded map[string]bool
	y        float32
}

// artTabMemCap bounds how many threads or workspaces the tabs remember.
const artTabMemCap = 20

func (st *artDiffState) remember(s *artState) {
	if st.thread == "" || st.expanded == nil {
		return
	}
	if s.diffMem == nil {
		s.diffMem = map[string]artDiffMem{}
	}
	y := st.sc.Y
	if st.restoreY > 0 {
		y = st.restoreY // never laid out since it came back
	}
	s.diffMem[st.thread] = artDiffMem{expanded: st.expanded, y: y}
	artMemTrim(s.diffMem, st.thread)
}

// artMemTrim drops entries other than keep until m holds artTabMemCap.
func artMemTrim[V any](m map[string]V, keep string) {
	for k := range m {
		if len(m) <= artTabMemCap {
			return
		}
		if k != keep {
			delete(m, k)
		}
	}
}

func (st *artDiffState) fileChanged(a *App, s *artState, path, event string) {}

// artDiffFetch is the SWR fetch (and mutate) of the thread's file writes.
func (a *App) artDiffFetch(s *artState) {
	st := &s.diff
	th := s.threadID
	if artIsHd(th) {
		st.loaded = true // the chat's own writes, artHdFrame
		return
	}
	if a.client == nil || th == "" || st.busy {
		if a.client == nil {
			st.loaded = true
		}
		return
	}
	st.busy = true
	c := a.client
	go func() {
		fw, err := c.ArtFileWrites(a.ctx, th)
		a.update(func() {
			if s.threadID != th || st.thread != th {
				return
			}
			st.busy, st.loaded = false, true
			st.failed = err != nil && s.fileWrites == nil
			if err == nil {
				s.fileWrites = fw
			}
		})
	}()
}

// artDiffParse reads the raw rows, reusing the last parse while the poll
// hands back the same rows.
func (st *artDiffState) parse(raw []json.RawMessage) []artDiffChange {
	first := ""
	if len(raw) > 0 {
		first = string(raw[len(raw)-1])
	}
	if st.changes != nil && st.rawLen == len(raw) && st.raw0 == first {
		return st.changes
	}
	st.rawLen, st.raw0 = len(raw), first
	st.changes = make([]artDiffChange, 0, len(raw))
	for _, r := range raw {
		var ch artDiffChange
		if json.Unmarshal(r, &ch) == nil && ch.FilePath != "" {
			st.changes = append(st.changes, ch)
		}
	}
	st.files = artDiffGroup(st.changes)
	return st.changes
}

// diff is computeLineDiff for a row, cached by its key.
func (st *artDiffState) diff(ch *artDiffChange) *artDiffResult {
	k := ch.key()
	if d := st.diffs[k]; d != nil {
		return d
	}
	var d artDiffResult
	if ch.Type == "edit" {
		d = artDiffLines(ch.OldString, ch.NewString)
	} else {
		d = artDiffLines(*ch.PreviousContent, ch.Content)
	}
	st.diffs[k] = &d
	return &d
}

// artDiffCentered is the viewer's centered states: the FileText or
// AlertCircle size-8 icon, a title and hint, and an optional button.
func artDiffCentered(c *ui.Context, p *theme.Palette, icon *ui.SVG, iconFg ui.Color, title string, bold bool, hint string, btn func()) {
	ui.Column(c).Grow(1).FillWidth().Padding(13).Gap(9.75).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		ic := ui.Icon(c, icon).Size(26, 26).TextColor(iconFg)
		if icon == artGIFileText {
			ic.Opacity(0.5)
		}
		ui.Column(c).AlignItems(ui.Center).Children(func() {
			t := ui.Text(c, title).FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground).TextAlign(ui.Center)
			if bold {
				t.FontWeight(500)
			}
			if hint != "" {
				ui.Text(c, hint).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground.Alpha(0.7)).TextAlign(ui.Center).
					Margin(3.25, 0, 0, 0)
			}
		})
		if btn != nil {
			btn()
		}
	})
}

func (a *App) artChangesTab(c *ui.Context, p *theme.Palette, s *artState) {
	st := &s.diff
	if st.thread != s.threadID || st.expanded == nil {
		st.bind(a, s)
	}
	a.artA3DiffTick(s)
	if s.threadID == "" {
		artDiffCentered(c, p, artGIFileText, p.MutedForeground, i18n.T("artifactsUi.noThreadSelected", "No thread selected"), true,
			i18n.T("artifactsUi.selectConversationHint", "Select a conversation to view file changes"), nil)
		return
	}
	refresh := func(key string, label string, icon bool) {
		// size="sm": gap-1.5, and the icon's mr-1.5 on top.
		if artGBtnG(c.Key(key), p, artGOutline, 26, 8.45, 9.75, false, artGIRefreshCw, false, label, false).Clicked() {
			a.artDiffFetch(s)
		}
	}
	if !st.loaded && s.fileWrites == nil {
		artGFill(c, i18n.T("artifactsUi.loadingFileChanges", "Loading file changes..."), p)
		return
	}
	if st.failed {
		artDiffCentered(c, p, artGICircleAlert, p.Destructive.Alpha(0.5), i18n.T("artifactsUi.failedFileChanges", "Failed to load file changes"), false, "", func() {
			refresh("retry", i18n.T("artifactsUi.retry", "Retry"), true)
		})
		return
	}
	changes := st.parse(s.fileWrites)
	if len(changes) == 0 {
		artDiffCentered(c, p, artGIFileText, p.MutedForeground, i18n.T("artifactsUi.noFileChanges", "No file changes"), true,
			i18n.T("artifactsUi.aiFilesHint", "Files modified by the AI will appear here"), func() {
				refresh("refresh", i18n.T("common.refresh", "Refresh"), true)
			})
		return
	}
	writes, edits, bytes := 0, 0, 0
	for i := range changes {
		if changes[i].Type == "write" {
			writes++
			bytes += changes[i].BytesWritten
		} else {
			edits++
		}
	}
	emer := tone2(p, artGEmerald600, artGEmerald400)
	sky := tone2(p, artGSky600, artGSky400)
	muted70 := p.MutedForeground.Alpha(0.7)
	// Header with stats
	ui.Row(c.Key("art-diff-hdr")).FillWidth().Padding(9.75).Gap(6.5).AlignItems(ui.Center).Justify(ui.SpaceBetween).
		BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.5)).Shrink(0).Children(func() {
		ui.Row(c).Gap(9.75).AlignItems(ui.Center).MinWidth(0).Shrink(1).Wrap().Children(func() {
			ui.Text(c, i18n.T("artifactsUi.changesCount", "{{n}} changes", "n", len(st.files))).FontSize(textSm).FontWeight(500).LineHeight(lhSm).
				TextColor(p.Foreground.Alpha(0.8))
			ui.Row(c).Gap(6.5).AlignItems(ui.Center).Children(func() {
				if writes > 0 {
					ui.Row(c).Gap(3.25).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, artGIFileCode).Size(9.75, 9.75).TextColor(emer.Alpha(0.6))
						ui.Text(c, i18n.T("artifactsUi.writesCount", "{{n}} writes", "n", writes)).FontSize(textXs).LineHeight(lhXs).TextColor(muted70)
					})
				}
				if edits > 0 {
					ui.Row(c).Gap(3.25).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, artGIFilePen).Size(9.75, 9.75).TextColor(sky.Alpha(0.6))
						ui.Text(c, i18n.T("artifactsUi.editsCount", "{{n}} edits", "n", edits)).FontSize(textXs).LineHeight(lhXs).TextColor(muted70)
					})
				}
				if bytes > 0 {
					ui.Text(c, artGFormatBytes(bytes)).FontSize(textXs).LineHeight(lhXs).TextColor(muted70)
				}
			})
		})
		rb := ui.ButtonBase(c.Key("refresh")).Size(19.5, 19.5).Radius(radiusXl).Justify(ui.Center).AlignItems(ui.Center).Shrink(0).
			Label(i18n.T("common.refresh", "Refresh"))
		fg := muted70
		if rb.Hovered() {
			rb.Background(rowHover(p))
			fg = p.MutedForeground
		}
		rb.Transition(colorFade(hoverDuration))
		rb.Children(func() { artGIcon(c, artGIRefreshCw, 11.375, fg, st.busy) })
		if rb.Clicked() {
			a.artDiffFetch(s)
		}
	})
	if st.restoreY > 0 && st.loaded {
		st.sc.Y, st.restoreY = st.restoreY, 0
	}
	ui.Scroll(c.Key("art-diff-scroll")).TrackScroll(&st.sc).Grow(1).Shrink(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c).FillWidth().MinWidth(0).Children(func() {
			for i := range st.files {
				f := &st.files[i]
				a.artDiffItem(c.Key(f.key()), p, s, f, i == len(st.files)-1)
			}
		})
	})
}

// artDiffItem is FileWriteItem / FileEditItem, for all of a file's
// changes: one row with their counts summed, and when open each change's
// diff in turn.
func (a *App) artDiffItem(c *ui.Context, p *theme.Palette, s *artState, f *artDiffFile, last bool) {
	st := &s.diff
	k := f.key()
	open := st.expanded[k]
	muted70 := p.MutedForeground.Alpha(0.7)
	emer := tone2(p, artGEmerald600, artGEmerald400)
	rose := tone2(p, artGRose600, artGRose400)
	// The counts: a diff's lines, or a new file's lines as added.
	added, removed, bytes, diffs := 0, 0, 0, 0
	allEdits, replaceAll := true, false
	for _, ch := range f.changes {
		if ch.Type != "edit" {
			allEdits = false
		} else if ch.ReplaceAll {
			replaceAll = true
		}
		if d := st.changeDiff(ch); d != nil {
			added += d.added
			removed += d.removed
			diffs++
			continue
		}
		added += strings.Count(ch.Content, "\n") + 1
		bytes += ch.BytesWritten
	}
	only := (*artDiffChange)(nil)
	if len(f.changes) == 1 {
		only = f.changes[0]
	}
	col := ui.Column(c).FillWidth().MinWidth(0)
	if !last {
		col.BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.5))
	}
	col.Children(func() {
		b := ui.ButtonBase(c.Key("row")).Justify(ui.Start).FillWidth().Padding(6.5, 9.75).Gap(6.5).AlignItems(ui.Center).Label(f.path).MinWidth(0)
		switch {
		case b.Hovered():
			b.Background(rowHover(p))
		case open:
			b.Background(p.Muted.Alpha(0.3))
		}
		b.Transition(colorFade(hoverDuration))
		b.ContextMenu(func(m *ui.Menu) { artPathMenu(c, m, s, f.path) })
		b.Children(func() {
			foldTurn(c, ui.Icon(c, artGIChevronRight).Size(13, 13).TextColor(muted70).Shrink(0), open, 0, 90)
			if allEdits {
				ui.Icon(c, artGIFilePen).Size(13, 13).TextColor(tone2(p, artGSky600, artGSky400).Alpha(0.7)).Shrink(0)
			} else {
				ui.Icon(c, artGIFileCode).Size(13, 13).TextColor(emer.Alpha(0.7)).Shrink(0)
			}
			name, _ := artGSplitPath(f.path)
			ui.Text(c, name).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground.Alpha(0.8)).
				MaxLines(1).Grow(1).Shrink(1).MinWidth(0)
			artDiffTag(c, p, artDiffKinds(f), p.MutedForeground, 30.875)
			if replaceAll {
				artDiffTag(c, p, "all", muted70, 0)
			}
			if only != nil && diffs == 0 {
				// A single new file: its size and lines, as before.
				ui.Text(c, artGFormatBytes(only.BytesWritten)).FontSize(textXs).LineHeight(lhXs).TextColor(muted70).Shrink(0)
				ui.Text(c, i18n.T("artifactsUi.linesCount", "{{n}} lines", "n", strings.Count(only.Content, "\n")+1)).
					FontSize(textXs).LineHeight(lhXs).TextColor(muted70).Shrink(0)
				return
			}
			ui.Row(c).Shrink(0).Children(func() {
				ui.Text(c, "-"+itoa(removed)).FontSize(textXs).LineHeight(lhXs).TextColor(rose.Alpha(0.7))
				ui.Text(c, "/").FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground.Alpha(0.5)).Margin(0, 1.625)
				ui.Text(c, "+"+itoa(added)).FontSize(textXs).LineHeight(lhXs).TextColor(emer.Alpha(0.7))
				if n := added - removed; allEdits && n != 0 {
					sign := ""
					if n > 0 {
						sign = "+"
					}
					ui.Text(c, "("+sign+itoa(n)+")").FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground.Alpha(0.5)).Margin(0, 0, 0, 3.25)
				}
			})
			if only != nil && only.Type != "edit" {
				ui.Text(c, i18n.T("artifactsUi.linesCount", "{{n}} lines", "n", strings.Count(only.Content, "\n")+1)).
					FontSize(textXs).LineHeight(lhXs).TextColor(muted70).Shrink(0)
			}
		})
		if b.Clicked() {
			if open {
				delete(st.expanded, k)
			} else {
				st.expanded[k] = true
			}
		}
		foldBody(c, "changes", open, foldOpts{}, func(in ui.Element, _ bool) {
			in.Children(func() {
				ui.Text(c, f.path).FontSize(textXs).LineHeight(lhXs).TextColor(muted70).MaxLines(1).FillWidth().
					Padding(0, 9.75, 3.25, 9.75)
				for i, ch := range f.changes {
					cc := c.Key("ch-" + itoa(i))
					ui.Column(cc).FillWidth().BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.5)).Background(p.Background).MinWidth(0).Children(func() {
						if only == nil {
							// Which change this is, oldest first.
							ui.Row(cc).FillWidth().Padding(3.25, 9.75).Gap(6.5).AlignItems(ui.Center).Background(p.Muted.Alpha(0.3)).Children(func() {
								ui.Text(cc, itoa(i+1)+".").FontSize(textXs).LineHeight(lhXs).TextColor(muted70).Shrink(0)
								artDiffTag(cc, p, artDiffKind(ch), p.MutedForeground, 30.875)
								if ch.Type == "edit" && ch.ReplaceAll {
									artDiffTag(cc, p, "all", muted70, 0)
								}
								if d := st.changeDiff(ch); d != nil {
									ui.Text(cc, "-"+itoa(d.removed)+" / +"+itoa(d.added)).FontSize(textXs).LineHeight(lhXs).TextColor(muted70)
								} else {
									ui.Text(cc, artGFormatBytes(ch.BytesWritten)).FontSize(textXs).LineHeight(lhXs).TextColor(muted70)
								}
							})
						}
						a.artDiffBody(cc, p, st, ch)
					})
				}
			})
		})
	})
}

// changeDiff is a change's line diff: an edit's, or a rewrite's against
// what the file held; nil for a new file.
func (st *artDiffState) changeDiff(ch *artDiffChange) *artDiffResult {
	if ch.Type == "edit" || ch.PreviousContent != nil {
		return st.diff(ch)
	}
	return nil
}

// artDiffBody is one change's content: a new file's text, or its diff.
func (a *App) artDiffBody(c *ui.Context, p *theme.Palette, st *artDiffState, ch *artDiffChange) {
	d := st.changeDiff(ch)
	if d == nil {
		if a.c1ArtDiffWriteHL(c, p, ch) { // c1_art_view.go: a written file, highlighted
			return
		}
		ui.Text(c, ch.Content).Font(theme.FontMono).FontSize(textXs).LineHeight(1.625).TextColor(p.MutedForeground).
			Wrap().FillWidth().Padding(9.75)
		return
	}
	ui.Column(c).FillWidth().Padding(3.25, 0).Children(func() {
		if len(d.lines) == 0 {
			ui.Text(c, "("+i18n.T("artifactsUi.noChanges", "No changes")+")").FontSize(textXs).LineHeight(lhXs).
				TextColor(p.MutedForeground).Padding(6.5, 9.75)
			return
		}
		oldS, newS := w2DiffSides(ch)
		artDiffLineRows(c, p, d.lines, w2DiffHighlight(d, ch.FilePath, oldS, newS, p.Dark))
	})
}

// artDiffTag is the text-[10px] rounded-sm bg-muted kind tag.
func artDiffTag(c *ui.Context, p *theme.Palette, label string, fg ui.Color, minW float32) {
	t := ui.Text(c, label).FontSize(10).FontWeight(500).LineHeight(1.5).TextColor(fg).Padding(1.625, 4.875).
		Radius(radiusSm).Background(p.Muted).Shrink(0).TextAlign(ui.Center)
	if minW > 0 {
		t.MinWidth(minW)
	}
}

// artDiffLineRows is DiffLines without shiki: each line in its change
// tint, the w-5 prefix column, text-xs leading-relaxed, wrapping.
func artDiffLineRows(c *ui.Context, p *theme.Palette, lines []artDiffLine, hl ...[][]ui.Span) {
	dark := p.Dark
	var spans [][]ui.Span // w2: useDiffHighlight's per-line shiki colours
	if len(hl) > 0 && len(hl[0]) == len(lines) {
		spans = hl[0]
	}
	for i, l := range lines {
		lc := c.Key("dl-" + itoa(i))
		row := ui.Row(lc).FillWidth().MinWidth(0)
		prefix, pfg, tfg := " ", p.MutedForeground.Alpha(0.5), p.Foreground.Alpha(0.7)
		switch l.kind {
		case artGAdd:
			prefix = "+"
			// The commit view's tint (artifacts_git_detail.go): 0.04–0.06
			// read as no tint at all next to it (Discord: xsw).
			row.Background(artGEmerald500.Alpha(0.1))
			if dark {
				pfg, tfg = artGEmerald500.Alpha(0.6), artGEmerald400.Alpha(0.7)
			} else {
				pfg, tfg = artGEmerald600.Alpha(0.6), artGEmerald700.Alpha(0.8)
			}
		case artGDel:
			prefix = "-"
			row.Background(artGRose500.Alpha(0.1))
			if dark {
				pfg, tfg = artGRose500.Alpha(0.6), artGRose400.Alpha(0.7)
			} else {
				pfg, tfg = artGRose600.Alpha(0.6), artGRose700.Alpha(0.8)
			}
		}
		text := l.text
		if text == "" {
			text = " "
		}
		row.Children(func() {
			ui.Text(lc, prefix).FontSize(textXs).LineHeight(1.625).TextColor(pfg).Width(16.25).TextAlign(ui.Center).Shrink(0)
			if spans != nil {
				// With html the tokens keep their colours; only the row's
				// background says added/removed.
				ui.RichText(lc, spans[i]...).FontSize(textXs).LineHeight(1.625).Wrap().
					Grow(1).Shrink(1).MinWidth(0).Padding(0, 9.75, 0, 0)
				return
			}
			ui.Text(lc, artDiffTabs(text)).FontSize(textXs).LineHeight(1.625).TextColor(tfg).Wrap().
				Grow(1).Shrink(1).MinWidth(0).Padding(0, 9.75, 0, 0)
		})
	}
}
