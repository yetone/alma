package server

// G22: the plugin reads of a lazy Node child that is idle. lazyBootNeed
// starts Node at boot whenever a plugin it would activate is on disk (G46:
// unless every such plugin is dormant, whose commands Go then lists), so
// an idle child's plugin host, a Node started now, holds no activated
// plugin that shows anything:
//
//   - GET /api/plugin-sign-in/prompts, /api/plugins/ui-host,
//     /api/plugins/commands and /api/plugin-themes answer what only
//     activated plugins fill: no prompt, no status-bar item, no command, no
//     theme (themeManager's currentThemeId starts null);
//   - the B94 host's "state" with no plugin on disk at all is a loaded host
//     with an empty map and no known updates, so GET /api/plugins,
//     /api/plugins/updates/known and the others built on it are Go's; the
//     "set-updates" of an empty list (GET /api/plugins/updates over no
//     plugin) is setKnownUpdates([]) and its broadcast.
//
// Kill switch ALMA_NODE_GEN_LAZY_PLUGINS=1.

import (
	"context"
	"net/http"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/plugins"
	"github.com/yetone/alma/server-go/internal/pluginspath"
	"github.com/yetone/alma/server-go/internal/router"
)

// pluginsIdle: Node is idle and none of the plugins on disk is enabled,
// or every enabled one is dormant (G46, plugins/live.go): one that only
// answers its providers' and commands' calls, each of which wakes Node.
func (s *Server) pluginsIdle(ctx context.Context) bool {
	_, ok := s.pluginsIdleSet(ctx)
	return ok
}

// pluginsIdleSet is pluginsIdle and the set it read.
func (s *Server) pluginsIdleSet(ctx context.Context) (plugins.Set, bool) {
	set, why := s.pluginsIdleWhy(ctx)
	return set, why == ""
}

// pluginsIdleWhy is pluginsIdleSet with, when Node answers, a fixed phrase
// saying why (G369), for the wake reason.
func (s *Server) pluginsIdleWhy(ctx context.Context) (plugins.Set, string) {
	if !s.idleFor("PLUGINS") {
		return plugins.Set{}, "not idle"
	}
	if plugins.SetKill() {
		return plugins.Set{}, "plugin set off"
	}
	dir, ok := pluginspath.Dir()
	if !ok {
		return plugins.Set{}, "no plugins dir"
	}
	set := plugins.ReadSet(ctx, s.DB(), dir)
	switch {
	case !set.Known:
		return set, "plugin set unknown"
	case !set.NodeFree():
		return set, "plugin hooks"
	}
	return set, ""
}

// pluginsHost is the B94 host: the idle answers above, else Node's.
func (s *Server) pluginsHost(ctx context.Context, op string, args *jsonx.Object) (*jsonx.Object, error) {
	if o, ok := s.pluginsHostIdle(ctx, op, args); ok {
		return o, nil
	}
	if pluginCheckOp(ctx, op) {
		return s.pluginsCheckFeed(ctx, op, args) // G328
	}
	return s.Bridge.Plugins(s.pluginStateCtx(ctx, op), op, args) // G470
}

func (s *Server) pluginsHostIdle(ctx context.Context, op string, args *jsonx.Object) (*jsonx.Object, bool) {
	if op != "state" && op != "set-updates" {
		return nil, false
	}
	if !s.idleFor("PLUGINS") || plugins.SetKill() {
		return nil, false
	}
	// G23 (g23_pluginhost.go): the boot scan's host, disabled plugins
	// included; the rule below only while it holds no known update.
	if o, ok, held := s.pluginHostIdle(ctx, op, args); ok || held {
		return o, ok
	}
	dir, ok := pluginspath.Dir()
	if !ok || !plugins.NoneOnDisk(dir) {
		return nil, false
	}
	switch op {
	case "state":
		o := jsonx.NewRecord(3)
		o.Set("initialized", true)
		o.Set("plugins", []any{})
		o.Set("knownUpdates", []any{})
		return o, true
	default: // set-updates
		if u, ok := args.Val("updates").([]any); !ok || len(u) != 0 {
			return nil, false
		}
		msg := jsonx.NewRecord(2)
		msg.Set("type", "plugin_updates_available")
		msg.Set("data", []any{})
		s.syncBroadcast("settings", []byte(jsonx.MarshalString(msg)))
		return jsonx.NewObject(), true
	}
}

// registerPluginsIdle adds the routes only Node serves otherwise.
func (s *Server) registerPluginsIdle(r *router.Registry) {
	r.Handle(http.MethodGet, "/api/plugin-sign-in/prompts", g22IdleGroup, false, s.pluginsIdleRead(func() any {
		o := jsonx.NewRecord(1)
		o.Set("prompts", []any{})
		return o
	}))
	r.Handle(http.MethodGet, "/api/plugins/ui-host", g22IdleGroup, false, s.pluginsIdleRead(func() any {
		bar := jsonx.NewRecord(2)
		bar.Set("items", []any{})
		bar.Set("socket", pluginsWSPath+"?statusBarOnly=1")
		o := jsonx.NewRecord(3)
		o.Set("version", 2.0) // PLUGIN_UI_HOST_VERSION
		o.Set("socket", pluginsWSPath)
		o.Set("statusBar", bar)
		return o
	}))
	// G46: the commands the dormant plugins registered when Node last
	// activated them (getAllCommands' order: activation order, which is
	// scan order).
	r.Handle(http.MethodGet, "/api/plugins/commands", g22IdleGroup, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		set, why := s.pluginsIdleWhy(r.Context())
		if why != "" {
			return httpx.DeferBecause(why) // G369
		}
		cmds, ok := plugins.DormantCommands(set)
		if !ok {
			return httpx.DeferBecause("plugin commands unknown") // G369
		}
		httpx.JSON(w, r, http.StatusOK, cmds)
		return nil
	})
	r.Handle(http.MethodGet, "/api/plugin-themes", g22IdleGroup, false, s.pluginThemesIdle)
}

// pluginThemesIdle is GET /api/plugin-themes while pluginsIdle: the
// dormant plugins' manifest themes (G361), none applied (themeManager's
// current theme is null until an apply, which is Node's).
func (s *Server) pluginThemesIdle(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	set, why := s.pluginsIdleWhy(r.Context())
	if why != "" {
		return httpx.DeferBecause(why) // G369
	}
	themes, ok := plugins.DormantThemes(set)
	if !ok {
		return httpx.DeferBecause("plugin themes unknown") // G369
	}
	all, dark, light := []any{}, []any{}, []any{}
	for _, t := range themes {
		info := plugins.ThemeInfo(t)
		all = append(all, info)
		switch t.Val("type") {
		case "dark":
			dark = append(dark, info)
		case "light":
			light = append(light, info)
		}
	}
	o := jsonx.NewRecord(4)
	o.Set("themes", all)
	o.Set("darkThemes", dark)
	o.Set("lightThemes", light)
	o.Set("currentThemeId", nil)
	httpx.JSON(w, r, http.StatusOK, o)
	return nil
}

// dormantThemes is the themes an idle Node's plugins would have
// registered; ok=false: Node's.
func (s *Server) dormantThemes(ctx context.Context) ([]*jsonx.Object, bool) {
	set, ok := s.pluginsIdleSet(ctx)
	if !ok {
		return nil, false
	}
	return plugins.DormantThemes(set)
}

func (s *Server) pluginsIdleRead(answer func() any) router.Handler {
	return func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		if _, why := s.pluginsIdleWhy(r.Context()); why != "" {
			return httpx.DeferBecause(why) // G369
		}
		httpx.JSON(w, r, http.StatusOK, answer())
		return nil
	}
}
