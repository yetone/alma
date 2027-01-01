package linuxscreen

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/screenlive"
)

// fakeSrc is an X server as the screen sees it: no socket, no real X.
type fakeSrc struct {
	mu            sync.Mutex
	width, height int
	mons          []XMonitor
	monReads      int
	closed        bool
	xwayland      bool
	black         bool
	shotErr       error
	rects         []Rect
}

func (f *fakeSrc) Width() int            { f.mu.Lock(); defer f.mu.Unlock(); return f.width }
func (f *fakeSrc) Height() int           { f.mu.Lock(); defer f.mu.Unlock(); return f.height }
func (f *fakeSrc) Closed() bool          { f.mu.Lock(); defer f.mu.Unlock(); return f.closed }
func (f *fakeSrc) Xwayland() bool        { return f.xwayland }
func (f *fakeSrc) Close()                { f.mu.Lock(); f.closed = true; f.mu.Unlock() }
func (f *fakeSrc) Describe() string      { return "fake X" }
func (f *fakeSrc) set(fn func(*fakeSrc)) { f.mu.Lock(); fn(f); f.mu.Unlock() }

func (f *fakeSrc) Monitors() ([]XMonitor, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.monReads++
	return f.mons, nil
}

func (f *fakeSrc) Shot(maxWidth, quality float64, rect *Rect) (X11Shot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return X11Shot{}, errors.New("closed")
	}
	if f.shotErr != nil {
		f.closed = true
		return X11Shot{}, f.shotErr
	}
	f.rects = append(f.rects, *rect)
	return X11Shot{Data: "jpeg", Width: int(rect.Width), Height: int(rect.Height), Black: f.black}, nil
}

type x11Rig struct {
	srcs   []*fakeSrc
	next   func() *fakeSrc
	opens  int
	keys   [][]string
	locked bool
	now    time.Time
	logs   []string
	mu     sync.Mutex
}

func (r *x11Rig) opts() X11ScreenOptions {
	return X11ScreenOptions{
		Shown: ":0",
		Open: func() (XSource, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.opens++
			s := r.next()
			if s == nil {
				return nil, errors.New("connection refused")
			}
			r.srcs = append(r.srcs, s)
			return s, nil
		},
		IsLocked: func() bool { r.mu.Lock(); defer r.mu.Unlock(); return r.locked },
		Xdotool: func(args []string) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.keys = append(r.keys, args)
			return nil
		},
		Now: func() time.Time { r.mu.Lock(); defer r.mu.Unlock(); return r.now },
		Logf: func(f string, a ...any) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.logs = append(r.logs, f)
		},
	}
}

func twoMonitors() *fakeSrc {
	return &fakeSrc{width: 3840, height: 1080, mons: []XMonitor{
		{Name: "HDMI-1", X: 0, Y: 0, Width: 1920, Height: 1080},
		{Name: "DP-1", X: 1920, Y: 0, Width: 1920, Height: 1080, Primary: true},
	}}
}

func codeOf(err error) string {
	var c *screenlive.CodedError
	if errors.As(err, &c) {
		return c.Code
	}
	return ""
}

func TestG202gX11ScreenOpenProblems(t *testing.T) {
	r := &x11Rig{next: func() *fakeSrc { return nil }}
	s, p := OpenX11Screen(r.opts())
	if s != nil || p == nil || p.Message != "Can't capture the X display :0: connection refused" || p.Xwayland {
		t.Fatalf("%v %+v", s, p)
	}
	r = &x11Rig{next: func() *fakeSrc { return &fakeSrc{width: 10, height: 10, xwayland: true} }}
	s, p = OpenX11Screen(r.opts())
	if s != nil || p == nil || p.Message != XwaylandMessage(":0") || !p.Xwayland || !r.srcs[0].Closed() {
		t.Fatalf("%v %+v", s, p)
	}
}

func TestG202gX11ScreenShots(t *testing.T) {
	r := &x11Rig{next: twoMonitors}
	s, p := OpenX11Screen(r.opts())
	if p != nil {
		t.Fatal(p)
	}
	defer s.Close()
	ctx := context.Background()
	if !s.HonorsCursor {
		t.Fatal("cursor")
	}
	ds, err := s.Displays(ctx)
	if err != nil || len(ds) != 2 || ds[0].Name != "HDMI-1" || !ds[1].Primary || ds[1].ID != 1 {
		t.Fatalf("%+v %v", ds, err)
	}
	// The primary unless asked: DP-1, to the right of HDMI-1.
	f, err := s.Shot(ctx, screenlive.OwnShot{MaxWidth: 1280, Quality: 0.6})
	if err != nil || f.Data != "jpeg" || f.Width != 1920 {
		t.Fatalf("%+v %v", f, err)
	}
	zero := int64(0)
	if _, err := s.Shot(ctx, screenlive.OwnShot{DisplayID: &zero, MaxWidth: 1280, Quality: 0.6}); err != nil {
		t.Fatal(err)
	}
	src := r.srcs[0]
	if want := []Rect{{X: 1920, Width: 1920, Height: 1080}, {Width: 1920, Height: 1080}}; !reflect.DeepEqual(src.rects, want) {
		t.Fatal(src.rects)
	}

	// Input lands where the display is, on the X screen.
	in := jsonx.NewObject()
	in.Set("kind", "pointer")
	in.Set("action", "click")
	in.Set("x", 0.5)
	in.Set("y", 0.5)
	in.Set("display_id", 1.0)
	if err := s.Input(ctx, in); err != nil {
		t.Fatal(err)
	}
	if want := []string{"mousemove", "2880", "540", "click", "1"}; !reflect.DeepEqual(r.keys[len(r.keys)-1], want) {
		t.Fatal(r.keys)
	}

	// A monitor unplugged: the root shrank, so the monitors are read again.
	reads := src.monReads
	src.set(func(f *fakeSrc) {
		f.width = 1920
		f.mons = f.mons[:1]
	})
	if _, err := s.Shot(ctx, screenlive.OwnShot{MaxWidth: 1280, Quality: 0.6}); err != nil {
		t.Fatal(err)
	}
	if src.monReads != reads+1 {
		t.Fatal(src.monReads, reads)
	}
	if _, err := s.Shot(ctx, screenlive.OwnShot{MaxWidth: 1280, Quality: 0.6}); err != nil {
		t.Fatal(err)
	}
	if got := src.rects[len(src.rects)-1]; got != (Rect{Width: 1920, Height: 1080}) {
		t.Fatal(got)
	}
}

func TestG202gX11ScreenReconnects(t *testing.T) {
	r := &x11Rig{next: twoMonitors}
	s, _ := OpenX11Screen(r.opts())
	ctx := context.Background()
	r.srcs[0].set(func(f *fakeSrc) { f.shotErr = errors.New("broken pipe") })
	if _, err := s.Shot(ctx, screenlive.OwnShot{MaxWidth: 640, Quality: 0.5}); err == nil {
		t.Fatal("no error")
	}
	// The next shot opens the display again.
	if _, err := s.Shot(ctx, screenlive.OwnShot{MaxWidth: 640, Quality: 0.5}); err != nil || r.opens != 2 {
		t.Fatal(err, r.opens)
	}
	// Still down: the shot says so.
	r.srcs[1].set(func(f *fakeSrc) { f.shotErr = errors.New("broken pipe") })
	_, _ = s.Shot(ctx, screenlive.OwnShot{MaxWidth: 640, Quality: 0.5})
	r.next = func() *fakeSrc { return nil }
	if _, err := s.Shot(ctx, screenlive.OwnShot{MaxWidth: 640, Quality: 0.5}); err == nil || err.Error() != "connection refused" {
		t.Fatal(err)
	}
	// Closed: the current one goes and none is opened again.
	r.next = twoMonitors
	s.Close()
	if _, err := s.Shot(ctx, screenlive.OwnShot{MaxWidth: 640, Quality: 0.5}); err == nil || r.opens != 3 {
		t.Fatal(err, r.opens)
	}
}

func TestG202gX11ScreenBlack(t *testing.T) {
	r := &x11Rig{next: twoMonitors, now: time.Unix(1000, 0)}
	s, _ := OpenX11Screen(r.opts())
	defer s.Close()
	ctx := context.Background()
	r.srcs[0].set(func(f *fakeSrc) { f.black = true })
	shot := func() error {
		_, err := s.Shot(ctx, screenlive.OwnShot{MaxWidth: 640, Quality: 0.5})
		return err
	}
	err := shot()
	if codeOf(err) != "black" || err.Error() != X11BlackMessage(":0") {
		t.Fatal(err)
	}
	if want := [][]string{{"key", "shift"}}; !reflect.DeepEqual(r.keys, want) {
		t.Fatal(r.keys)
	}
	// Not woken again within LockWakeEvery.
	r.now = r.now.Add(LockWakeEvery - time.Second)
	_ = shot()
	if len(r.keys) != 1 {
		t.Fatal(r.keys)
	}
	r.now = r.now.Add(time.Second)
	_ = shot()
	if len(r.keys) != 2 {
		t.Fatal(r.keys)
	}
	// Lit again.
	r.srcs[0].set(func(f *fakeSrc) { f.black = false })
	if err := shot(); err != nil {
		t.Fatal(err)
	}

	// Locked and black: the phone is told to type the password.
	r.locked = true
	r.srcs[0].set(func(f *fakeSrc) { f.black = true })
	if err := shot(); codeOf(err) != "locked" {
		t.Fatal(err)
	}
	// Locked with the lock screen showing: it is shown.
	r.srcs[0].set(func(f *fakeSrc) { f.black = false })
	if err := shot(); err != nil {
		t.Fatal(err)
	}
}
