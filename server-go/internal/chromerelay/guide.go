package chromerelay

import (
	"net/http"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The install guide on a phone: the extension goes into a browser on this
// computer, so the phone's buttons are pressed here, by the desktop app
// (desktop-native/internal/app/browser_guide_phone.go).

func (h *Hub) desktopHere() bool {
	return h.cfg.Desktop != nil && h.cfg.DesktopHere != nil && h.cfg.DesktopHere()
}

// guide is POST /api/chrome-relay/guide {action, browser?}: "look" lists
// the browsers here, "store" opens the extension's page in the Chrome Web
// Store in one, "extensions" its own extensions page with the folder
// floating over it, "browser" just starts it, "close" puts what floats
// away. The app's answer goes back as it is.
func (h *Hub) guide(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
	b, ok := reqBody(r, body, over)
	if !ok {
		return httpx.ErrDefer
	}
	in := jsonx.NewObject()
	switch a, _ := field(b, "action").(string); a {
	case "look", "store", "extensions", "browser", "close":
		in.Set("action", a)
	default:
		httpx.Error(w, r, http.StatusBadRequest, "action must be look, store, extensions, browser or close")
		return nil
	}
	if id, _ := field(b, "browser").(string); id != "" {
		in.Set("browser", id)
	}
	if !h.desktopHere() {
		o := jsonx.NewObject()
		o.Set("error", "The Alma desktop app isn't connected to this server.")
		o.Set("code", "desktop_unavailable")
		httpx.JSON(w, r, http.StatusServiceUnavailable, o)
		return nil
	}
	status, out := h.cfg.Desktop(r.Context(), in)
	httpx.JSON(w, r, status, out)
	return nil
}
