package app

import (
	"strings"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// webDownloadLabel is the label of the browser-mode Download file action.
func webDownloadLabel() string {
	return i18n.T("chat.downloadFile", "Download file")
}

// webWorkspaceDownloadURL builds the server URL and suggested filename for
// downloading p from alma-server in a browser. Workspace files (including SSH
// remote workspaces) go through /api/workspaces/:id/files-binary/...?download=1;
// external absolute paths go through /api/files-abs-binary?path=...&download=1.
func webWorkspaceDownloadURL(cl *api.Client, wsID, wsPath, p string) (href, filename string) {
	if cl == nil {
		return "", ""
	}
	p = strings.TrimSpace(p)
	if p == "" {
		return "", ""
	}
	filename = rcBase(p)
	if wsID != "" {
		if !c1ArtIsAbs(p) {
			return cl.ArtBinaryURL(wsID, p) + "?download=1", filename
		}
		if wsPath != "" {
			if rel, inWs := c1ArtRelPath(p, wsPath); inWs && rel != "" {
				return cl.ArtBinaryURL(wsID, rel) + "?download=1", filename
			}
		}
	}
	if !c1ArtIsAbs(p) {
		return "", ""
	}
	return cl.ArtExternalBinaryURL(p) + "&download=1", filename
}

// webDownloadArtFile downloads a file shown in the Artifacts dock (Files tree,
// file preview, Outputs panel, or inline file ref) to the browser's computer.
func (a *App) webDownloadArtFile(s *artState, p string) {
	if s == nil {
		s = a.artS()
	}
	// The artifacts dock can disappear between the click event and this
	// action.  In that window there is no client to build a download URL with.
	if s == nil {
		return
	}
	cl := s.extCl(a)
	href, name := webWorkspaceDownloadURL(cl, s.wsID, s.wsPath, p)
	if href == "" {
		return
	}
	webDownloadURL(href, name)
}

// webDownloadPath downloads an absolute path (end-of-turn resource card, Herdr
// file card/link, Sources menu) on sd's server to the browser's computer.
func (a *App) webDownloadPath(sd rcSide, p string) {
	if sd.machine != "" {
		if c, u := sd.fileURL(p); c != nil {
			webDownloadURL(u, rcBase(p))
		}
		return
	}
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
	webDownloadURL(href, name)
}
