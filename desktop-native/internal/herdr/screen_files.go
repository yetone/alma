package herdr

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Files through the clipboard of a computer whose screen shows here
// (server-go/internal/screenlive/clipfiles.go).

// ClipOffer is what was copied there: files to fetch by id, and how many
// folders were among them, which don't travel.
type ClipOffer struct {
	Files   []ClipOffered
	Folders int
}

// ClipOffered is one file of an offer.
type ClipOffered struct {
	ID, Name string
	Size     int64
}

// screenPart is one request's part of a file, small enough to get through
// a slow relay inside the request's time.
const screenPart = 2 << 20

func clipOfferOf(msg map[string]any) ClipOffer {
	o := ClipOffer{Folders: int(num(msg["folders"]))}
	list, _ := msg["files"].([]any)
	for _, v := range list {
		m, _ := v.(map[string]any)
		id, _ := m["id"].(string)
		name, _ := m["name"].(string)
		if id != "" && name != "" {
			o.Files = append(o.Files, ClipOffered{ID: id, Name: name, Size: int64(num(m["size"]))})
		}
	}
	return o
}

// ClipboardFiles puts files uploaded there on its clipboard; paste pastes
// them too.
func (l *ScreenLive) ClipboardFiles(paths []string, paste bool) {
	l.rtc.input(map[string]any{"type": "clipboard_files", "paths": paths, "paste": paste})
}

// tries runs f until it works, three times at most, for a link that drops.
func tries(ctx context.Context, f func() error) error {
	var err error
	for i := range 3 {
		if err = f(); err == nil || ctx.Err() != nil {
			return err
		}
		var said *AgentError
		if errors.As(err, &said) { // an answer, not a broken link
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(i+1) * time.Second):
		}
	}
	return err
}

func answerError(r Response) error {
	if m, ok := r.JSON.(map[string]any); ok {
		if s, ok := m["error"].(string); ok && s != "" {
			return &AgentError{Message: s}
		}
	}
	return &AgentError{Message: fmt.Sprintf("HTTP %d", r.Status)}
}

// partLanded: the part sent again had got there, only its answer was lost.
func partLanded(r Response, next int64) bool {
	return r.Status == http.StatusConflict && strings.HasSuffix(answerError(r).Error(), "expected offset "+strconv.FormatInt(next, 10))
}

// UploadFile sends the file at path in parts, of any size, and answers
// where it is there. sent hears how far it got.
func (b *Backend) UploadFile(ctx context.Context, path string, sent func(int64)) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	var id [16]byte
	_, _ = rand.Read(id[:])
	base := "/api/herdr/upload?name=" + url.QueryEscape(filepath.Base(path)) + "&upload=" + hex.EncodeToString(id[:]) + "&offset="
	buf := make([]byte, screenPart)
	for off := int64(0); ; {
		n, err := io.ReadFull(io.NewSectionReader(f, off, screenPart), buf)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return "", err
		}
		next := off + int64(n)
		done := next >= fi.Size() || n < screenPart
		u := base + strconv.FormatInt(off, 10)
		if done {
			u += "&done=1"
		}
		var r Response
		tried := 0
		err = tries(ctx, func() (err error) {
			tried++
			r, err = b.Request(ctx, http.MethodPost, u, bytes.NewReader(buf[:n]), map[string]string{"content-type": "application/octet-stream"})
			return err
		})
		if err != nil {
			return "", err
		}
		if !r.OK && !(tried > 1 && !done && partLanded(r, next)) {
			return "", answerError(r)
		}
		sent(next)
		if done {
			m, _ := r.JSON.(map[string]any)
			if p, ok := m["path"].(string); ok && p != "" {
				return p, nil
			}
			return "", answerError(r)
		}
		off = next
	}
}

// FetchClip writes an offered file to w. got hears how far it came.
func (b *Backend) FetchClip(ctx context.Context, f ClipOffered, w io.Writer, got func(int64)) error {
	for off := int64(0); off < f.Size; {
		var r Response
		err := tries(ctx, func() (err error) {
			r, err = b.Request(ctx, http.MethodGet, "/api/herdr/screen-file?id="+url.QueryEscape(f.ID)+"&offset="+strconv.FormatInt(off, 10), nil, nil)
			return err
		})
		if err != nil {
			return err
		}
		if !r.OK {
			return answerError(r)
		}
		if len(r.Raw) == 0 { // it got shorter meanwhile
			return nil
		}
		if _, err := w.Write(r.Raw); err != nil {
			return err
		}
		off += int64(len(r.Raw))
		got(off)
	}
	return nil
}
