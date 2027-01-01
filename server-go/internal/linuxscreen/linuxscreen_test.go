package linuxscreen

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/jpeg"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/screenlive"
)

// The cases are screen-linux.test.ts's. Nothing here runs hyprctl, swaymsg,
// niri, grim, xdotool, wtype or loginctl: every tool is an in-test fake.

const hypr = `[
 {"id":0,"name":"Virtual-1","description":"","width":1600,"height":900,"x":0,"y":0,"scale":1,"transform":0,"focused":false,"disabled":false},
 {"id":1,"name":"HEADLESS-1","description":"","width":1920,"height":1080,"x":-1280,"y":-300,"scale":1.5,"transform":0,"focused":true,"disabled":false}
]`

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func outs(t *testing.T, js string) []CompositorOutput {
	return must[[]CompositorOutput](t)(ParseHyprMonitors(js))
}

func TestG202aHyprMonitors(t *testing.T) {
	got := outs(t, hypr)
	want := []CompositorOutput{
		{Name: "Virtual-1", X: 0, Y: 0, Width: 1600, Height: 900, Scale: 1},
		{Name: "HEADLESS-1", X: -1280, Y: -300, Width: 1280, Height: 720, Scale: 1.5, Focused: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
	// A rotated monitor turns; a disabled one is skipped.
	got = outs(t, `[{"name":"DP-2","description":"Dell U2720Q","width":3840,"height":2160,"x":1600,"y":0,"scale":2,"transform":1,"focused":false},
		{"name":"DP-3","width":1920,"height":1080,"x":0,"y":0,"scale":1,"transform":0,"disabled":true}]`)
	if !reflect.DeepEqual(got, []CompositorOutput{{Name: "DP-2", Description: "Dell U2720Q", X: 1600, Width: 1080, Height: 1920, Scale: 2}}) {
		t.Fatalf("%+v", got)
	}
	if _, err := ParseHyprMonitors("nope"); err == nil {
		t.Fatal("not JSON parsed")
	}
}

func TestG202aGrimArgs(t *testing.T) {
	cases := []struct {
		in    GrimShot
		args  string
		scale float64
	}{
		// No -s at a native integer scale: no pixman resampling.
		{GrimShot{Bounds: Rect{0, 0, 1920, 1080}, NativeScale: 2, MaxWidth: 3840, Quality: 0.95, OutputName: "DP-1"}, "-t jpeg -q 95 -o DP-1 -", 2},
		// The compositor's fractional scale (1.6 on a 4K Omarchy), not GTK3's 1.
		{GrimShot{Bounds: Rect{1920, 0, 2400, 1350}, NativeScale: 1.6, MaxWidth: 3840, Quality: 0.95, OutputName: "DP-2"}, "-t jpeg -q 95 -s 1.6000 -o DP-2 -", 1.6},
		{GrimShot{Bounds: Rect{0, 0, 2400, 1350}, NativeScale: 1.6, MaxWidth: 1920, Quality: 0.88, OutputName: "DP-2"}, "-t jpeg -q 88 -s 0.800 -o DP-2 -", 0.8},
		{GrimShot{Bounds: Rect{10, 20, 1280, 720}, NativeScale: 1.5, MaxWidth: 1920, Quality: 0.9}, "-t jpeg -q 90 -s 1.500 -g 10,20 1280x720 -", 1.5},
	}
	for i, c := range cases {
		args, scale := GrimArgs(c.in)
		if strings.Join(args, " ") != c.args || scale < c.scale-0.0005 || scale > c.scale+0.0005 {
			t.Errorf("%d: %q %v", i, args, scale)
		}
	}
	// The focused monitor for the activity recorder; none while it sleeps.
	list := outs(t, hypr)
	if got := strings.Join(FocusedShotArgs(list, 1280, 0.6), " "); got != "-t jpeg -q 60 -s 1.000 -o HEADLESS-1 -" {
		t.Fatal(got)
	}
	off := false
	list[1].Dpms = &off
	if FocusedShotArgs(list, 1280, 0.6) != nil {
		t.Fatal("shot an asleep monitor")
	}
	if got := strings.Join(FocusedShotArgs(nil, 1280, 0.6), " "); got != "-t jpeg -q 60 -" {
		t.Fatal(got)
	}
}

func TestG202aSwayOutputs(t *testing.T) {
	got := must[[]CompositorOutput](t)(ParseSwayOutputs(`[
		{"name":"eDP-1","make":"BOE","model":"0x0BCA","active":true,"focused":false,"rect":{"x":0,"y":0,"width":1280,"height":800}},
		{"name":"HDMI-A-1","make":"Unknown","model":"Unknown","active":true,"focused":true,"rect":{"x":1280,"y":0,"width":1920,"height":1080}},
		{"name":"DP-1","active":false,"rect":{"x":0,"y":0,"width":0,"height":0}}]`))
	if len(got) != 2 || got[0].Description != "BOE 0x0BCA" || got[0].Width != 1280 || got[0].Focused ||
		got[1].Name != "HDMI-A-1" || got[1].Description != "" || got[1].X != 1280 || got[1].Width != 1920 || !got[1].Focused {
		t.Fatalf("%+v", got)
	}
}

func TestG202aMatchOutputs(t *testing.T) {
	list := outs(t, hypr)
	m := MatchOutputs([]Placed{{70, 0, 0}, {71, -1280, -300}}, list)
	if m[70].Name != "Virtual-1" || m[71].Name != "HEADLESS-1" {
		t.Fatal(m)
	}
	// Positions disagree: layout order.
	m = MatchOutputs([]Placed{{1, 3000, 500}, {2, 10, 500}}, list)
	if m[2].Name != "HEADLESS-1" || m[1].Name != "Virtual-1" {
		t.Fatal(m)
	}
}

const twoAsleep = `[
 {"name":"DP-1","width":1920,"height":1080,"x":0,"y":0,"scale":1,"transform":0,"dpmsStatus":false},
 {"name":"DP-2","width":3840,"height":2160,"x":1920,"y":0,"scale":1.6,"transform":0,"dpmsStatus":false}
]`

var right = Rect{1920, 0, 2400, 1350}

func names(list []CompositorOutput) string { return strings.Join(outputNames(list), ",") }

func TestG202aDisplayPower(t *testing.T) {
	var dpms []string
	for _, o := range outs(t, twoAsleep) {
		dpms = append(dpms, jsonx.MarshalString(*o.Dpms))
	}
	sway := must[[]CompositorOutput](t)(ParseSwayOutputs(`[
		{"name":"a","active":true,"power":false,"rect":{"x":0,"y":0,"width":10,"height":10}},
		{"name":"b","active":true,"dpms":true,"rect":{"x":10,"y":0,"width":10,"height":10}},
		{"name":"c","active":true,"rect":{"x":20,"y":0,"width":10,"height":10}}]`))
	if strings.Join(dpms, ",") != "false,false" || *sway[0].Dpms || !*sway[1].Dpms || sway[2].Dpms != nil {
		t.Fatal(dpms, sway)
	}
	if got := names(AsleepOutputs(outs(t, twoAsleep), right)); got != "DP-2" {
		t.Fatal(got)
	}
	if got := names(AsleepOutputs(outs(t, twoAsleep), Rect{0, 0, 4320, 1350})); got != "DP-1,DP-2" {
		t.Fatal(got)
	}
	if x, y, ok := ParseCursorPos("1280, 720\n"); !ok || x != 1280 || y != 720 {
		t.Fatal(x, y)
	}
	if x, y, ok := ParseCursorPos("-10.5, 3"); !ok || x != -10.5 || y != 3 {
		t.Fatal(x, y)
	}
	if _, _, ok := ParseCursorPos("error"); ok {
		t.Fatal("parsed error")
	}
}

type wakeRig struct {
	on    bool
	at    time.Time
	woke  [][]string
	nudge int
}

func newWaker(t *testing.T, wakes bool) (*wakeRig, *DisplayWaker) {
	r := &wakeRig{at: time.Unix(1000, 0)}
	return r, &DisplayWaker{Deps: WakerDeps{
		Outputs: func() []CompositorOutput {
			js := twoAsleep
			if r.on {
				js = strings.ReplaceAll(js, "false", "true")
			}
			return outs(t, js)
		},
		Wake: func(n []string) error {
			r.woke = append(r.woke, n)
			if wakes {
				r.on = true
			}
			return nil
		},
		Nudge: func() error { r.nudge++; return nil },
		Wait:  func(d time.Duration) { r.at = r.at.Add(d) },
		Now:   func() time.Time { return r.at },
	}}
}

func TestG202aWaker(t *testing.T) {
	r, w := newWaker(t, true)
	if woke, err := w.Ensure(right, false); !woke || err != nil {
		t.Fatal(woke, err)
	}
	if !reflect.DeepEqual(r.woke, [][]string{{"DP-2"}}) || r.nudge != 1 {
		t.Fatal(r.woke, r.nudge)
	}
	// Awake now, and not asked again until the interval passes.
	if woke, _ := w.Ensure(right, false); woke {
		t.Fatal("woke twice")
	}
	r.at = r.at.Add(5 * time.Second)
	if woke, _ := w.Ensure(right, false); woke || len(r.woke) != 1 {
		t.Fatal(r.woke)
	}

	// A failed nudge doesn't fail the capture.
	_, w = newWaker(t, true)
	w.Deps.Nudge = func() error { return errors.New("no hyprctl") }
	if woke, err := w.Ensure(right, false); !woke || err != nil {
		t.Fatal(woke, err)
	}

	// Asleep for good: said so, and checked again next frame.
	r, w = newWaker(t, false)
	w.Tries = 3
	_, err := w.Ensure(right, false)
	var asleep *screenlive.ErrDisplayAsleep
	if !errors.As(err, &asleep) || !strings.Contains(err.Error(), "display is asleep (DP-2") {
		t.Fatal(err)
	}
	if screenlive.CaptureErrorFor(err).Code != "display_asleep" {
		t.Fatal(screenlive.CaptureErrorFor(err))
	}
	if _, err := w.Ensure(right, false); !errors.As(err, &asleep) || len(r.woke) != 2 {
		t.Fatal(err, r.woke)
	}

	// Unknown monitors are left alone.
	_, w = newWaker(t, true)
	w.Deps.Outputs = func() []CompositorOutput { return nil }
	w.Deps.Wake = func([]string) error { t.Error("woke unknown"); return nil }
	if woke, err := w.Ensure(right, true); woke || err != nil {
		t.Fatal(woke, err)
	}
}

func TestG202aHyprDispatchForms(t *testing.T) {
	var calls [][]string
	lua := &Hyprctl{Run: func(args []string) (string, error) {
		calls = append(calls, args)
		if strings.HasPrefix(args[1], "hl.dsp.") {
			return "ok", nil
		}
		return "error: ')' expected near 'on'", errors.New("Command failed: hyprctl")
	}}
	if err := lua.WakeOutputs([]string{"Virtual-1"}); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"dispatch", "dpms", "on", "Virtual-1"}, {"dispatch", `hl.dsp.dpms({ action = "on", monitor = "Virtual-1" })`}}
	if !reflect.DeepEqual(calls, want) {
		t.Fatal(calls)
	}
	// The form that worked goes first next time.
	if err := lua.WakeOutputs([]string{"DP-2"}); err != nil || !reflect.DeepEqual(calls[2:], [][]string{{"dispatch", `hl.dsp.dpms({ action = "on", monitor = "DP-2" })`}}) {
		t.Fatal(calls, err)
	}

	calls = nil
	classic := &Hyprctl{Run: func(args []string) (string, error) {
		calls = append(calls, args)
		if args[1] == "dpms" {
			return "ok\n", nil
		}
		return "Invalid dispatcher", nil
	}}
	if err := classic.WakeOutputs([]string{"DP-1", "DP-2"}); err != nil || len(calls) != 2 || calls[1][3] != "DP-2" {
		t.Fatal(calls, err)
	}
	never := &Hyprctl{Run: func([]string) (string, error) { return "Invalid dispatcher", nil }}
	if err := never.WakeOutputs([]string{"DP-1"}); err == nil || err.Error() != "hyprctl couldn't power DP-1 on: Invalid dispatcher" {
		t.Fatal(err)
	}

	if got := HyprWorkspaceArgs("3"); !reflect.DeepEqual(got, [][]string{{"dispatch", "workspace", "3"}, {"dispatch", "hl.dsp.focus({ workspace = 3 })"}}) {
		t.Fatal(got)
	}
	if got := HyprWorkspaceArgs("name:chat")[1][1]; got != `hl.dsp.focus({ workspace = "name:chat" })` {
		t.Fatal(got)
	}
	calls = nil
	lua = &Hyprctl{Run: lua.Run}
	if err := lua.SwitchWorkspace("3"); err != nil || !reflect.DeepEqual(calls, HyprWorkspaceArgs("3")) {
		t.Fatal(calls, err)
	}
	if err := lua.SwitchWorkspace("1"); err != nil || !reflect.DeepEqual(calls[2:], [][]string{{"dispatch", "hl.dsp.focus({ workspace = 1 })"}}) {
		t.Fatal(calls, err)
	}
	if err := never.SwitchWorkspace("1"); err == nil || !strings.Contains(err.Error(), "workspace 1") {
		t.Fatal(err)
	}
}

func TestG202aWorkspaces(t *testing.T) {
	ws := `[{"id":2,"name":"2","monitor":"DP-1","windows":2},{"id":1,"name":"1","monitor":"DP-1","windows":1},
		{"id":4,"name":"4","monitor":"HDMI-A-1","windows":1},{"id":-98,"name":"special:magic","monitor":"DP-1","windows":1},
		{"id":-1337,"name":"chat","monitor":"DP-1","windows":0}]`
	mons := `[{"name":"DP-1","activeWorkspace":{"id":2,"name":"2"}},{"name":"HDMI-A-1","activeWorkspace":{"id":4,"name":"4"}}]`
	clients := `[{"class":"Alacritty","workspace":{"id":2},"focusHistoryID":3,"mapped":true},
		{"class":"chromium","workspace":{"id":2},"focusHistoryID":0,"mapped":true},
		{"class":"chromium","workspace":{"id":2},"focusHistoryID":5,"mapped":true},
		{"class":"org.gnome.Nautilus","workspace":{"id":1},"focusHistoryID":1,"mapped":true},
		{"class":"Spotify","workspace":{"id":4},"focusHistoryID":2,"mapped":true},
		{"class":"obsidian","workspace":{"id":-98},"focusHistoryID":4,"mapped":true}]`
	js := func(list []Workspace) string {
		out := make([]any, len(list))
		for i, w := range list {
			out[i] = w.JSON()
		}
		return jsonx.MarshalString(out)
	}
	got := js(must[[]Workspace](t)(ParseHyprWorkspaces(ws, mons, clients, "DP-1")))
	if got != `[{"id":"1","name":"1","active":false,"apps":["org.gnome.Nautilus"]},{"id":"2","name":"2","active":true,"apps":["chromium","Alacritty"]},{"id":"name:chat","name":"chat","active":false,"apps":[]}]` {
		t.Fatal(got)
	}
	got = js(must[[]Workspace](t)(ParseHyprWorkspaces(ws, mons, clients, "HDMI-A-1")))
	if got != `[{"id":"4","name":"4","active":true,"apps":["Spotify"]}]` {
		t.Fatal(got)
	}

	sws := `[{"num":2,"name":"2:web","visible":true,"focused":true,"output":"eDP-1"},{"num":1,"name":"1","visible":false,"focused":false,"output":"eDP-1"},
		{"num":3,"name":"3","visible":true,"focused":false,"output":"HDMI-A-1"},{"num":-1,"name":"__i3_scratch","visible":false,"output":"__i3"}]`
	tree := `{"type":"root","nodes":[{"type":"output","name":"eDP-1","nodes":[
		{"type":"workspace","name":"1","nodes":[{"type":"con","app_id":"foot","nodes":[]}],"floating_nodes":[]},
		{"type":"workspace","name":"2:web","nodes":[{"type":"con","nodes":[{"type":"con","app_id":"firefox"},{"type":"con","app_id":null,"window_properties":{"class":"Code"}}]}],
		 "floating_nodes":[{"type":"floating_con","app_id":"pavucontrol"}]}]}]}`
	got = js(must[[]Workspace](t)(ParseSwayWorkspaces(sws, tree, "eDP-1")))
	if got != `[{"id":"1","name":"1","active":false,"apps":["foot"]},{"id":"2:web","name":"2:web","active":true,"apps":["firefox","Code","pavucontrol"]}]` {
		t.Fatal(got)
	}
	// No tree: the workspaces without their apps.
	got = js(must[[]Workspace](t)(ParseSwayWorkspaces(sws, "nope", "HDMI-A-1")))
	if got != `[{"id":"3","name":"3","active":true,"apps":[]}]` {
		t.Fatal(got)
	}
	if got := SwayWorkspaceArgs("2:web"); !reflect.DeepEqual(got, []string{"workspace", `"2:web"`}) {
		t.Fatal(got)
	}
	if got := SwayWorkspaceArgs(`a "b"`); !reflect.DeepEqual(got, []string{"workspace", `"a \"b\""`}) {
		t.Fatal(got)
	}
}

func TestG202aFocusedWindow(t *testing.T) {
	env := func(kv ...string) func(string) string {
		return func(k string) string {
			for i := 0; i+1 < len(kv); i += 2 {
				if kv[i] == k {
					return kv[i+1]
				}
			}
			return ""
		}
	}
	yes, no := true, false
	for i, c := range []struct {
		env  func(string) string
		copy *bool
		want string
	}{
		{env("WAYLAND_DISPLAY", "wayland-1", "HYPRLAND_INSTANCE_SIGNATURE", "x"), nil, "hyprland"},
		{env("WAYLAND_DISPLAY", "wayland-1", "SWAYSOCK", "/s"), nil, "sway"},
		{env("WAYLAND_DISPLAY", "wayland-0"), nil, ""},
		{env("HYPRLAND_INSTANCE_SIGNATURE", "x"), nil, ""},
		{env("WAYLAND_DISPLAY", "wayland-1", "NIRI_SOCKET", "/n"), &yes, "niri"},
		{env("WAYLAND_DISPLAY", "wayland-1"), &yes, "wlroots"},
		{env("WAYLAND_DISPLAY", "wayland-1", "NIRI_SOCKET", "/n"), &no, ""},
		{env(), &yes, ""},
	} {
		if got := WlrootsCompositor(c.env, c.copy); got != c.want {
			t.Errorf("%d: %q", i, got)
		}
	}

	w := must[*ActiveWindow](t)(ParseNiriFocusedWindow(`{"id":3,"title":"nvim","app_id":"kitty","pid":9,"workspace_id":1,"is_focused":true}`))
	if w == nil || *w != (ActiveWindow{"kitty", "nvim"}) {
		t.Fatal(w)
	}
	if w := must[*ActiveWindow](t)(ParseNiriFocusedWindow("null")); w != nil {
		t.Fatal(w)
	}
	niri := `{"eDP-1":{"name":"eDP-1","make":"BOE","model":"0x0BCA","current_mode":0,"logical":{"x":0,"y":0,"width":1600,"height":1000,"scale":1.6,"transform":"Normal"}},
		"HDMI-A-1":{"name":"HDMI-A-1","make":"Dell","model":"U2723QE","current_mode":1,"logical":{"x":1600,"y":0,"width":2560,"height":1440,"scale":1.5,"transform":"Normal"}},
		"DP-2":{"name":"DP-2","make":"Unknown","model":"Unknown","current_mode":null,"logical":null}}`
	got := must[[]CompositorOutput](t)(ParseNiriOutputs(niri, NiriFocusedName(`{"name":"HDMI-A-1"}`)))
	want := []CompositorOutput{
		{Name: "eDP-1", Description: "BOE 0x0BCA", Width: 1600, Height: 1000, Scale: 1.6},
		{Name: "HDMI-A-1", Description: "Dell U2723QE", X: 1600, Width: 2560, Height: 1440, Scale: 1.5, Focused: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}

	w = must[*ActiveWindow](t)(ParseHyprActiveWindow(`{"address":"0x5","class":"firefox","initialClass":"firefox","title":"Alma — Mozilla Firefox","pid":42}`))
	if w == nil || *w != (ActiveWindow{"firefox", "Alma — Mozilla Firefox"}) {
		t.Fatal(w)
	}
	if w := must[*ActiveWindow](t)(ParseHyprActiveWindow(`{}`)); w != nil {
		t.Fatal(w)
	}
	w = must[*ActiveWindow](t)(ParseHyprActiveWindow(`{"class":"","initialClass":"kitty","title":"nvim"}`))
	if w == nil || *w != (ActiveWindow{"kitty", "nvim"}) {
		t.Fatal(w)
	}

	tree := func(focused string) string {
		return `{"type":"root","focused":false,"nodes":[{"type":"output","nodes":[{"type":"workspace","focused":false,
			"nodes":[{"type":"con","focused":false,"app_id":"foot","name":"zsh"}],"floating_nodes":[` + focused + `]}]}]}`
	}
	w = must[*ActiveWindow](t)(ParseSwayFocused(tree(`{"type":"floating_con","focused":true,"app_id":"org.gnome.Nautilus","name":"Home"}`)))
	if w == nil || *w != (ActiveWindow{"org.gnome.Nautilus", "Home"}) {
		t.Fatal(w)
	}
	// Xwayland windows have no app_id, only their X class.
	w = must[*ActiveWindow](t)(ParseSwayFocused(tree(`{"focused":true,"app_id":null,"window_properties":{"class":"Steam"},"name":"Steam"}`)))
	if w == nil || *w != (ActiveWindow{"Steam", "Steam"}) {
		t.Fatal(w)
	}
	// An empty workspace has focus: no window.
	if w := must[*ActiveWindow](t)(ParseSwayFocused(`{"focused":false,"nodes":[{"type":"workspace","focused":true,"name":"2","nodes":[]}]}`)); w != nil {
		t.Fatal(w)
	}
}

func TestG202aKeys(t *testing.T) {
	for in, want := range map[string]string{
		"Enter": "Return", "delete": "BackSpace", "cmd+shift+left": "ctrl+shift+Left", "opt+f4": "alt+F4", "ctrl+/": "ctrl+slash",
		"cmd+v": "ctrl+v", "cmd+tab": "alt+Tab", "cmd+space": "super+space",
		"super+space": "super+space", "super+return": "super+Return", "super+w": "super+w", "super+f": "super+f",
		"super+t": "super+t", "super+tab": "super+Tab", "super+1": "super+1", "super+shift+q": "super+shift+q",
		"ctrl+shift+c": "ctrl+shift+c", "ctrl+alt+left": "ctrl+alt+Left", "alt+left": "alt+Left",
		"win+return": "super+Return", "logo+w": "super+w",
		"hyper+x": "", "cmd+é": "", "+": "",
	} {
		if got := XdotoolKey(in); got != want {
			t.Errorf("%s: %q", in, got)
		}
	}
	for in, want := range map[string][]string{
		"return":         {"-k", "Return"},
		"cmd+shift+left": {"-M", "ctrl", "-M", "shift", "-k", "Left", "-m", "ctrl", "-m", "shift"},
		"cmd+space":      {"-M", "logo", "-k", "space", "-m", "logo"},
		"super+return":   {"-M", "logo", "-k", "Return", "-m", "logo"},
		"super+w":        {"-M", "logo", "-k", "w", "-m", "logo"},
		"super+tab":      {"-M", "logo", "-k", "Tab", "-m", "logo"},
		"ctrl+shift+v":   {"-M", "ctrl", "-M", "shift", "-k", "v", "-m", "ctrl", "-m", "shift"},
		"hyper+x":        nil,
	} {
		if got := WtypeKey(in); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %q", in, got)
		}
	}
}

func TestDetectDesktop(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	noDir := func(string) bool { return false }
	if got := DetectDesktop(env(map[string]string{"OMARCHY_PATH": "/home/a/.local/share/omarchy", "HYPRLAND_INSTANCE_SIGNATURE": "x"}), noDir); got != "omarchy" {
		t.Fatalf("OMARCHY_PATH -> %q", got)
	}
	if got := DetectDesktop(env(map[string]string{"HOME": "/home/a", "HYPRLAND_INSTANCE_SIGNATURE": "x"}), func(p string) bool { return p == "/home/a/.local/share/omarchy" }); got != "omarchy" {
		t.Fatalf("omarchy dir -> %q", got)
	}
	if got := DetectDesktop(env(map[string]string{"HYPRLAND_INSTANCE_SIGNATURE": "x"}), noDir); got != "hyprland" {
		t.Fatalf("hyprland -> %q", got)
	}
	if got := DetectDesktop(env(map[string]string{"SWAYSOCK": "/tmp/sway"}), noDir); got != "sway" {
		t.Fatalf("sway -> %q", got)
	}
	if got := DetectDesktop(env(map[string]string{"NIRI_SOCKET": "/tmp/niri"}), noDir); got != "niri" {
		t.Fatalf("niri -> %q", got)
	}
	if got := DetectDesktop(env(map[string]string{"XDG_CURRENT_DESKTOP": "ubuntu:GNOME"}), noDir); got != "gnome" {
		t.Fatalf("gnome -> %q", got)
	}
	if got := DetectDesktop(env(map[string]string{"XDG_CURRENT_DESKTOP": "KDE"}), noDir); got != "kde" {
		t.Fatalf("kde -> %q", got)
	}
	if got := DetectDesktop(env(map[string]string{}), noDir); got != "" {
		t.Fatalf("empty -> %q", got)
	}
}

func TestG202aJpegSize(t *testing.T) {
	buf := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x04, 0x00, 0x00, 0xff, 0xc0, 0x00, 0x11, 0x08, 0x02, 0xd0, 0x05, 0x00, 0x03, 0, 0, 0}
	if w, h, ok := JpegSize(buf); !ok || w != 1280 || h != 720 {
		t.Fatal(w, h)
	}
	if _, _, ok := JpegSize([]byte{0xff, 0xd8, 0x00}); ok {
		t.Fatal("sized nothing")
	}
}

// grey is a w×h JPEG of one grey level, base64.
func grey(t *testing.T, w, h int, level uint8) string {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = level
	}
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

func TestG202aLockScreen(t *testing.T) {
	hint := func(s string, err error) func() (string, error) { return func() (string, error) { return s, err } }
	if !SessionLocked(hint("yes\n", nil), func() bool { return false }) ||
		SessionLocked(hint("no\n", nil), func() bool { return true }) ||
		!SessionLocked(hint("", errors.New("no logind")), func() bool { return true }) ||
		SessionLocked(hint("", nil), func() bool { return false }) {
		t.Fatal("LockedHint")
	}

	// At most once a second.
	at := time.Unix(0, 0)
	asked := 0
	cached := CachedCheck(func() (bool, error) { asked++; return true, nil }, time.Second, func() time.Time { return at })
	cached()
	at = at.Add(500 * time.Millisecond)
	cached()
	if asked != 1 {
		t.Fatal(asked)
	}
	at = at.Add(500 * time.Millisecond)
	if !cached() || asked != 2 {
		t.Fatal(asked)
	}
	if CachedCheck(func() (bool, error) { return true, errors.New("x") }, time.Second, time.Now)() {
		t.Fatal("a failed check said locked")
	}

	if !IsBlackFrame(grey(t, 32, 32, 0)) || IsBlackFrame(grey(t, 32, 32, 60)) || IsBlackFrame("not a jpeg") {
		t.Fatal("black")
	}
}

func TestG202aWithLockCheck(t *testing.T) {
	// No new picture behind the lock: code locked, until it is unlocked.
	locked, woke := false, 0
	desktop := &screenlive.Frame{Data: "x", Width: 1, Height: 1}
	next := desktop
	at := time.Unix(0, 0)
	s := WithLockCheck(func(float64, float64, *int64) (*screenlive.Frame, error) { return next, nil },
		func() { woke++ }, func() bool { return locked }, func() time.Time { return at })
	if f, err := s(100, 0.5, nil); f != desktop || err != nil {
		t.Fatal(f, err)
	}
	locked = true
	_, err := s(100, 0.5, nil)
	if ce := screenlive.CaptureErrorFor(err); ce.Code != "locked" || ce.Message != LockedMessage || woke != 1 {
		t.Fatal(ce, woke)
	}
	locked = false
	if f, err := s(100, 0.5, nil); f != desktop || err != nil {
		t.Fatal(f, err)
	}

	// The lock screen shows where the screencast carries it, never black.
	lockScreen := &screenlive.Frame{Data: grey(t, 64, 36, 90), Width: 64, Height: 36}
	dark := &screenlive.Frame{Data: grey(t, 64, 36, 0), Width: 64, Height: 36}
	woke, next = 0, dark
	s = WithLockCheck(func(float64, float64, *int64) (*screenlive.Frame, error) { return next, nil },
		func() { woke++ }, func() bool { return true }, func() time.Time { return at })
	if _, err := s(100, 0.5, nil); screenlive.CaptureErrorFor(err).Code != "locked" || woke != 1 {
		t.Fatal(err, woke)
	}
	next = lockScreen
	at = at.Add(time.Second)
	if f, err := s(100, 0.5, nil); f != lockScreen || err != nil || woke != 1 {
		t.Fatal(f, err, woke)
	}
	// Nudged again only after a while, so the display stays on while watched.
	at = at.Add(LockWakeEvery)
	s(100, 0.5, nil)
	if woke != 2 {
		t.Fatal(woke)
	}
	// A failed shot behind the lock is the lock.
	s = WithLockCheck(func(float64, float64, *int64) (*screenlive.Frame, error) { return nil, errors.New("portal gone") },
		nil, func() bool { return true }, time.Now)
	if _, err := s(100, 0.5, nil); screenlive.CaptureErrorFor(err).Code != "locked" {
		t.Fatal(err)
	}
}

func TestG202aX11(t *testing.T) {
	got := X11Displays(nil, 1920, 1080)
	if len(got) != 1 || got[0].Name != "Display 1" || got[0].Width != 1920 || !got[0].Primary {
		t.Fatalf("%+v", got)
	}
	got = X11Displays([]XMonitor{{Name: "eDP-1", Width: 1280, Height: 800}, {Width: 0, Height: 0}, {X: 1280, Width: 1920, Height: 1080, Primary: true}}, 3200, 1080)
	if len(got) != 2 || got[0].Name != "eDP-1" || got[0].Primary || got[1].Name != "Display 2" || got[1].ID != 1 || got[1].X != 1280 || !got[1].Primary {
		t.Fatalf("%+v", got)
	}
	if !strings.Contains(XwaylandMessage(":0"), "The X display :0 is Xwayland") || !strings.Contains(X11BlackMessage(":1"), "can't read it") {
		t.Fatal("messages")
	}
}

func TestG202aXdotoolInput(t *testing.T) {
	var ran []string
	in := &XdotoolInput{
		Run: func(args []string) error { ran = append(ran, strings.Join(args, " ")); return nil },
		Place: func(id *int64) Place {
			if id != nil && *id == 1 {
				return Place{X: 1280, Y: 0, Width: 1920, Height: 1080, Scale: 1}
			}
			return Place{Width: 1280, Height: 800, Scale: 2}
		},
	}
	ev := func(kv ...any) *jsonx.Object {
		o := jsonx.NewObject()
		for i := 0; i+1 < len(kv); i += 2 {
			o.Set(kv[i].(string), kv[i+1])
		}
		return o
	}
	for _, e := range []*jsonx.Object{
		// A tap where the pointer already sits must still send the button.
		ev("kind", "pointer", "action", "move", "x", 0.5, "y", 0.5),
		ev("kind", "pointer", "action", "click", "x", 0.5, "y", 0.5),
		ev("kind", "pointer", "action", "down", "button", "right", "x", 0.0, "y", 1.0, "display_id", 1.0),
		ev("kind", "pointer", "action", "up", "button", "right", "x", 0.0, "y", 1.0, "display_id", 1.0),
		ev("kind", "pointer", "action", "double", "x", 0.25, "y", 0.25),
		ev("kind", "pointer", "action", "right", "x", 0.5, "y", 0.5),
		ev("kind", "pointer", "action", "middle", "x", 0.5, "y", 0.5),
		ev("kind", "scroll", "dx", 0.0, "dy", 30.0, "x", 0.5, "y", 0.5),
		ev("kind", "scroll", "dx", -90.0, "dy", 60.0, "x", 0.5, "y", 0.5),
		ev("kind", "key", "key", "cmd+c"),
		ev("kind", "text", "text", "hi -there"),
	} {
		if err := in.Input(e); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		"mousemove 1280 800",
		"mousemove 1280 800 click 1",
		"mousemove 1280 1080 mousedown 3",
		"mousemove 1280 1080 mouseup 3",
		"mousemove 640 400 click --repeat 2 --delay 30 1",
		"mousemove 1280 800 click 3",
		"mousemove 1280 800 click 2",
		"mousemove 1280 800 click --repeat 2 --delay 0 4 click --repeat 2 --delay 0 7",
		"key --clearmodifiers ctrl+c",
		"type --clearmodifiers --delay 0 -- hi -there",
	}
	if strings.Join(ran, "\n") != strings.Join(want, "\n") {
		t.Fatalf("ran\n%s", strings.Join(ran, "\n"))
	}
	if err := in.Input(ev("kind", "key", "key", "hyper+x")); err == nil || err.Error() != "Unknown key: hyper+x" {
		t.Fatal(err)
	}
}
