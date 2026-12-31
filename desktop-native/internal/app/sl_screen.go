package app

// What the headless server's electron shim needs of the screen for the
// phone's view of the Mac (screen-live.ts, origin c37f69b0): the displays
// with their real ids (screen.getAllDisplays, matched to desktopCapturer's
// display_id), the Screen Recording grant, and the capturable sources
// (desktopCapturer.getSources, from the capture host's GET /sources).

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// slPowerScreen adds displays, screenAccess and accessibility to a power
// feed update. The server's computer-use manager compares the two grants
// with a helper daemon it finds already running, and replaces one that
// lacks them (one an Alma that quit for an update left behind).
func slPowerScreen(update map[string]any) {
	if granted, known := slScreenAccess(); known {
		update["screenAccess"] = granted
	}
	if granted, known := slAXAccess(); known {
		update["accessibility"] = granted
	}
	if !mygo.App.IsReady() {
		return
	}
	if d := slDisplaysJSON(mygo.Screen.Displays()); len(d) > 0 {
		update["displays"] = d
	}
}

func slRectJSON(r mygo.Rectangle) map[string]any {
	return map[string]any{"x": r.X, "y": r.Y, "width": r.Width, "height": r.Height}
}

// slDisplayLabel is a display's name for the phone's list; Windows' names
// its adapter (sl_wdisplayname_windows.go).
var slDisplayLabel = func(d mygo.Display) string { return d.Label }

// slDisplaysJSON is Electron's Display objects for ds.
func slDisplaysJSON(ds []mygo.Display) []map[string]any {
	out := make([]map[string]any, 0, len(ds))
	for _, d := range ds {
		if d.Bounds.Width <= 0 || d.Bounds.Height <= 0 {
			continue
		}
		out = append(out, map[string]any{
			"id": d.ID, "label": slDisplayLabel(d),
			"bounds": slRectJSON(d.Bounds), "workArea": slRectJSON(d.WorkArea),
			"scaleFactor": d.ScaleFactor, "rotation": d.Rotation,
			"internal": d.Internal, "primary": d.Primary,
		})
	}
	return out
}

// slSourcesHandler is the capture host's GET /sources?types=screen,window.
// Listing needs the Screen Recording grant (asking would prompt), so
// without it the list is empty, as desktopCapturer's is.
func slSourcesHandler(granted func() bool, list func(screens, windows bool) ([]herdr.SlSource, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var screens, windows bool
		for _, t := range strings.Split(r.URL.Query().Get("types"), ",") {
			switch strings.TrimSpace(t) {
			case "screen":
				screens = true
			case "window":
				windows = true
			}
		}
		out := []herdr.SlSource{}
		if (screens || windows) && granted() {
			if l, err := list(screens, windows); err == nil {
				out = append(out, l...)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"sources": out})
	}
}

var slSources = slSourcesHandler(slScreenGranted, herdr.SlListSources)

// slScreenGranted is the grant where it is known (macOS); Windows asks
// for none (and Linux has no capture to list).
func slScreenGranted() bool {
	g, known := slScreenAccess()
	return !known || g
}

// slAskScreen brings up the system's own request for Screen Recording
// (macOS; nil elsewhere, where there is none).
var slAskScreen func()

var slAskedScreen atomic.Bool

// slAskScreenOnce asks when a phone opens this Mac's screen without it:
// the phone then gets slow pictures in place of video, and nothing on
// either side said why. Once a run: macOS shows it the first time only,
// and a phone tries again at every reconnect.
func slAskScreenOnce() {
	if slAskScreen == nil || slAskedScreen.Swap(true) {
		return
	}
	log.Printf("[screen-live] a phone opened this Mac's screen without Screen Recording: asking for it")
	go slAskScreen()
}
