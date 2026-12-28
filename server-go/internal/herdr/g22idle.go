package herdr

// G22: GET /api/herdr/info and /api/herdr/setup on a machine with no herdr
// at all, answered while the lazy Node child is idle. With no herdr or
// Herdr Core socket on disk, no Herdr Core state folder and no Herdr Core
// binary, the HerdrService a woken Node builds is offline from its first
// refresh on: the hub's reason is "No herdr socket at <candidates>" (the
// core is missing, which is not worth a word), ping fails on the first
// candidate's connect, and the setup's phase is "missing" (no binary on a
// platform Herdr Core is built for). Anything on disk, ALMA_HERDR_SESSION
// or Windows (named pipes) leaves the routes to Node. Node's later polls
// may add the login shell's candidates to the reason; the idle answer is
// the first refresh's, from Alma's own environment.

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/herdrsock"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// IdleEnv is the idle child's environment: its env, HOME and the device
// name (macDisplayName).
type IdleEnv struct {
	Env  func(string) string
	Home string
	Host string
}

// IdleFunc reports the idle child's environment; ok=false when Node is up
// (or the kill switch ALMA_NODE_GEN_LAZY_HERDRINFO=1 is set).
type IdleFunc func(ctx context.Context) (IdleEnv, bool)

// idleOffline is the offline hub's reason and ping error, ok=false when
// herdr may be there.
func idleOffline(e IdleEnv, goos string) (reason, pingErr string, ok bool) {
	if goos == "windows" || e.Env == nil || e.Home == "" || e.Env("ALMA_HERDR_SESSION") != "" {
		return "", "", false
	}
	exists := func(p string) bool { _, err := os.Lstat(p); return err == nil }
	socks := herdrSocketCandidates(e.Env, e.Home, goos)
	for _, s := range socks {
		if exists(s) {
			return "", "", false
		}
	}
	for _, s := range coreSocketCandidates(e.Env, e.Home, goos) {
		if exists(s) {
			return "", "", false
		}
	}
	// The core's session folders (sessionSockets): none to scan.
	for _, base := range []string{e.Env("XDG_RUNTIME_DIR"), e.Env("XDG_STATE_HOME")} {
		if base != "" && exists(filepath.Join(base, "herdr-core")) {
			return "", "", false
		}
	}
	if exists(filepath.Join(e.Home, ".local", "state", "herdr-core")) {
		return "", "", false
	}
	for _, b := range coreBinaryCandidates(e.Env, e.Home, goos) {
		if exists(b) {
			return "", "", false
		}
	}
	tilde := make([]string, len(socks))
	for i, s := range socks {
		if strings.HasPrefix(s, e.Home) {
			s = "~" + s[len(e.Home):]
		}
		tilde[i] = s
	}
	// The client's call: its socket is the first candidate (read() keeps
	// it when none is there), dialed as herdrsock dials for Node.
	_, _, err := herdrsock.Call(socks[0], `{"id":"alma:1","method":"ping","params":{}}`, 3*time.Second)
	if err == nil || !strings.HasPrefix(err.Error(), "connect ENOENT ") {
		return "", "", false // up, or an error Node may word otherwise
	}
	return "No herdr socket at " + strings.Join(tilde, ", "), err.Error(), true
}

// coreSupportedHere is core-setup.ts coreSupported for this build.
func coreSupportedHere(goos, arch string) bool {
	switch goos {
	case "windows":
		return arch == "amd64"
	case "darwin", "linux":
		return arch == "amd64" || arch == "arm64"
	}
	return false
}

// infoIdle is GET /api/herdr/info's answer while Node is idle.
func (s *Service) infoIdle(ctx context.Context) (*jsonx.Object, bool) {
	if s.Idle == nil {
		return nil, false
	}
	e, ok := s.Idle(ctx)
	if !ok {
		return nil, false
	}
	reason, ping, ok := idleOffline(e, runtime.GOOS)
	if !ok {
		return nil, false
	}
	o := jsonx.NewObject()
	o.Set("online", false)
	o.Set("host", e.Host)
	o.Set("offline_reason", reason)
	o.Set("herdr_error", ping)
	o.Set("moves_tabs", true)
	return o, true
}

// setupIdle is GET /api/herdr/setup's answer while Node is idle.
func (s *Service) setupIdle(ctx context.Context) (*jsonx.Object, bool) {
	if s.Idle == nil {
		return nil, false
	}
	e, ok := s.Idle(ctx)
	if !ok {
		return nil, false
	}
	if _, _, ok := idleOffline(e, runtime.GOOS); !ok {
		return nil, false
	}
	o := jsonx.NewObject()
	o.Set("online", false)
	st := idleSetupState()
	for _, k := range st.Keys() {
		o.Set(k, st.Val(k))
	}
	return o, true
}

// IdleOffline (G22) reports that a HerdrService a woken Node builds now
// would be offline at its first refresh (no herdr on the machine), so its
// followed chats are none (followedChats of an offline hub).
func IdleOffline(e IdleEnv) bool {
	_, _, ok := idleOffline(e, runtime.GOOS)
	return ok
}
