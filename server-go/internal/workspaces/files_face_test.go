package workspaces

import (
	"bytes"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

// A file without a face answers 404 in JSON, as does one that isn't there:
// a client then draws a line with its name.
func TestFilesAbsFaceMisses(t *testing.T) {
	reg := router.New("")
	RegisterAbs(reg)
	dir := t.TempDir()
	zip := filepath.Join(dir, "a.zip")
	if err := os.WriteFile(zip, []byte("PK"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path, want string
		code       int
	}{
		{zip, "No preview of this file", 404},
		{filepath.Join(dir, "gone.pdf"), "File not found", 404},
		{"", "Absolute file path is required", 400},
		{"rel.pdf", "Absolute file path is required", 400},
	} {
		o := routetest.Obj(t, reg, "GET", "/api/files-abs-face?path="+url.QueryEscape(c.path), "", c.code)
		if o.Val("error") != c.want {
			t.Errorf("%q: %v", c.path, o)
		}
	}
}

// "~/x" is the file in this computer's home, for all three routes: a phone
// asks for the path as the agent wrote it.
func TestFilesAbsUnderHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.WriteFile(filepath.Join(home, "a b.md"), []byte("# Hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	reg := router.New("")
	RegisterAbs(reg)
	ask := func(route, path string, code int) *jsonx.Object {
		return routetest.Obj(t, reg, "GET", route+"?path="+url.QueryEscape(path), "", code)
	}
	if o := ask("/api/files-abs", "~/a b.md", 200); o.Val("content") != "# Hi" {
		t.Errorf("content: %v", o)
	}
	if o := ask("/api/files-abs-face", "~/a b.md", 404); o.Val("error") != "No preview of this file" {
		t.Errorf("face: %v", o)
	}
	if o := ask("/api/files-abs-binary", "~/gone.pdf", 404); o.Val("error") == "Absolute file path is required" {
		t.Errorf("binary: %v", o)
	}
}

// The answer says how large the file itself is.
func TestFilesAbsFaceSize(t *testing.T) {
	if runtime.GOOS == "linux" {
		if _, err := exec.LookPath("pdftoppm"); err != nil {
			t.Skip("no pdftoppm")
		}
	}
	var b bytes.Buffer
	var at []int
	b.WriteString("%PDF-1.4\n")
	for i, o := range []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 420 594] /Resources << >> >>",
	} {
		at = append(at, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	b.WriteString("xref\n0 4\n0000000000 65535 f \n")
	for _, o := range at {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size 4 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xref)
	p := filepath.Join(t.TempDir(), "报告（1 月版）.pdf")
	if err := os.WriteFile(p, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	reg := router.New("")
	RegisterAbs(reg)
	rec, err := routetest.Do(t, reg, "GET", "/api/files-abs-face?path="+url.QueryEscape(p), "")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/jpeg" || rec.Header().Get("X-Alma-File-Size") != fmt.Sprint(b.Len()) {
		t.Errorf("%d %v, the file has %d bytes", rec.Code, rec.Header(), b.Len())
	}
}
