package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Files through Remote Screen's clipboard, both ways (X: @Tomyu_2034): a
// file pasted or dropped on the picture goes to that computer, and one
// copied there comes to this computer's clipboard.

const (
	// hdtFilesByThemselves is how much a copy there may bring without being
	// asked; more waits for a click.
	hdtFilesByThemselves = 100 << 20
	// hdtFilesNote is how long a note that needs no answer stays.
	hdtFilesNote = 5 * time.Second
	// hdtPasteWithin is how long after ⌘V the files are still pasted by
	// themselves: later the cursor there may be somewhere else.
	hdtPasteWithin = 5 * time.Second
)

// hdtFiles is the transfers with one computer; the UI thread's. They go on
// while the page changes to another display or window there.
type hdtFiles struct {
	live *herdr.ScreenLive
	// name, done and total are the transfer under way ("" none), up: to there.
	name        string
	up          bool
	done, total int64
	cancel      context.CancelFunc
	gen         int

	note    string
	failed  bool
	noteEnd time.Time

	// offer is what was copied there and is too much to bring unasked.
	offer *herdr.ClipOffer
	// got are the files brought here last, to put on this clipboard in the
	// next build; have, once they are there: pasted back they need no trip.
	got, have []string
	// sentKey and sentPaths: the files that went last, for a second paste.
	sentKey   string
	sentPaths []string
	drop      []string
}

func (f *hdtFiles) stop() {
	if f == nil {
		return
	}
	f.gen++
	if f.cancel != nil {
		f.cancel()
	}
	f.name, f.cancel = "", nil
}

// hdtFilesSay shows a note for a while.
func (a *App) hdtFilesSay(f *hdtFiles, failed bool, text string) {
	f.note, f.failed, f.noteEnd = text, failed, time.Now().Add(hdtFilesNote)
	time.AfterFunc(hdtFilesNote+50*time.Millisecond, func() { a.update(func() {}) })
}

// hdtFilesName is a transfer's name: its file's, or how many.
func hdtFilesName(names []string) string {
	if len(names) == 1 {
		return names[0]
	}
	return i18n.T("herdr.remoteScreen.filesCount", "{{count}} files", "count", strconv.Itoa(len(names)))
}

// hdtClipPaths are the files on this computer's clipboard.
func hdtClipPaths(c *ui.Context) []string {
	if webBuild {
		return nil
	}
	d := c.Services().ReadClipboardData(transfer.FileList, transfer.URIList)
	paths, err := d.Files()
	if err != nil {
		return nil
	}
	return paths
}

// hdtSendFiles takes a paste or a drop of files: up to that computer, onto
// its clipboard and, for a paste, pasted there. False: there were none.
func (a *App) hdtSendFiles(st *hdtRemoteState, paths []string, paste bool) bool {
	if len(paths) == 0 {
		return false
	}
	f := st.files
	if paste && slices.Equal(paths, f.have) { // they came from there
		f.live.Key("cmd+v")
		return true
	}
	if !f.live.State().ClipFiles {
		a.hdtFilesSay(f, true, i18n.T("herdr.remoteScreen.filesUpdate", "Update Alma on that computer to copy files."))
		return true
	}
	var usable, names []string
	var total int64
	var key strings.Builder
	folders := false
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			continue
		}
		if !fi.Mode().IsRegular() {
			folders = true
			continue
		}
		if fi.Size() == 0 {
			continue
		}
		usable, names, total = append(usable, p), append(names, filepath.Base(p)), total+fi.Size()
		key.WriteString(p + "\n" + strconv.FormatInt(fi.Size(), 10) + " " + strconv.FormatInt(fi.ModTime().UnixNano(), 10) + "\n")
	}
	if len(usable) == 0 {
		if folders {
			a.hdtFilesSay(f, true, hdtFoldersNote())
		}
		return true
	}
	if key.String() == f.sentKey && f.name == "" {
		a.hdtFilesThere(f, f.sentPaths, paste, names)
		return true
	}
	f.stop()
	ctx, cancel := context.WithCancel(context.Background())
	f.name, f.up, f.done, f.total, f.cancel, f.offer, f.note = hdtFilesName(names), true, 0, total, cancel, nil, ""
	gen, b, asked := f.gen, st.backend, time.Now()
	go func() {
		defer cancel()
		var there []string
		var before int64
		var err error
		progress := a.hdtFilesProgress(f, gen)
		for _, p := range usable {
			var at string
			var part int64
			at, err = b.UploadFile(ctx, p, func(n int64) { part = n; progress(before + n) })
			if err != nil {
				break
			}
			before += part
			there = append(there, at)
		}
		a.update(func() {
			if f.gen != gen {
				return
			}
			f.name, f.cancel = "", nil
			if err != nil {
				a.hdtFilesSay(f, true, hdtFilesError(err))
				return
			}
			f.sentKey, f.sentPaths = key.String(), there
			a.hdtFilesThere(f, there, paste && time.Since(asked) < hdtPasteWithin, names)
		})
	}()
	return true
}

// hdtFilesThere: the files are on that computer; onto its clipboard.
func (a *App) hdtFilesThere(f *hdtFiles, there []string, paste bool, names []string) {
	f.live.ClipboardFiles(there, paste)
	f.have = nil
	if !paste {
		a.hdtFilesSay(f, false, i18n.T("herdr.remoteScreen.filesReady", "Ready to paste there: {{name}}", "name", hdtFilesName(names)))
	}
}

func hdtFoldersNote() string {
	return i18n.T("herdr.remoteScreen.filesFolders", "Folders can't be copied between computers. Zip them first.")
}

func hdtFilesError(err error) string {
	var said *herdr.AgentError
	if errors.As(err, &said) && said.Message != "" {
		return said.Message
	}
	return i18n.T("herdr.remoteScreen.filesFailed", "The files couldn't be copied. Check the connection and try again.")
}

// hdtFilesProgress redraws the pill as a transfer goes, five times a second.
func (a *App) hdtFilesProgress(f *hdtFiles, gen int) func(int64) {
	var at time.Time
	return func(n int64) {
		if now := time.Now(); now.Sub(at) > 200*time.Millisecond {
			at = now
			a.update(func() {
				if f.gen == gen {
					f.done = n
				}
			})
		}
	}
}

// hdtFilesOffered: files were copied there. A little comes by itself.
func (a *App) hdtFilesOffered(st *hdtRemoteState, o herdr.ClipOffer) {
	f := st.files
	f.offer, f.have = nil, nil
	if f.name != "" && !f.up { // the copy before
		f.stop()
	}
	if len(o.Files) == 0 {
		if o.Folders > 0 {
			a.hdtFilesSay(f, true, hdtFoldersNote())
		}
		return
	}
	var total int64
	for _, x := range o.Files {
		total += x.Size
	}
	if total > hdtFilesByThemselves || f.name != "" {
		f.offer, f.note = &o, ""
		return
	}
	a.hdtFetchFiles(st, o)
}

// hdtFetchFiles brings the files offered, and puts them on this clipboard.
func (a *App) hdtFetchFiles(st *hdtRemoteState, o herdr.ClipOffer) {
	f := st.files
	f.stop()
	var names []string
	var total int64
	for _, x := range o.Files {
		names, total = append(names, hdtSafeName(x.Name)), total+x.Size
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.name, f.up, f.done, f.total, f.cancel, f.offer, f.note = hdtFilesName(names), false, 0, total, cancel, nil, ""
	gen, b := f.gen, st.backend
	go func() {
		defer cancel()
		paths, err := hdtFetchTo(ctx, b, o.Files, names, a.hdtFilesProgress(f, gen))
		a.update(func() {
			if f.gen != gen {
				return
			}
			f.name, f.cancel = "", nil
			if err != nil {
				a.hdtFilesSay(f, true, hdtFilesError(err))
				return
			}
			f.got = paths
			a.hdtFilesSay(f, false, i18n.T("herdr.remoteScreen.filesHere", "Ready to paste here: {{name}}", "name", hdtFilesName(names)))
		})
	}()
}

// hdtFetchTo writes the files into a new folder each copy has of its own.
func hdtFetchTo(ctx context.Context, b *herdr.Backend, files []herdr.ClipOffered, names []string, progress func(int64)) ([]string, error) {
	root := filepath.Join(os.TempDir(), "alma-clipboard")
	hdtPruneCopies(root, time.Now())
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(root, "")
	if err != nil {
		return nil, err
	}
	var paths []string
	var before int64
	for i, x := range files {
		to := filepath.Join(dir, names[i])
		if _, err := os.Lstat(to); err == nil { // the same name twice
			sub, err := os.MkdirTemp(dir, "")
			if err != nil {
				return nil, err
			}
			to = filepath.Join(sub, names[i])
		}
		w, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, err
		}
		err = b.FetchClip(ctx, x, w, func(n int64) { progress(before + n) })
		if cerr := w.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			_ = os.RemoveAll(dir)
			return nil, err
		}
		before += x.Size
		paths = append(paths, to)
	}
	return paths, nil
}

// hdtPruneCopies: copies brought here more than a day ago go.
func hdtPruneCopies(root string, now time.Time) {
	list, _ := os.ReadDir(root)
	for _, e := range list {
		if fi, err := e.Info(); err == nil && now.Sub(fi.ModTime()) > 24*time.Hour {
			_ = os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
}

// hdtSafeName is a file name from another computer as one this computer
// takes, inside the folder it is put in.
func hdtSafeName(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, name)
	if strings.Trim(name, ". ") == "" {
		return "file"
	}
	return name
}

// hdtFilesTick is the clipboard's part of a build: files that came go on
// this clipboard.
func (a *App) hdtFilesTick(c *ui.Context, st *hdtRemoteState) {
	f := st.files
	if f == nil {
		return
	}
	if f.got != nil {
		if d, err := transfer.FileData(f.got...); err == nil {
			c.Services().WriteClipboardData(d)
			f.have = f.got
		}
		f.got = nil
	}
	if f.drop != nil {
		a.hdtSendFiles(st, f.drop, false)
		f.drop = nil
	}
}

// hdtFilesPill says how a transfer goes at the top left of the picture. A
// click stops it, gets what waits, or clears the note.
func (a *App) hdtFilesPill(c *ui.Context, p *theme.Palette, st *hdtRemoteState, x, y, fw float32) {
	f := st.files
	if f == nil {
		return
	}
	text, fg := "", p.Foreground
	switch {
	case f.name != "":
		pct := strconv.Itoa(int(min(99, f.done*100/max(f.total, 1)))) + "%"
		if f.up {
			text = i18n.T("herdr.remoteScreen.filesSending", "Sending {{name}} · {{percent}}", "name", f.name, "percent", pct)
		} else {
			text = i18n.T("herdr.remoteScreen.filesGetting", "Getting {{name}} · {{percent}}", "name", f.name, "percent", pct)
		}
	case f.offer != nil:
		var names []string
		var total int64
		for _, o := range f.offer.Files {
			names, total = append(names, o.Name), total+o.Size
		}
		text = i18n.T("herdr.remoteScreen.filesOffer", "Get {{name}} ({{size}})", "name", hdtFilesName(names), "size", aboutBytes(total))
	case f.note != "":
		if !time.Now().Before(f.noteEnd) {
			f.note = ""
		}
		text = f.note
		if f.failed {
			fg = p.Destructive
		}
	}
	if text == "" {
		return
	}
	pill := ui.Row(c.Key("hdt-files")).Absolute().Left(x+10).Top(y+10).MaxWidth(max(120, fw-20)).AlignItems(ui.Center).Gap(6).
		Radius(999).Border(1, p.Border.Alpha(0.7)).Background(p.Background).Padding(4, 11).Role(ui.RoleButton).Label(text)
	hdtShadowSm(pill).Children(func() {
		ui.Text(c, text).FontSize(12).LineHeight(16.0 / 12).TextColor(fg).SingleLine().Ellipsis("…").MinWidth(0)
		if f.name != "" || f.offer != nil {
			icon := hdtIconX
			if f.name == "" {
				icon = apIDownload
			}
			ui.Icon(c, icon).Size(12, 12).TextColor(p.MutedForeground).Shrink(0)
		}
	})
	if pill.Clicked() {
		switch {
		case f.name != "":
			f.stop()
		case f.offer != nil:
			a.hdtFetchFiles(st, *f.offer)
		default:
			f.note = ""
		}
	}
}
