package fileface

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// aPDF is a page of w × h points, its upper half dark.
func aPDF(w, h int) []byte {
	var b bytes.Buffer
	var at []int
	obj := func(s string) {
		at = append(at, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(at), s)
	}
	b.WriteString("%PDF-1.4\n")
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj("<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %d %d] /Contents 4 0 R /Resources << >> >>", w, h))
	ink := fmt.Sprintf("0.1 0.1 0.1 rg 0 %d %d %d re f", h/2, w, h/2)
	obj(fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(ink), ink))
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(at)+1)
	for _, o := range at {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(at)+1, xref)
	return b.Bytes()
}

// TestPDFFace: the system's own tool draws the first page, its proportions
// kept, from a name with spaces, Chinese and full-width brackets in it.
func TestPDFFace(t *testing.T) {
	if runtime.GOOS == "linux" {
		if _, err := exec.LookPath("pdftoppm"); err != nil {
			t.Skip("no pdftoppm")
		}
	}
	dir := filepath.Join(t.TempDir(), "交付 files")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name       string
		w, h       int
		want, high int
	}{
		{"季度报告 2027（1 月版）.pdf", 420, 594, 396, 560},
		{"slides & 'notes' $HOME.pdf", 960, 540, 880, 495},
	} {
		p := filepath.Join(dir, c.name)
		if err := os.WriteFile(p, aPDF(c.w, c.h), 0o644); err != nil {
			t.Fatal(err)
		}
		began := time.Now()
		body, err := New().Face(context.Background(), p)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		t.Logf("%s: %d bytes in %v", c.name, len(body), time.Since(began).Round(time.Millisecond))
		img, err := jpeg.Decode(bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		b := img.Bounds()
		if d := b.Dx() - c.want; d < -2 || d > 2 || b.Dy()-c.high < -2 || b.Dy()-c.high > 2 {
			t.Errorf("%s is %d × %d, want about %d × %d", c.name, b.Dx(), b.Dy(), c.want, c.high)
		}
		up, _, _, _ := img.At(b.Dx()/2, b.Dy()/4).RGBA()
		down, _, _, _ := img.At(b.Dx()/2, b.Dy()*3/4).RGBA()
		if up>>8 > 60 || down>>8 < 230 {
			t.Errorf("%s: ink %d above, paper %d below", c.name, up>>8, down>>8)
		}
	}
	broken := filepath.Join(dir, "broken.pdf")
	if err := os.WriteFile(broken, []byte("not a pdf at all"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := New().Face(context.Background(), broken); err == nil {
		t.Errorf("a broken file has a face of %d bytes", len(b))
	}
}

// fake is a Maker whose tool draws a w × h picture with a see-through half.
func fake(calls *atomic.Int32, w, h int, wait func(ctx context.Context) error) *Maker {
	m := New()
	m.draw = func(ctx context.Context, file, dir string) (string, error) {
		calls.Add(1)
		if wait != nil {
			if err := wait(ctx); err != nil {
				return "", err
			}
		}
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := range h / 2 {
			for x := range w {
				img.Set(x, y, color.NRGBA{20, 20, 20, 255})
			}
		}
		out := filepath.Join(dir, "x.png")
		f, err := os.Create(out)
		if err != nil {
			return "", err
		}
		defer f.Close()
		return out, png.Encode(f, img)
	}
	return m
}

func file(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestDrawnOnce: a dozen asking together wait for one drawing; a file
// written again is drawn again; what has no paper of its own gets white.
func TestDrawnOnce(t *testing.T) {
	var calls atomic.Int32
	m := fake(&calls, 100, 140, func(context.Context) error { time.Sleep(20 * time.Millisecond); return nil })
	p := file(t, "a.pdf")
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if b, err := m.Face(context.Background(), p); err != nil || len(b) == 0 {
				t.Errorf("%d bytes, %v", len(b), err)
			}
		}()
	}
	wg.Wait()
	if n := calls.Load(); n != 1 {
		t.Fatalf("drawn %d times", n)
	}
	b, _ := m.Face(context.Background(), p)
	img, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if r, _, _, _ := img.At(50, 120).RGBA(); r>>8 < 250 {
		t.Errorf("the see-through half is %d, not white", r>>8)
	}
	if err := os.WriteFile(p, []byte("xyz"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Face(context.Background(), p); err != nil || calls.Load() != 2 {
		t.Fatalf("after a change: %v, drawn %d times", err, calls.Load())
	}
}

// TestNoFace: names and files that have none, and one refused is not asked
// for again while it stays the same.
func TestNoFace(t *testing.T) {
	var calls atomic.Int32
	m := fake(&calls, 0, 0, func(context.Context) error { return errors.New("no") })
	for _, n := range []string{"a.html", "a.zip", "a", "a.go", "a.txt", "a.md"} {
		if _, err := m.Face(context.Background(), file(t, n)); !errors.Is(err, ErrNone) {
			t.Errorf("%s: %v", n, err)
		}
	}
	if _, err := m.Face(context.Background(), filepath.Join(t.TempDir(), "gone.pdf")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a missing file: %v", err)
	}
	folder := filepath.Join(t.TempDir(), "folder.pdf")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Face(context.Background(), folder); !errors.Is(err, ErrNone) {
		t.Errorf("a folder: %v", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("the tool was asked %d times", calls.Load())
	}
	p := file(t, "a.pdf")
	for range 3 {
		if _, err := m.Face(context.Background(), p); !errors.Is(err, ErrNone) {
			t.Errorf("%v", err)
		}
	}
	if calls.Load() != 1 {
		t.Errorf("a refused file was asked for %d times", calls.Load())
	}
}

// TestLeaves: whoever asked can stop waiting, and the drawing goes on for
// the next one.
func TestLeaves(t *testing.T) {
	var calls atomic.Int32
	hold := make(chan struct{})
	m := fake(&calls, 100, 100, func(context.Context) error { <-hold; return nil })
	p := file(t, "a.pdf")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := m.Face(ctx, p); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("%v", err)
	}
	close(hold)
	if b, err := m.Face(context.Background(), p); err != nil || len(b) == 0 || calls.Load() != 1 {
		t.Fatalf("%d bytes, %v, drawn %d times", len(b), err, calls.Load())
	}
}

// TestRoom: the kept faces stay within their room, the last ones first.
func TestRoom(t *testing.T) {
	var calls atomic.Int32
	m := fake(&calls, 100, 100, nil)
	first, second := file(t, "a.pdf"), file(t, "b.pdf")
	for _, p := range []string{first, second} {
		if _, err := m.Face(context.Background(), p); err != nil {
			t.Fatal(err)
		}
	}
	m.mu.Lock()
	m.bytes += room // as if they were large
	m.mu.Unlock()
	third := file(t, "c.pdf")
	if _, err := m.Face(context.Background(), third); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	n := len(m.faces)
	m.mu.Unlock()
	if n != 1 {
		t.Fatalf("%d faces kept", n)
	}
	if _, err := m.Face(context.Background(), third); err != nil || calls.Load() != 3 {
		t.Fatalf("the newest was drawn again: %v, %d", err, calls.Load())
	}
}
