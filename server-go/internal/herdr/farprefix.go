package herdr

// Another computer's Alma as a whole: /api/herdr/machine-alma/<computer>/api/…
// is /api/… of the Alma on that computer, and …/ws/… its socket.
//
// farroutes.go answers the questions about a chat. What surrounds the chat is
// not about one: the dock's Files, Changes, Preview and Terminal, a file card's
// picture, a page the agent wrote. The app has one client for these, pointed
// at the computer the chat is on. Switched to that computer the client goes
// through the pairing; for a chat in this computer's own list it had nowhere
// to go, and the dock was a read-only list of files (yetone). With this
// prefix the same client does the same there.
//
// Whoever may ask this Alma can already have hc run any command on that
// computer (a terminal there, an agent's prompt), so the prefix opens
// nothing more to them. That Alma can't tell who asks, though: a page's
// Origin and a device's name stay here. So a page is refused here as
// everywhere (originguard), and so is a device that is let in no more. The
// phone's app has the routes of farroutes.go. A paired desktop is let
// through, though it comes by the phones' tunnels: what is refused to those
// alone is refused to everybody (farPathNo).

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lazyre"
	"github.com/yetone/alma/server-go/internal/router"
)

// FarPrefix and a computer's name, escaped, stand before the path.
const FarPrefix = "/api/herdr/machine-alma/"

// farPrefixWrite: a commit's hooks or an install run while it is waited for.
const farPrefixWrite = 5 * time.Minute

var (
	farPathOK = lazyre.New(`(?i)^/(api|ws)/[a-z0-9]`)
	// Not on from there to a third computer, and not what an Alma gives only
	// to programs of its own computer, which hc's curl is one of.
	farPathNo = lazyre.New(`(?i)^/api/(herdr-remote|alma-remote|herdr/machine-alma|herdr/far-sockets|debug|native-power|(update|window-capture)/native-host)(/|$)`)
)

func (s *Service) registerFarPrefix(r *router.Registry) {
	for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		r.Handle(m, FarPrefix+":machine/{*path}", Group, m != http.MethodGet, s.farPrefix)
	}
	r.HandleWSPrefix(FarPrefix, Group, http.HandlerFunc(s.farPrefixSocket))
	s.registerFarSockets(r)
}

// farPrefixPath is the computer and the path there, escaped as it came.
func farPrefixPath(r *http.Request) (machine, path string, ok bool) {
	p := r.URL.EscapedPath()
	if len(p) < len(FarPrefix) || !strings.EqualFold(p[:len(FarPrefix)], FarPrefix) {
		return "", "", false
	}
	name, rest, _ := strings.Cut(p[len(FarPrefix):], "/")
	machine, err := url.PathUnescape(name)
	if err != nil || machine == "" {
		return "", "", false
	}
	path = "/" + rest
	if !farPathAllowed(path) {
		return "", "", false
	}
	return machine, path, true
}

// farPathAllowed judges an escaped path as the router there will read it.
func farPathAllowed(path string) bool {
	p, err := url.PathUnescape(path)
	if err != nil || strings.ContainsAny(p, "\\\x00") || !farPathOK.MatchString(p) || farPathNo.MatchString(p) {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "." || seg == ".." { // curl would walk them
			return false
		}
	}
	return true
}

// farPrefixTo is where r goes; answered is that it goes nowhere, and has
// been told so.
func (s *Service) farPrefixTo(w http.ResponseWriter, r *http.Request) (machine, path string, answered bool) {
	refuse := func(status int, code, msg string) {
		httpx.JSON(w, r, status, obj("error", obj("code", code, "message", msg)))
	}
	if s.FromPhone != nil && s.FromPhone(r) {
		refuse(http.StatusForbidden, "forbidden", "Not available from the phone")
		return "", "", true
	}
	machine, path, ok := farPrefixPath(r)
	if !ok {
		refuse(http.StatusNotFound, "not_found", "No such path")
		return "", "", true
	}
	if s.Runtime == nil {
		refuse(http.StatusServiceUnavailable, "unavailable", "herdr-core is not running")
		return "", "", true
	}
	return machine, path, false
}

func (s *Service) farPrefix(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
	machine, path, answered := s.farPrefixTo(w, r)
	if answered {
		return nil
	}
	if over {
		httpx.JSON(w, r, http.StatusRequestEntityTooLarge, obj("error", obj("code", "too_large", "message", "Too large to send to "+machine)))
		return nil
	}
	if r.URL.RawQuery != "" {
		path += "?" + r.URL.RawQuery
	}
	q := FarRequest{Method: r.Method, Path: path, Header: r.Header, Body: body}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		q.Timeout = farPrefixWrite
	}
	a, e := s.Runtime.farAlmas().Ask(r.Context(), machine, q)
	if e != nil {
		httpx.JSON(w, r, e.Status, farPrefixError(e))
		return nil
	}
	farGive(w, r, a)
	return nil
}

// farPrefixError is {error, code}: these routes' own clients read a string.
func farPrefixError(e *FarError) *jsonx.Object {
	return obj("error", e.Message, "code", e.Code)
}
