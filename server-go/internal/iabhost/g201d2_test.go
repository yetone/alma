package iabhost

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// G201d2a: what screen-live needs of the native app's bridge — the display
// at the phone's shape, its windows, and the richer session options.
func TestG201d2VirtualDisplay(t *testing.T) {
	r := newRig(t, jsonx.NewObject(), false)
	ctx := context.Background()
	var mu sync.Mutex
	var got []string
	note := func(s string) {
		mu.Lock()
		got = append(got, s)
		mu.Unlock()
	}
	notes := func() string {
		mu.Lock()
		defer mu.Unlock()
		return strings.Join(got, "|")
	}
	off := r.hub.OnVirtualDisplays(func() { note("gone") }, func() { note("back") })
	defer off()

	if r.hub.VirtualDisplays() {
		t.Fatal("virtual displays with no host")
	}
	if _, err := r.hub.VirtualDisplay(ctx, "k", 390, 844); err != errNoVirtualDisplays {
		t.Fatal(err)
	}
	if r.hub.MoveWindowOnto(ctx, "k", 7) {
		t.Fatal("moved with no host")
	}
	// Nothing comes up: whether it is, after the wait.
	if r.hub.WhenAvailable(ctx, 20*time.Millisecond) {
		t.Fatal("available")
	}

	avail := make(chan bool, 1)
	go func() { avail <- r.hub.WhenAvailable(ctx, 5*time.Second) }()
	eventually(t, func() bool {
		r.hub.mu.Lock()
		defer r.hub.mu.Unlock()
		return len(r.hub.rtc.availWaiters) == 1
	})
	host := r.dial(HostPath, false)
	want(t, read(t, host), `{"type":"welcome","version":1,"engine":"E"}`)
	write(t, host, `{"type":"rtc_bridge","m":{"t":"ready","codecs":["h264"],"motion":true,"virtualDisplay":true}}`)
	select {
	case ok := <-avail:
		if !ok {
			t.Fatal("not available after ready")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("WhenAvailable did not wake")
	}
	eventually(t, func() bool { return notes() == "back" })
	if !r.hub.VirtualDisplays() || !r.hub.WhenAvailable(ctx, time.Hour) {
		t.Fatal("no virtual displays after ready")
	}
	eventually(t, func() bool { return len(r.node.frames()) == 1 })

	// Made: the size rounded, the answer where it is (scale 2 when unsaid).
	type answer struct {
		info *VirtualDisplayInfo
		err  error
	}
	ask := func(key string, w, h float64) chan answer {
		ch := make(chan answer, 1)
		go func() {
			i, err := r.hub.VirtualDisplay(ctx, key, w, h)
			ch <- answer{i, err}
		}()
		return ch
	}
	wait := func(ch chan answer) answer {
		t.Helper()
		select {
		case a := <-ch:
			return a
		case <-time.After(5 * time.Second):
			t.Fatal("no answer")
		}
		return answer{}
	}
	a1 := ask("k", 390.4, 843.6)
	want(t, read(t, host), `{"type":"rtc_bridge","m":{"t":"vdisplay","id":"k","width":390,"height":844,"seq":1}}`)
	// An answer for a key Go never asked about is Node's.
	write(t, host, `{"type":"rtc_bridge","m":{"t":"vdisplay","id":"node","displayId":9}}`)
	eventually(t, func() bool { return len(r.node.frames()) == 2 })
	want(t, r.node.frames()[1], `{"type":"rtc_bridge","m":{"t":"vdisplay","id":"node","displayId":9}}`)
	write(t, host, `{"type":"rtc_bridge","m":{"t":"vdisplay","id":"k","displayId":5,"x":-390,"y":0,"width":390,"height":844}}`)
	if a := wait(a1); a.err != nil || a.info == nil || *a.info != (VirtualDisplayInfo{ID: 5, X: -390, Width: 390, Height: 844, Scale: 2}) {
		t.Fatalf("%+v", a)
	}

	// Two asks for one key are answered in order.
	a2 := ask("k", 400, 800)
	want(t, read(t, host), `{"type":"rtc_bridge","m":{"t":"vdisplay","id":"k","width":400,"height":800,"seq":2}}`)
	a3 := ask("k", 0, 0)
	want(t, read(t, host), `{"type":"rtc_bridge","m":{"t":"vdisplay","id":"k","width":0,"height":0,"seq":3}}`)
	write(t, host, `{"type":"rtc_bridge","m":{"t":"vdisplay","id":"k","error":"no room"}}`)
	if a := wait(a2); a.err == nil || a.err.Error() != "no room" {
		t.Fatalf("%+v", a)
	}
	write(t, host, `{"type":"rtc_bridge","m":{"t":"vdisplay","id":"k","removed":true}}`)
	if a := wait(a3); a.err != nil || a.info != nil {
		t.Fatalf("%+v", a)
	}

	// Numbered: an answer goes to its own ask, and one that comes after
	// its ask gave up goes to none (not to the next ask: 2026-12-11).
	wasVD := vdTimeout
	vdTimeout = 30 * time.Millisecond
	late := ask("k", 300, 600)
	want(t, read(t, host), `{"type":"rtc_bridge","m":{"t":"vdisplay","id":"k","width":300,"height":600,"seq":4}}`)
	if a := wait(late); a.err == nil || a.err.Error() != "the virtual display did not come up in time" {
		t.Fatalf("%+v", a)
	}
	vdTimeout = wasVD
	a5 := ask("k", 600, 300)
	want(t, read(t, host), `{"type":"rtc_bridge","m":{"t":"vdisplay","id":"k","width":600,"height":300,"seq":5}}`)
	nodeFrames := len(r.node.frames())
	write(t, host, `{"type":"rtc_bridge","m":{"t":"vdisplay","id":"k","seq":4,"displayId":6,"width":600,"height":1200}}`)
	write(t, host, `{"type":"rtc_bridge","m":{"t":"vdisplay","id":"k","seq":5,"displayId":7,"width":1200,"height":600}}`)
	if a := wait(a5); a.err != nil || a.info == nil || a.info.ID != 7 {
		t.Fatalf("%+v", a)
	}
	if n := len(r.node.frames()); n != nodeFrames {
		t.Fatalf("a late numbered answer went to Node: %d frames, was %d", n, nodeFrames)
	}

	// The window moved, not moved, and an old bridge that never answers.
	move := func(wid int64) chan bool {
		ch := make(chan bool, 1)
		go func() { ch <- r.hub.MoveWindowOnto(ctx, "k", wid) }()
		return ch
	}
	m1 := move(41)
	want(t, read(t, host), `{"type":"rtc_bridge","m":{"t":"vdwindow","id":"k","window":41}}`)
	write(t, host, `{"type":"rtc_bridge","m":{"t":"vdwindow","id":"k","window":41,"moved":false}}`)
	if <-m1 {
		t.Fatal("moved")
	}
	m2 := move(42)
	want(t, read(t, host), `{"type":"rtc_bridge","m":{"t":"vdwindow","id":"k","window":42}}`)
	write(t, host, `{"type":"rtc_bridge","m":{"t":"vdwindow","id":"k","window":42,"moved":true}}`)
	if !<-m2 {
		t.Fatal("not moved")
	}
	was := vdWindowTimeout
	vdWindowTimeout = 30 * time.Millisecond
	m3 := move(43)
	want(t, read(t, host), `{"type":"rtc_bridge","m":{"t":"vdwindow","id":"k","window":43}}`)
	ok := <-m3
	vdWindowTimeout = was
	if !ok {
		t.Fatal("an unanswered move counts as moved")
	}

	// The host going answers what waits and tells the listeners.
	a4 := ask("k", 390, 844)
	want(t, read(t, host), `{"type":"rtc_bridge","m":{"t":"vdisplay","id":"k","width":390,"height":844,"seq":6}}`)
	_ = host.Close(websocket.StatusNormalClosure, "")
	if a := wait(a4); a.err == nil || a.err.Error() != "native bridge closed" {
		t.Fatalf("%+v", a)
	}
	eventually(t, func() bool { return notes() == "back|gone" })
	if r.hub.VirtualDisplays() {
		t.Fatal("virtual displays after the host went")
	}
	r.hub.mu.Lock()
	left := len(r.hub.rtc.vdWaiters) + len(r.hub.rtc.vdWinWaiters)
	r.hub.mu.Unlock()
	if left != 0 {
		t.Fatal("waiters left", left)
	}
}

func TestG201d2SessionOptions(t *testing.T) {
	r := newRig(t, jsonx.NewObject(), false)
	host := r.dial(HostPath, false)
	want(t, read(t, host), `{"type":"welcome","version":1,"engine":"E"}`)
	write(t, host, `{"type":"rtc_bridge","m":{"t":"ready","codecs":["h264"]}}`)
	eventually(t, r.hub.RTCAvailable)
	if r.hub.VirtualDisplays() {
		t.Fatal("virtual displays the bridge never offered")
	}

	var mu sync.Mutex
	var got []string
	note := func(s string) {
		mu.Lock()
		got = append(got, s)
		mu.Unlock()
	}
	sess, err := r.hub.CreateRTC(RTCOptions{
		Width: 1280, Height: 800, MaxWidth: 1920, MaxHeight: 1920,
		Source: &RTCDisplaySource{ID: "screen:5:0", MaxWidth: 1920, MaxHeight: 1920},
		Audio:  true, MaxBitrate: 8000000, Fps: 60, NoCursor: true, Hevc444: true,
	}, RTCHandlers{
		Source: func(s RTCSource) {
			w, h := -1.0, -1.0
			if s.Width != nil {
				w = *s.Width
			}
			if s.Height != nil {
				h = *s.Height
			}
			moved := ""
			if s.Moved != nil {
				moved = " moved " + jsonx.MarshalString([]any{s.Moved.Display, s.Moved.Lost})
			}
			note(s.Kind + " " + jsonx.MarshalString([]any{w, h, s.Audio, s.HidesCursor}) + moved)
		},
		RetargetFailed: func(e string) { note("retarget " + e) },
	})
	if err != nil {
		t.Fatal(err)
	}
	id := sess.ID()
	want(t, read(t, host), `{"type":"rtc_bridge","m":{"t":"create","id":"`+id+`","iceServers":[],"relayOnly":false,"width":1280,"height":800,"maxWidth":1920,"maxHeight":1920,"source":{"kind":"display","id":"screen:5:0","maxWidth":1920,"maxHeight":1920},"audio":true,"maxBitrate":8000000,"fps":60,"cursor":false,"hevc444":true}}`)

	fps, disp, on := 30, int64(7), true
	sess.Update(RTCLimits{Fps: &fps, Cursor: &on, Display: &disp})
	want(t, read(t, host), `{"type":"rtc_bridge","m":{"t":"update","id":"`+id+`","fps":30,"cursor":true,"display":7}}`)

	for _, m := range []string{
		`{"t":"source","id":"ID","kind":"display","width":1280,"height":800,"audio":true,"hidesCursor":true}`,
		`{"t":"source","id":"ID","kind":"canvas"}`,
		`{"t":"source","id":"ID","kind":"display","width":390,"height":844,"display":3,"lost":5}`,
		`{"t":"retarget","id":"ID","error":"no such display"}`,
		`{"t":"retarget","id":"ID"}`,
	} {
		write(t, host, `{"type":"rtc_bridge","m":`+strings.ReplaceAll(m, "ID", id)+`}`)
	}
	eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(got) == 5
	})
	mu.Lock()
	want(t, strings.Join(got, "|"), `display [1280,800,true,true]|canvas [-1,-1,false,false]|display [390,844,false,false] moved [3,5]|retarget no such display|retarget retarget failed`)
	mu.Unlock()
	sess.Close()
}

// AskScreen goes to the app with the session it was missing for, and is
// left out otherwise.
func TestCreateAskScreen(t *testing.T) {
	r := newRig(t, jsonx.NewObject(), false)
	host := r.dial(HostPath, false)
	want(t, read(t, host), `{"type":"welcome","version":1,"engine":"E"}`)
	write(t, host, `{"type":"rtc_bridge","m":{"t":"ready","codecs":["h264"]}}`)
	eventually(t, r.hub.RTCAvailable)
	sess, err := r.hub.CreateRTC(RTCOptions{AskScreen: true}, RTCHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	want(t, read(t, host), `{"type":"rtc_bridge","m":{"t":"create","id":"`+sess.ID()+`","iceServers":[],"relayOnly":false,"audio":false,"askScreen":true}}`)
	sess.Close()
}
