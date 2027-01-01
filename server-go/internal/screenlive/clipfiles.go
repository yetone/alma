package screenlive

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// Files through the clipboard, between two computers (X: @Tomyu_2034). A
// file copied here is offered to a viewer that asked for them (?files=1)
// by name, size and an id the viewer fetches it with (Hub.ClipFile); files
// the viewer uploaded are put on this computer's clipboard, as files.

const (
	// clipFilesMax is how many files one copy may offer or bring.
	clipFilesMax = 200
	// ClipFileChunk is one answer's part of a file.
	ClipFileChunk = 2 << 20
)

func clipFilesKey(paths []string) string { return strings.Join(paths, "\n") }

// lookClipboard reads the clipboard: with its files for a viewer that
// takes them.
func (s *Session) lookClipboard(last *string) (text string, files []string, looked, ok bool) {
	if s.opts.Files && s.d.LookClipboard != nil {
		return s.d.LookClipboard(s.ctx, last)
	}
	text, ok = s.d.ReadClipboard(s.ctx)
	return text, nil, false, ok
}

// clipFilesLocked handles the files of a look; true: they are what was
// copied, and the text beside them (their names) stays here.
func (s *Session) clipFilesLocked(files []string, looked, first bool) bool {
	if !looked {
		return false
	}
	key := clipFilesKey(files)
	if key == s.lastClipFiles {
		return key != ""
	}
	s.lastClipFiles = key
	if key == "" {
		return false
	}
	if !first {
		s.offerClipFilesLocked(files)
	}
	return true
}

func (s *Session) offerClipFilesLocked(paths []string) {
	var list []any
	folders, offers := 0, map[string]string{}
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil {
			continue
		}
		if !st.Mode().IsRegular() {
			folders++
			continue
		}
		if len(list) == clipFilesMax {
			break
		}
		var b [16]byte
		_, _ = rand.Read(b[:])
		id := hex.EncodeToString(b[:])
		offers[id] = p
		list = append(list, obj("id", id, "name", filepath.Base(p), "size", float64(st.Size())))
	}
	if len(list) == 0 && folders == 0 {
		return
	}
	h := s.hub
	h.mu.Lock()
	if h.clipOffers == nil {
		h.clipOffers = map[int]map[string]string{}
	}
	h.clipOffers[s.id] = offers // the copy before can't be fetched any more
	h.mu.Unlock()
	if list == nil {
		list = []any{}
	}
	s.sendLocked(obj("type", "clipboard_files", "files", list, "folders", folders))
}

// ClipFile is the path of a file offered to a viewer still connected.
func (h *Hub) ClipFile(id string) (string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, offers := range h.clipOffers {
		if p, ok := offers[id]; ok && id != "" {
			return p, true
		}
	}
	return "", false
}

// acceptClipFilesLocked puts files uploaded here on the clipboard, and
// pastes them when asked.
func (s *Session) acceptClipFilesLocked(msg *jsonx.Object) {
	list, _ := msg.Val("paths").([]any)
	var paths []string
	for _, v := range list {
		if p, ok := v.(string); ok && filepath.IsAbs(p) && !strings.ContainsAny(p, "\x00\r\n") && len(paths) < clipFilesMax {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 || s.d.WriteClipboardFiles == nil {
		return
	}
	paste := msg.Val("paste") == true
	if s.d.DryRun {
		s.d.Logf("[screen-live] dry-run clipboard files %s", jsonx.MarshalString(obj("files", len(paths), "paste", paste)))
		return
	}
	s.lastClipFiles = clipFilesKey(paths) // not offered back
	s.enqueueLocked(func() {
		if err := s.d.WriteClipboardFiles(context.Background(), paths); err != nil {
			s.mu.Lock()
			s.sendErrorLocked("Couldn't put the files on the clipboard: "+errMessage(err), false, "", false)
			s.mu.Unlock()
		}
	})
	if paste {
		a := obj("kind", "key", "key", "cmd+v")
		setTarget(a, s.displayID, nil)
		s.remoteNowLocked(a)
	}
}
