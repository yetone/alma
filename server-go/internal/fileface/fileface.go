// Package fileface makes the face of a file: its first page, as a picture
// small enough to lie under a message. A chat that hands over a report shows
// the report, not an icon that stands for every report there is.
//
// The system's own tools draw it, those that are on the computer already:
// Quick Look on a Mac, the PDF engine Windows has, poppler on Linux. What
// they can't draw has no face, and the chat names the file in a line.
package fileface

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png" // what the tools write
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/draw"
)

const (
	// tall and wide are the box a face fits in: a sheet 150 points tall on
	// a phone of three pixels a point, a slide as wide as it gets there.
	tall = 560
	wide = 880
	// drawn is the longer side asked of the tools; it is scaled down from.
	drawn = 1000

	quality = 84
	// patience is what one drawing may take. A file in a folder the Mac
	// guards waits for the user's answer, and that may never come.
	patience = 10 * time.Second
	// again is when a drawing that ran out of it is tried anew.
	again = time.Minute
	// room is what the kept faces may take together.
	room = 6 << 20
	// most is the largest file drawn; a video is read in parts, whatever
	// its size.
	most = 512 << 20
)

// ErrNone: the file has no face here.
var ErrNone = errors.New("no preview of this file")

type key struct {
	path string
	size int64
	mod  int64
}

type face struct {
	body []byte
	err  error
	at   time.Time
	used uint64
	done chan struct{}
}

// Maker draws faces and keeps the last ones.
type Maker struct {
	mu    sync.Mutex
	faces map[key]*face
	bytes int
	clock uint64
	turn  chan struct{} // two drawn at once: a reply can hand over a dozen
	draw  func(ctx context.Context, file, dir string) (string, error)
}

// New is a Maker that uses this system's tool.
func New() *Maker {
	return &Maker{faces: map[key]*face{}, turn: make(chan struct{}, 2), draw: drawFace}
}

// Can reports whether a file of this name may have a face here.
func Can(path string) bool {
	return kinds[strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")]
}

// Face is the JPEG of path's first page. It waits for the drawing, not
// longer than ctx; ErrNone when there is none.
func (m *Maker) Face(ctx context.Context, path string) ([]byte, error) {
	if !Can(path) {
		return nil, ErrNone
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() && !st.IsDir() || st.Size() == 0 || st.Size() > most && !film(path) || away(st) {
		return nil, ErrNone
	}
	if st.IsDir() && !bundle(path) {
		return nil, ErrNone
	}
	k := key{path, st.Size(), st.ModTime().UnixNano()}
	m.mu.Lock()
	m.clock++
	f := m.faces[k]
	if f != nil && errors.Is(f.err, context.DeadlineExceeded) && time.Since(f.at) > again {
		f = nil
	}
	if f == nil {
		f = &face{done: make(chan struct{})}
		m.faces[k] = f
		go m.make(k, f)
	}
	f.used = m.clock
	m.mu.Unlock()
	select {
	case <-f.done:
		if f.err != nil {
			return nil, ErrNone
		}
		return f.body, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (m *Maker) make(k key, f *face) {
	m.turn <- struct{}{}
	body, err := m.one(k.path)
	<-m.turn
	m.mu.Lock()
	f.body, f.err, f.at = body, err, time.Now()
	m.bytes += len(body)
	for m.bytes > room || len(m.faces) > 512 {
		var old key
		var of *face
		for ok, c := range m.faces {
			if c != f && !c.at.IsZero() && (of == nil || c.used < of.used) {
				old, of = ok, c
			}
		}
		if of == nil {
			break
		}
		m.bytes -= len(of.body)
		delete(m.faces, old)
	}
	m.mu.Unlock()
	close(f.done)
}

// one draws path in a folder of its own, which goes with everything in it.
func (m *Maker) one(path string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "alma-face-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	out, err := m.draw(ctx, path, dir)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	f, err := os.Open(out)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, err
	}
	return onPaper(img)
}

// onPaper is img in its box, on white where it has none of its own.
func onPaper(img image.Image) ([]byte, error) {
	b := img.Bounds()
	if b.Dx() < 8 || b.Dy() < 8 {
		return nil, ErrNone
	}
	ratio := min(1, float64(tall)/float64(b.Dy()), float64(wide)/float64(b.Dx()))
	dst := image.NewRGBA(image.Rect(0, 0, max(1, int(float64(b.Dx())*ratio+.5)), max(1, int(float64(b.Dy())*ratio+.5))))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Over, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// sound: a PDF begins as one (within the first KB, as readers allow);
// other kinds are the tool's to judge.
func sound(path string) bool {
	if !strings.EqualFold(filepath.Ext(path), ".pdf") {
		return true
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 1024)
	n, _ := io.ReadFull(f, head)
	return bytes.Contains(head[:n], []byte("%PDF"))
}

func film(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4", ".mov", ".m4v":
		return true
	}
	return false
}

// bundle: a document that is a folder (Pages, Keynote and Numbers write
// those too).
func bundle(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".pages", ".key", ".numbers", ".rtfd":
		return true
	}
	return false
}

func set(names string) map[string]bool {
	m := map[string]bool{}
	for _, n := range strings.Fields(names) {
		m[n] = true
	}
	return m
}
