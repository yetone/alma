package workspaces

import (
	"errors"
	"net/http"
	"os"
	"strconv"

	"github.com/yetone/alma/server-go/internal/fileface"
	"github.com/yetone/alma/server-go/internal/httpx"
)

// AbsFaceGroup is the first page of a file, as a picture.
const AbsFaceGroup = "files-abs-face"

// faceSizeHeader is the file's own size, which a phone writes under the
// sheet: with it here one question brings all it draws.
const faceSizeHeader = "X-Alma-File-Size"

var faces = fileface.New()

// absFace is GET /api/files-abs-face?path=: a JPEG of the file's first page
// (internal/fileface). 404 for a file that has none here, as a server from
// before it answers every file.
func absFace(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	q, ok := query(r)
	if !ok {
		return errDefer
	}
	p, abs, ok := absPath(q)
	if !ok || !abs {
		httpx.Error(w, r, 400, "Absolute file path is required")
		return nil
	}
	body, err := faces.Face(r.Context(), p)
	switch {
	case errors.Is(err, os.ErrNotExist):
		httpx.Error(w, r, 404, "File not found")
	case err != nil:
		httpx.Error(w, r, 404, "No preview of this file")
	default:
		w.Header().Set("Cache-Control", "private, no-cache")
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			w.Header().Set(faceSizeHeader, strconv.FormatInt(st.Size(), 10))
		}
		httpx.Send(w, r, 200, "image/jpeg", body)
	}
	return nil
}
