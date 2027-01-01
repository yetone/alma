// Package router is the registry of routes the Go server answers itself.
// Everything not registered here, or registered under a group that the kill
// switch turned off, goes to the Node server through the proxy.
package router

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/yetone/alma/server-go/internal/httpx"
)

// Handler answers a Go-owned HTTP route. body is the request body when the
// route asked for it (at most httpx.BodyLimit+1 bytes; over says it was
// cut). Returning httpx.ErrDefer before writing anything sends the request
// on to Node instead; any other error is logged after a 500.
type Handler func(w http.ResponseWriter, r *http.Request, body []byte, over bool) error

// Route is one registered route.
type Route struct {
	Method   string
	Path     string
	Group    string
	WantBody bool
	Handler  Handler
}

// WSRoute is a WebSocket endpoint the Go server owns.
type WSRoute struct {
	Path    string
	Group   string
	Handler http.Handler
}

// Registry holds the Go routes and the kill switch.
type Registry struct {
	routes  map[string]*Route   // "METHOD /path" (path lower-cased)
	pattern []*patternRoute     // routes with :params or {*wildcards}, in registration order
	ws      map[string]*WSRoute // "/path"
	wsPre   []*WSRoute          // "/ws/x/": every path under it
	around  map[string]func(rt *Route, next Handler) Handler
	enabled func(group string) bool
}

// New returns a registry whose groups are switched by spec (see ParseGroups).
func New(spec string) *Registry {
	return &Registry{routes: map[string]*Route{}, ws: map[string]*WSRoute{}, enabled: ParseGroups(spec)}
}

// Enabled reports whether a group's routes are served by Go.
func (g *Registry) Enabled(group string) bool { return g.enabled(group) }

// Handle registers an HTTP route. Paths match like Express's:
// case-insensitively, with or without one trailing slash, and GET routes
// also answer HEAD. A segment ":name" takes one path segment and a final
// "{*name}" the rest (one or more segments, joined by "/" as Express 5
// hands them over); handlers read them with Param. Literal routes win over
// pattern routes, and pattern routes are tried in registration order, so
// register them in the order Express does.
func (g *Registry) Handle(method, path, group string, wantBody bool, h Handler) {
	rt := &Route{Method: method, Path: path, Group: group, WantBody: wantBody, Handler: h}
	if strings.ContainsAny(path, ":{") {
		g.pattern = append(g.pattern, &patternRoute{Route: rt, segs: strings.Split(strings.Trim(path, "/"), "/")})
		return
	}
	g.routes[method+" "+normalize(path)] = rt
}

// Around has f answer a group's requests, the routes registered later too:
// f is given the route a request matched (its Path as registered) and the
// handler that would have answered it. One f a group.
func (g *Registry) Around(group string, f func(rt *Route, next Handler) Handler) {
	if g.around == nil {
		g.around = map[string]func(*Route, Handler) Handler{}
	}
	g.around[group] = f
}

func (g *Registry) wrapped(rt *Route) *Route {
	if g.around[rt.Group] == nil {
		return rt
	}
	cp := *rt
	cp.Handler = g.around[rt.Group](rt, rt.Handler)
	return &cp
}

type patternRoute struct {
	*Route
	segs []string
}

type paramsKey struct{}

// Param returns the decoded path parameter name of the route r matched
// ("" when absent).
func Param(r *http.Request, name string) string {
	m, _ := r.Context().Value(paramsKey{}).(map[string]string)
	return m[name]
}

// match reports the decoded params when escaped path p matches the route.
// ok is true with bad set when a parameter does not decode, which Express
// answers with a 400 of its own: the request then goes to Node.
func (pr *patternRoute) match(p string) (params map[string]string, ok, bad bool) {
	if len(p) > 1 {
		p = strings.TrimSuffix(p, "/")
	}
	got := strings.Split(strings.TrimPrefix(p, "/"), "/")
	params = map[string]string{}
	for i, seg := range pr.segs {
		if strings.HasPrefix(seg, "{*") && strings.HasSuffix(seg, "}") && i == len(pr.segs)-1 {
			if i >= len(got) {
				return nil, false, false
			}
			rest := got[i:]
			parts := make([]string, len(rest))
			for j, s := range rest {
				if s == "" {
					return nil, false, false
				}
				d, err := url.PathUnescape(s)
				if err != nil || !utf8.ValidString(d) {
					bad = true
				}
				parts[j] = d
			}
			params[seg[2:len(seg)-1]] = strings.Join(parts, "/")
			return params, true, bad
		}
		if i >= len(got) {
			return nil, false, false
		}
		if strings.HasPrefix(seg, ":") {
			if got[i] == "" {
				return nil, false, false
			}
			d, err := url.PathUnescape(got[i])
			if err != nil || !utf8.ValidString(d) {
				bad = true
			}
			params[seg[1:]] = d
			continue
		}
		if !strings.EqualFold(seg, got[i]) {
			return nil, false, false
		}
	}
	if len(got) != len(pr.segs) {
		return nil, false, false
	}
	return params, true, bad
}

func (g *Registry) lookupPattern(method, p string) *Route {
	for _, pr := range g.pattern {
		if pr.Method != method {
			continue
		}
		params, ok, bad := pr.match(p)
		if !ok {
			continue
		}
		if !g.enabled(pr.Group) {
			// Express takes the first match; a switched-off route is Node's.
			return nil
		}
		h := g.wrapped(pr.Route).Handler // inside, so that it can read the params
		cp := *pr.Route
		if bad {
			cp.Handler = func(http.ResponseWriter, *http.Request, []byte, bool) error { return httpx.ErrDefer }
		} else {
			cp.Handler = func(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
				return h(w, r.WithContext(context.WithValue(r.Context(), paramsKey{}, params)), body, over)
			}
		}
		return &cp
	}
	return nil
}

// HandleWS registers a WebSocket endpoint.
func (g *Registry) HandleWS(path, group string, h http.Handler) {
	g.ws[path] = &WSRoute{Path: path, Group: group, Handler: h}
}

// HandleWSPrefix registers a WebSocket endpoint for every path that starts
// with prefix (Node's path.startsWith('/ws/x/')); exact paths win.
func (g *Registry) HandleWSPrefix(prefix, group string, h http.Handler) {
	g.wsPre = append(g.wsPre, &WSRoute{Path: prefix, Group: group, Handler: h})
}

// Lookup returns the enabled Go route for r, if any.
func (g *Registry) Lookup(r *http.Request) *Route {
	p := normalize(r.URL.EscapedPath())
	rt := g.routes[r.Method+" "+p]
	if rt == nil && r.Method == http.MethodHead {
		rt = g.routes[http.MethodGet+" "+p]
	}
	if rt == nil {
		raw := r.URL.EscapedPath()
		if rt = g.lookupPattern(r.Method, raw); rt == nil && r.Method == http.MethodHead {
			rt = g.lookupPattern(http.MethodGet, raw)
		}
		return rt
	}
	if !g.enabled(rt.Group) {
		return nil
	}
	return g.wrapped(rt)
}

// LookupWS returns the enabled Go WebSocket endpoint for r, if any. The ws
// server on the Node side matches the exact pathname, so this does too.
func (g *Registry) LookupWS(r *http.Request) *WSRoute {
	p := r.URL.EscapedPath()
	rt := g.ws[p]
	if rt == nil {
		for _, pr := range g.wsPre {
			if strings.HasPrefix(p, pr.Path) {
				rt = pr
				break
			}
		}
	}
	if rt == nil || !g.enabled(rt.Group) {
		return nil
	}
	return rt
}

// Routes lists the registered routes (for logs and tests).
func (g *Registry) Routes() (routes []*Route, ws []*WSRoute) {
	for _, r := range g.routes {
		routes = append(routes, r)
	}
	for _, r := range g.pattern {
		routes = append(routes, r.Route)
	}
	for _, r := range g.ws {
		ws = append(ws, r)
	}
	ws = append(ws, g.wsPre...)
	return routes, ws
}

func normalize(p string) string {
	p = strings.ToLower(p)
	if len(p) > 1 {
		p = strings.TrimSuffix(p, "/")
	}
	return p
}

// ParseGroups reads the kill switch (ALMA_GO_ROUTES):
//
//	"" | "all" | "on"      every group is served by Go
//	"off" | "none" | "0"   none: the Go server is a pure proxy
//	"settings,health"      only these groups
//	"-settings"            every group but these
//	"health,-settings"     a list with exclusions (the list wins)
func ParseGroups(spec string) func(string) bool {
	spec = strings.TrimSpace(strings.ToLower(spec))
	switch spec {
	case "", "all", "on", "1":
		return func(string) bool { return true }
	case "off", "none", "0":
		return func(string) bool { return false }
	}
	include, exclude := map[string]bool{}, map[string]bool{}
	for _, f := range strings.Split(spec, ",") {
		f = strings.TrimSpace(f)
		switch {
		case f == "":
		case strings.HasPrefix(f, "-"):
			exclude[f[1:]] = true
		default:
			include[f] = true
		}
	}
	return func(group string) bool {
		if exclude[group] {
			return false
		}
		return len(include) == 0 || include[group]
	}
}
