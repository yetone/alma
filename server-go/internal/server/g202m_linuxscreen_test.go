package server

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/capturehost"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/linuxscreen"
	"github.com/yetone/alma/server-go/internal/screenlive"
)

// linuxFake is the computer as the Linux screen reaches it: the native
// app's routes, the environment, the tools and the clock, all in-test.
type linuxFake struct {
	mu      sync.Mutex
	host    bool
	hostAt  int // HasHost turns true after this many sleeps (0: never)
	env     map[string]string
	ran     []string
	out     map[string]string
	grabs   []capturehost.ScreenShotArgs
	grabErr error
	sleeps  int
	now     time.Time
	portal  *linuxscreen.PortalOptions
}

func (f *linuxFake) HasHost() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.host || (f.hostAt > 0 && f.sleeps >= f.hostAt)
}

func (f *linuxFake) Session() map[string]string { return nil }

func (f *linuxFake) ScreenGrab(_ context.Context, a capturehost.ScreenShotArgs) (*capturehost.ScreenFrame, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.grabs = append(f.grabs, a)
	if f.grabErr != nil {
		return nil, f.grabErr
	}
	return &capturehost.ScreenFrame{Data: "anBn", Width: 1280, Height: 720}, nil
}

func (f *linuxFake) of(prefix string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.ran {
		if strings.HasPrefix(r, prefix) {
			out = append(out, r)
		}
	}
	return out
}

func (f *linuxFake) reach() linuxReach {
	return linuxReach{
		Getenv: func(k string) string { f.mu.Lock(); defer f.mu.Unlock(); return f.env[k] },
		Setenv: func(k, v string) { f.mu.Lock(); defer f.mu.Unlock(); f.env[k] = v },
		Unsetenv: func(k string) {
			f.mu.Lock()
			defer f.mu.Unlock()
			delete(f.env, k)
		},
		Run: func(tool string, args []string, _ time.Duration) ([]byte, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			line := tool + " " + strings.Join(args, " ")
			f.ran = append(f.ran, line)
			if v, ok := f.out[line]; ok {
				return []byte(v), nil
			}
			if tool == "xdotool" {
				return nil, nil
			}
			return nil, errors.New(tool + " is not here")
		},
		// No other session on this computer.
		Probe: func() linuxscreen.SessionProbe {
			return linuxscreen.SessionProbe{
				UID: 1000, Home: "/home/tess",
				Run:      func(string, ...string) (string, bool) { return "", false },
				Exists:   func(string) bool { return false },
				Readdir:  func(string) []string { return nil },
				OwnerUID: func(string) (int, bool) { return 0, false },
				Environs: func() []map[string]string { return nil },
			}
		},
		Pointer: func(func(string) string) (linuxscreen.PointerDevice, error) {
			return nil, errors.New("the compositor has no virtual pointer")
		},
		Portal: func(_ context.Context, o linuxscreen.PortalOptions) (*linuxscreen.PortalScreen, error) {
			f.mu.Lock()
			f.portal = &o
			f.mu.Unlock()
			o.OnAsking()
			return nil, errors.New("The request to share the screen was declined")
		},
		X11: func() (linuxscreen.XSource, error) { return nil, errors.New("connection refused") },
		Sleep: func(time.Duration) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.sleeps++
			f.now = f.now.Add(100 * time.Millisecond)
		},
		Now:      func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now },
		UserName: func() string { return "tess" },
		Home:     "/home/tess",
		Logf:     func(string, ...any) {},
	}
}

// Two monitors as the native app reports them, the second on the right.
func twoLinuxMonitors() []any {
	mon := func(id, x float64, label string, primary bool) any {
		o := jsonx.NewObject()
		o.Set("id", id)
		o.Set("label", label)
		b := jsonx.NewObject()
		b.Set("x", x)
		b.Set("y", 0.0)
		b.Set("width", 1920.0)
		b.Set("height", 1080.0)
		o.Set("bounds", b)
		o.Set("scaleFactor", 1.0)
		o.Set("primary", primary)
		return o
	}
	return []any{mon(1, 0, "eDP-1", true), mon(2, 1920, "HDMI-1", false)}
}

func linuxScreenOf(f *linuxFake) *linuxScreen {
	return &linuxScreen{routes: f, displays: twoLinuxMonitors, dataDir: "/data", version: "0.4.9", reach: f.reach()}
}

func TestG202mWiredOnLinux(t *testing.T) {
	s := &Server{}
	var d screenlive.Deps
	f := &linuxFake{env: map[string]string{}}
	s.screenLiveLinux(&d, f, f.reach())
	if d.OwnGrabs != "linux" || d.HelperAvailable() || d.OpenOwn == nil || d.OwnRelock == nil {
		t.Fatal(d.OwnGrabs)
	}
	// No session at all: the phone says how to get one.
	if own, problem := d.OpenOwn(context.Background()); own != nil || problem != linuxscreen.NoSessionMessage("tess") {
		t.Fatal(problem)
	}
}

// X11 with the native app: its grabs, xdotool's input.
func TestG202mHostedX11(t *testing.T) {
	f := &linuxFake{host: true, env: map[string]string{"DISPLAY": ":0"}}
	own, problem := linuxScreenOf(f).open(context.Background())
	if own == nil {
		t.Fatal(problem)
	}
	two := int64(2)
	fr, err := own.Shot(context.Background(), screenlive.OwnShot{DisplayID: &two, MaxWidth: 1280, Quality: 0.7, Cursor: true})
	if err != nil || fr.Data != "anBn" || fr.Width != 1280 {
		t.Fatal(fr, err)
	}
	if g := f.grabs[0]; g.DisplayID == nil || *g.DisplayID != 2 || g.MaxWidth != 1280 || g.Quality != 0.7 || !g.Cursor || g.WindowID != nil {
		t.Fatalf("%+v", g)
	}
	f.grabErr = &capturehost.ScreenError{Code: "locked", Message: "This computer is locked"}
	var ce *screenlive.CodedError
	if _, err := own.Shot(context.Background(), screenlive.OwnShot{}); !errors.As(err, &ce) || ce.Code != "locked" {
		t.Fatal(err)
	}

	v, _ := jsonx.Parse([]byte(`{"kind":"pointer","action":"click","x":0.5,"y":0.5,"display_id":2}`))
	click, _ := jsonx.AsObject(v)
	if err := own.Input(context.Background(), click); err != nil {
		t.Fatal(err)
	}
	if got := f.of("xdotool"); len(got) != 1 || got[0] != "xdotool mousemove 2880 540 click 1" {
		t.Fatal(got)
	}
	list, _ := own.Displays(context.Background())
	if len(list) != 2 || list[0].ID != 1 || !list[0].Primary || list[1].ID != 2 || list[1].Name != "HDMI-1" {
		t.Fatalf("%+v", list)
	}
	if !own.HonorsCursor {
		t.Fatal("the app draws the pointer only when asked")
	}
}

// The native app comes up within the grace: it is waited for, 100ms at a
// time, before the server grabs X itself.
func TestG202mWaitsForTheHost(t *testing.T) {
	f := &linuxFake{hostAt: 5, env: map[string]string{"DISPLAY": ":0"}}
	if own, problem := linuxScreenOf(f).open(context.Background()); own == nil {
		t.Fatal(problem)
	}
	if f.sleeps != 5 {
		t.Fatal(f.sleeps)
	}
	// Never: two seconds, then the X display directly.
	f = &linuxFake{env: map[string]string{"DISPLAY": ":0"}}
	own, problem := linuxScreenOf(f).open(context.Background())
	if own != nil || problem != "Can't capture the X display :0: connection refused" || f.sleeps != 20 {
		t.Fatal(problem, f.sleeps)
	}
}

// GNOME on Wayland: no virtual pointer, so the portal, which asks at the desk.
func TestG202mPortal(t *testing.T) {
	f := &linuxFake{env: map[string]string{"WAYLAND_DISPLAY": "wayland-0"}}
	own, problem := linuxScreenOf(f).open(context.Background())
	if own != nil || problem != "The request to share the screen was declined" {
		t.Fatal(problem)
	}
	o := f.portal
	if o == nil || o.TokenFile != filepath.Join("/data", "screen-portal-token") || o.LogDir != filepath.Join("/data", "logs") || o.Version != "0.4.9" || o.Home != "/home/tess" {
		t.Fatalf("%+v", o)
	}
	if m := o.Monitors(); len(m) != 2 || m[1].Bounds.X != 1920 {
		t.Fatalf("%+v", m)
	}
}

// The phone leaves a session it unlocked: loginctl locks it again, unless
// it is locked already.
func TestG202mRelock(t *testing.T) {
	const hint = "loginctl show-session auto -p LockedHint --value"
	f := &linuxFake{env: map[string]string{}, out: map[string]string{hint: "no\n", "loginctl lock-session": ""}}
	l := linuxScreenOf(f)
	if err := l.relock(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.of("loginctl lock-session"); len(got) != 1 {
		t.Fatal(f.ran)
	}
	f.out[hint] = "yes\n"
	if err := l.relock(context.Background()); err != nil || len(f.of("loginctl lock-session")) != 1 {
		t.Fatal(f.ran, err)
	}
	// loginctl can't say, but the native app saw the lock screen.
	delete(f.out, hint)
	l.locked = func() bool { return true }
	if err := l.relock(context.Background()); err != nil || len(f.of("loginctl lock-session")) != 1 {
		t.Fatal(f.ran, err)
	}
}

func TestG202mNativeCaptureOff(t *testing.T) {
	off := func(string) string { return "1" }
	if !nativeCaptureOff("linux", off) || nativeCaptureOff("darwin", off) || nativeCaptureOff("linux", func(string) string { return "" }) {
		t.Fatal("ALMA_NO_LINUX_NATIVE_CAPTURE is Linux's")
	}
}

func TestG202mSystemDisplays(t *testing.T) {
	all, primary := linuxSystemDisplays(nil)
	if len(all) != 1 || primary != 0 || all[0].Bounds.Width != 1920 || all[0].Bounds.Height != 1080 {
		t.Fatalf("%+v", all)
	}
	two := twoLinuxMonitors()
	two[0].(*jsonx.Object).Set("primary", false)
	if all, primary = linuxSystemDisplays(two); len(all) != 2 || primary != 1 {
		t.Fatal(primary)
	}
	// One without its bounds: the shim drops the whole list.
	bad := append(twoLinuxMonitors(), jsonx.NewObject())
	if all, _ = linuxSystemDisplays(bad); len(all) != 1 || all[0].ID != 0 {
		t.Fatalf("%+v", all)
	}
}
