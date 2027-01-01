//go:build !js

package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPDFPreviewCMaps(t *testing.T) {
	s := &apServer{base: "http://127.0.0.1:12345/token"}
	doc := apPdfDoc(s.base, s.fileURL("file.pdf"), 1)
	if !strings.Contains(doc, "cMapUrl: '"+s.base+"/a/cmaps/'") || !strings.Contains(doc, "cMapPacked: true") {
		t.Fatal("PDF.js must load packed CMaps from the preview server")
	}
	for _, name := range []string{"UniGB-UCS2-H", "Adobe-GB1-UCS2", "UniJIS-UCS2-H", "UniKS-UCS2-H", "UniCNS-UCS2-H"} {
		r := httptest.NewRequest(http.MethodGet, s.base+"/a/cmaps/"+name+".bcmap", nil)
		w := httptest.NewRecorder()
		s.asset(w, r)
		if w.Code != http.StatusOK || w.Body.Len() == 0 || w.Header().Get("Content-Type") != "application/octet-stream" {
			t.Errorf("%s: status %d, %d bytes, %q", name, w.Code, w.Body.Len(), w.Header().Get("Content-Type"))
		}
	}
	for _, name := range []string{"cmaps/LICENSE", "cmaps/sub/UniGB-UCS2-H.bcmap", "cmaps/../pdf.min.mjs", "other/pdf.min.mjs"} {
		w := httptest.NewRecorder()
		s.asset(w, httptest.NewRequest(http.MethodGet, s.base+"/a/"+name, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("unexpected asset %s: status %d", name, w.Code)
		}
	}
}
