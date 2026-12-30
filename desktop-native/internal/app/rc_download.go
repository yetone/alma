package app

// rc_download.go: native Save As download for files on another computer.
//
// When desktop-native (webFileUI == false) is connected to a remote host
// (LAN-direct / alma-relay), an SSH remote workspace, or a remote Herdr pane,
// file cards, menus, the Files tree, the preview header and the Outputs panel
// all reach the file through alma-server's streaming binary routes. These
// helpers ask the OS where to save it (mygo.Dialog.Save) and land the bytes
// there atomically, then say where it went with c4DownloadDone. Local chats
// and web builds keep their existing behaviour untouched.

import (
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// rcSaveAsk asks where to save a remote file (tests replace it).
var rcSaveAsk = func(a *App, def string) (string, error) {
	win := a.win
	if win == nil {
		win = mygo.FocusedWindow()
	}
	if win == nil && !mygo.App.IsReady() {
		return "", os.ErrInvalid
	}
	return mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent:            win,
		Title:             webDownloadLabel(),
		DefaultPath:       def,
		CreateDirectories: true,
	})
}

// rcSanitizeSaveName makes a remote file's base name safe on this computer:
// characters Windows forbids become '_', trailing spaces and dots go, and an
// empty or dot-only result falls back to "file".
func rcSanitizeSaveName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r < 0x20, strings.ContainsRune(`<>:"/\|?*`, r):
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	s := strings.TrimSpace(b.String())
	s = strings.TrimRight(s, ". ")
	s = strings.TrimSpace(s)
	if s == "" || s == "." || s == ".." {
		return "file"
	}
	return s
}

// rcDefaultSavePath is the suggested save path for a remote file: its
// sanitised name in the user's Downloads folder when that exists, else the
// bare name.
func rcDefaultSavePath(rawName string) string {
	name := "file"
	if !strings.HasSuffix(rawName, "/") && !strings.HasSuffix(rawName, `\`) {
		name = rcSanitizeSaveName(rcBase(rawName))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dl := filepath.Join(home, "Downloads")
		if fi, err := os.Stat(dl); err == nil && fi.IsDir() {
			return filepath.Join(dl, name)
		}
	}
	return name
}

// artCanRemoteDownload reports whether s's files live on another computer
// and can be downloaded natively (desktop-native only).
func (a *App) artCanRemoteDownload(s *artState) bool {
	return !webFileUI && s != nil && (a.artSide(s).remote || a.artWorkspaceIsRemote(s))
}

// rcCanDownload reports whether the chat's computer is a remote one
// (desktop-native only).
func (a *App) rcCanDownload() bool {
	return !webFileUI && a.rcSide().remote
}

// rcStreamToPath streams a file into dest atomically: fetch writes to a
// temp file beside dest, which is moved into place only once whole. A
// failed or canceled fetch leaves no partial file behind.
func rcStreamToPath(fetch func(tmpPath string) error, dest string) error {
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".alma-dl-*.part")
	if err != nil {
		return err
	}
	tmpPath := f.Name()
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := fetch(tmpPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := k1DlMove(tmpPath, dest); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// rcDownloadURL asks where to save and streams href there on a background
// goroutine, then reports the outcome. Cancel is silent.
func (a *App) rcDownloadURL(cl *api.Client, href, name string) {
	go func() {
		dest, err := rcSaveAsk(a, rcDefaultSavePath(name))
		if err != nil {
			a.update(func() { a.c4DownloadDone("", err) })
			return
		}
		if dest == "" {
			return
		}
		err = rcStreamToPath(func(tmpPath string) error {
			return cl.DownloadFile(a.ctx, href, tmpPath)
		}, dest)
		a.update(func() { a.c4DownloadDone(dest, err) })
	}()
}

// sideDownloadPath downloads the file p on sd's computer to this one,
// through the same server route the browser mode uses.
func (a *App) sideDownloadPath(sd rcSide, p string) {
	cl := sd.cl
	if cl == nil {
		cl = a.client
	}
	var wsID, wsPath string
	if s := a.artS(); s != nil && s.wsID != "" && (!sd.remote || s.cl(a) == cl) {
		wsID, wsPath = s.wsID, s.wsPath
	} else if !sd.remote {
		if w := a.cvThreadWorkspace(); w != nil {
			wsID, wsPath = w.ID, w.Path
		}
	}
	href, name := webWorkspaceDownloadURL(cl, wsID, wsPath, p)
	if href == "" {
		return
	}
	a.rcDownloadURL(cl, href, name)
}

// artDownloadFile downloads the file p of the Artifacts dock's workspace s
// (workspace-relative, SSH remote workspace or external absolute path).
func (a *App) artDownloadFile(s *artState, p string) {
	if s == nil {
		s = a.artS()
	}
	cl := a.client
	var wsID, wsPath string
	if s != nil {
		cl = s.cl(a)
		wsID, wsPath = s.wsID, s.wsPath
	}
	href, name := webWorkspaceDownloadURL(cl, wsID, wsPath, p)
	if href == "" {
		return
	}
	a.rcDownloadURL(cl, href, name)
}

// hdcDownloadSent downloads a file a remote Herdr pane sent (served by its
// host's sent-file route) to this computer. The cached copy stays for later
// previews: only its bytes are copied to dest.
func (a *App) hdcDownloadSent(sel *hdcSel, abs string) {
	if sel == nil || !(sel.Remote || sel.Machine != "") || hdcSentURL(sel, abs) == "" {
		a.sideDownloadPath(a.hdcSide(), abs)
		return
	}
	go func() {
		dest, err := rcSaveAsk(a, rcDefaultSavePath(abs))
		if err != nil {
			a.update(func() { a.c4DownloadDone("", err) })
			return
		}
		if dest == "" {
			return
		}
		local, err := a.hdcSentDownload(sel, abs)
		if err == nil {
			err = rcStreamToPath(func(tmpPath string) error {
				return rcCopyFile(local, tmpPath)
			}, dest)
		}
		a.update(func() { a.c4DownloadDone(dest, err) })
	}()
}

// rcCopyFile copies src's bytes to dst, truncating dst.
func rcCopyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
