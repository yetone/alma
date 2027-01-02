package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/activity/recorder"
	"github.com/yetone/alma/server-go/internal/capturehost"
	"github.com/yetone/alma/server-go/internal/computeruse"
	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/iabhost"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/screenlive"
	"github.com/yetone/alma/server-go/internal/store"
	"github.com/yetone/alma/server-go/internal/terminal"
)

// G201e2: the phone's Screen tab (/ws/screen) on Go: a Mac with the
// native app hosting the bridge (G201f: by default; ALMA_GO_SCREEN_LIVE=0
// or ALMA_GO_ROUTES=-screen-live leave it to Node, as do other systems).

const screenLiveGroup = "screen-live"

// screenLiveState is what the Go screen keeps beside its hub.
type screenLiveState struct {
	lanes *computeruse.Lanes
	once  sync.Once
	cu    *recorder.CUDaemon
}

func (s *Server) startScreenLive(r *router.Registry) {
	r.Handle(http.MethodGet, "/api/screen-live/diag", screenLiveGroup, false, s.screenLiveDiag)
	if !screenLiveOnGo(runtime.GOOS, os.Getenv("ALMA_GO_SCREEN_LIVE")) || s.Iab == nil || !r.Enabled(screenLiveGroup) {
		return
	}
	s.screenLiveSt.lanes = &computeruse.Lanes{Ensure: s.screenLiveEnsure}
	s.ScreenLive = &screenlive.Sockets{Hub: screenlive.NewHub(s.screenLiveDeps(s.Iab))}
	// A paired phone removed: its Screen tab closes too.
	s.Iab.OnClosePhones(s.ScreenLive.ClosePhones)
	r.Handle(http.MethodGet, "/api/herdr/screen-file", screenLiveGroup, false, s.screenClipFile)
}

// screenLiveOnGo: a Mac's screen (G201f), a Windows computer's (G201g3)
// and a Linux one's (G202m) are Go's unless ALMA_GO_SCREEN_LIVE=0 leaves
// them to Node.
func screenLiveOnGo(goos, env string) bool {
	return (goos == "darwin" || goos == "windows" || goos == "linux") && env != "0"
}

func (s *Server) screenLiveDeps(iab *iabhost.Hub) screenlive.Deps {
	d := screenlive.Deps{
		Platform:        runtime.GOOS,
		Helper:          screenHelper{s.screenLiveSt.lanes},
		HelperAvailable: func() bool { return s.cuHelperPath() != "" },
		Displays: func() []screenlive.Display {
			if s.NativePower == nil {
				return nil
			}
			return screenDisplays(s.NativePower.Displays())
		},
		Logf: log.Printf,
		RTC: screenlive.RTCBridge{
			Available:     iab.RTCAvailable,
			WhenAvailable: iab.WhenAvailable,
			Codecs:        iab.RTCCodecs,
			Motion:        iab.RTCMotion,
			Create: func(o iabhost.RTCOptions, h iabhost.RTCHandlers) (screenlive.RTCVideo, error) {
				sess, err := iab.CreateRTC(o, h)
				if err != nil {
					return nil, err
				}
				return sess, nil
			},
		},
		DisplaySource: func(ctx context.Context, id int64) string {
			if !s.screenGranted() || nativeCaptureOff(runtime.GOOS, os.Getenv) {
				return ""
			}
			return displaySourceIn(s.captureSources(ctx, "screen"), id)
		},
		WindowSource: func(ctx context.Context, id int64) string {
			// One window as video is a Mac's (Windows sends its window shots).
			if runtime.GOOS != "darwin" || !s.screenGranted() {
				return ""
			}
			return windowSourceIn(s.captureSources(ctx, "window"), id)
		},
		ScreenDenied: func() bool { return runtime.GOOS == "darwin" && !s.screenGranted() },
		PhoneDisplays: screenlive.NewPhoneDisplays(screenlive.PhoneDisplayBridge{
			Available: iab.VirtualDisplays,
			Make: func(ctx context.Context, key string, w, h float64) (*screenlive.VirtualDisplayInfo, error) {
				i, err := iab.VirtualDisplay(ctx, key, w, h)
				if err != nil || i == nil {
					return nil, err
				}
				return &screenlive.VirtualDisplayInfo{ID: i.ID, X: i.X, Y: i.Y, Width: i.Width, Height: i.Height, Scale: i.Scale}, nil
			},
			MoveWindowOnto: func(ctx context.Context, key string, wid int64) (bool, error) {
				return iab.MoveWindowOnto(ctx, key, wid), nil
			},
			OnVirtualDisplays: iab.OnVirtualDisplays,
		}, nil, log.Printf),
	}
	s.screenLiveMore(&d)
	if runtime.GOOS == "windows" && s.Capture != nil {
		s.screenLiveOwn(&d, s.Capture)
	}
	if runtime.GOOS == "linux" && s.Capture != nil {
		s.screenLiveLinux(&d, s.Capture, hostLinuxReach())
	}
	return d
}

// screenHelper is the lanes as the session's Helper: their errors are
// ComputerUseErrors there.
type screenHelper struct{ l *computeruse.Lanes }

func (h screenHelper) Call(ctx context.Context, lane, cmd string, args any, timeout time.Duration) (any, error) {
	v, err := h.l.Call(ctx, lane, cmd, args, timeout)
	if err == nil {
		return v, nil
	}
	var ce *computeruse.Error
	if errors.As(err, &ce) {
		return nil, &screenlive.HelperError{Code: ce.Code, Message: ce.Message, Retryable: ce.Retryable()}
	}
	return nil, err
}

// screenLiveEnsure is the lanes' daemon: the PiP's client when Go runs
// the PiP, else one of the screen's own.
func (s *Server) screenLiveEnsure(_ context.Context, stale bool) (string, error) {
	return s.goCU().Ensure(stale)
}

// goCU is the daemon client Go's own lanes share: the PiP pump's when the
// stack is Go's (G227: the computer-use routes' too while Node is idle).
func (s *Server) goCU() *recorder.CUDaemon {
	st := &s.screenLiveSt
	st.once.Do(func() {
		if s.pipCU != nil {
			st.cu = s.pipCU
			return
		}
		cu := &recorder.CUDaemon{Helper: s.cuHelperPath, UserData: store.DataDir(), Logf: log.Printf}
		if s.NativePower != nil {
			cu.Grants = s.NativePower.Grants
		}
		st.cu = cu
	})
	return st.cu
}

// screenGranted is getMediaAccessStatus('screen') === 'granted' in the
// shim: the native app's say, granted until it has said.
func (s *Server) screenGranted() bool {
	if s.NativePower == nil {
		return true
	}
	screen, _ := s.NativePower.Grants()
	return screen
}

func (s *Server) captureSources(ctx context.Context, kind string) []capturehost.Source {
	if s.Capture == nil {
		return nil
	}
	return s.Capture.Sources(ctx, []string{kind})
}

// displaySourceIn is displaySource's match on a Mac: the display's own,
// else the first.
func displaySourceIn(list []capturehost.Source, id int64) string {
	want := strconv.FormatInt(id, 10)
	for _, src := range list {
		if src.DisplayID == want {
			return src.ID
		}
	}
	if len(list) > 0 {
		return list[0].ID
	}
	return ""
}

// windowSourceIn is windowSource's match: window:<id>:…
func windowSourceIn(list []capturehost.Source, id int64) string {
	prefix := fmt.Sprintf("window:%d:", id)
	for _, src := range list {
		if strings.HasPrefix(src.ID, prefix) {
			return src.ID
		}
	}
	return ""
}

// screenDisplays reads the shim's nativeDisplays as screen.getAllDisplays
// hands them to screen-live.
func screenDisplays(list []any) []screenlive.Display {
	out := make([]screenlive.Display, 0, len(list))
	for _, e := range list {
		o, _ := jsonx.AsObject(e)
		if o == nil {
			continue
		}
		id, ok := o.Val("id").(float64)
		if !ok {
			continue
		}
		d := screenlive.Display{ID: int64(id), HasID: true, Scale: 1}
		d.Label, _ = o.Val("label").(string)
		d.Internal = o.Val("internal") == true
		d.Primary = o.Val("primary") == true
		if b, _ := jsonx.AsObject(o.Val("bounds")); b != nil {
			d.Width, _ = b.Val("width").(float64)
			d.Height, _ = b.Val("height").(float64)
		}
		if f, ok := o.Val("scaleFactor").(float64); ok && f > 0 {
			d.Scale = f
		}
		out = append(out, d)
	}
	return out
}

// screenLiveSocket serves /ws/screen (Node matched it on the pathname).
func (s *Server) screenLiveSocket(w http.ResponseWriter, r *http.Request) bool {
	if s.ScreenLive == nil || terminal.Pathname(r.RequestURI) != screenlive.Path {
		return false
	}
	q, err := url.ParseQuery(rawQuery(r.RequestURI))
	if err != nil {
		return false // a query Go reads otherwise than URLSearchParams: Node's
	}
	phone := isPhoneRequest(r.Header)
	if phone && s.Bridge != nil {
		s.Bridge.PhoneSeen()
	}
	opts := screenlive.ParseQuery(q)
	opts.RelockWhenPhoneLeaves = s.relockWhenPhoneLeaves
	iab := s.Iab
	opts.IceServers = func(context.Context) ([]any, error) { return iab.IceServers(), nil }
	if iab != nil {
		go iab.IceServers() // there by the time the video is asked for
	}
	s.ScreenLive.ServeHTTP(w, r, opts, s.revoked(r.Context(), r.Header), phone)
	return true
}

// relockWhenPhoneLeaves is relockWhenPhoneLeavesIn(settingsData):
// anything but an explicit false keeps the re-lock.
func (s *Server) relockWhenPhoneLeaves() (bool, error) {
	if s.Settings == nil {
		return true, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := s.Settings.Stored(ctx)
	if err != nil {
		return true, err
	}
	return relockIn(st), nil
}

func relockIn(st *jsonx.Object) bool {
	if st == nil {
		return true
	}
	screen, _ := jsonx.AsObject(st.Val("screen"))
	if screen == nil {
		return true
	}
	return screen.Val("relockWhenPhoneLeaves") != false
}

// screenClipFile is GET /api/herdr/screen-file?id=…&offset=N: a part of a
// file copied on this computer and offered to a viewer of its screen
// (screenlive/clipfiles.go). Under /api/herdr/ so that every route to
// another computer carries it.
func (s *Server) screenClipFile(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	q := r.URL.Query()
	path, ok := s.ScreenLive.Hub.ClipFile(q.Get("id"))
	if !ok {
		httpx.Error(w, r, http.StatusNotFound, "that file is no longer on the clipboard")
		return nil
	}
	offset, err := strconv.ParseInt(cmp.Or(q.Get("offset"), "0"), 10, 64)
	if err != nil || offset < 0 {
		httpx.Error(w, r, http.StatusBadRequest, "bad offset")
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		httpx.Error(w, r, http.StatusNotFound, "that file can't be read")
		return nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.NewSectionReader(f, offset, screenlive.ClipFileChunk))
	if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "that file can't be read")
		return nil
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Length", strconv.Itoa(len(b)))
	_, _ = w.Write(b)
	return nil
}

// screenLiveDiag is GET /api/screen-live/diag (screenLiveDiagnostics).
func (s *Server) screenLiveDiag(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	if s.ScreenLive == nil {
		return httpx.ErrDefer
	}
	d := s.ScreenLive.Hub.Diagnostics()
	httpx.JSON(w, r, http.StatusOK, screenDiagReport(d, s.screenHelperPing(r.Context()), memRSS()))
	return nil
}

// screenDiagReport lays the hub's numbers out in Node's order: at,
// sessions, helper, mainThread, rss, events. Go has no event loop to
// stall: mainThread is always quiet.
func screenDiagReport(d *jsonx.Object, helper *jsonx.Object, rss uint64) *jsonx.Object {
	o := jsonx.NewObject()
	o.Set("at", d.Val("at"))
	o.Set("sessions", d.Val("sessions"))
	o.Set("helper", helper)
	mt := jsonx.NewObject()
	mt.Set("stalls", 0)
	mt.Set("worstMs", 0)
	mt.Set("recent", []any{})
	o.Set("mainThread", mt)
	o.Set("rss", rss)
	o.Set("events", d.Val("events"))
	return o
}

// screenHelperPing is the diag's helper: a ping, three seconds at most.
func (s *Server) screenHelperPing(ctx context.Context) *jsonx.Object {
	avail := s.cuHelperPath() != ""
	o := jsonx.NewObject()
	o.Set("available", avail)
	if !avail || s.screenLiveSt.lanes == nil {
		return o
	}
	return pingReport(ctx, screenHelper{s.screenLiveSt.lanes}, time.Now)
}

// pingReport pings the daemon on the shared connection.
func pingReport(ctx context.Context, h screenlive.Helper, now func() time.Time) *jsonx.Object {
	o := jsonx.NewObject()
	o.Set("available", true)
	started := now()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	v, err := h.Call(ctx, "", "ping", jsonx.NewObject(), 10*time.Second)
	ms := now().Sub(started).Milliseconds()
	if err != nil {
		msg := err.Error()
		var he *screenlive.HelperError
		if errors.As(err, &he) && he.Code == "aborted" {
			msg = "no answer in 3s"
		}
		o.Set("ok", false)
		o.Set("ms", ms)
		o.Set("error", msg)
		return o
	}
	pong, _ := jsonx.AsObject(v)
	o.Set("ok", true)
	o.Set("ms", ms)
	if pong != nil {
		// undefined is left out, as JSON.stringify does.
		if v, ok := pong.Get("version"); ok {
			o.Set("version", v)
		}
		if v, ok := pong.Get("uptime_s"); ok {
			o.Set("uptimeS", v)
		}
	}
	return o
}

func memRSS() uint64 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.Sys
}
