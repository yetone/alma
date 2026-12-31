package swarm

// routes.go is routes.ts: the swarms' REST routes.

import (
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
)

// farPaths are the routes the panel calls, which may be about a swarm on
// another computer (Options.Far). The rest are `alma swarm`'s, and that
// asks the Alma of the computer it runs on.
var farPaths = map[string]bool{
	"/api/herdr/swarm":      true,
	"/api/herdr/swarm/post": true,
	"/api/herdr/swarm/kill": true,
	"/api/herdr/swarm/end":  true,
}

// far answers a request about a swarm on another computer; false when it is
// this one's.
func (s *Service) far(w http.ResponseWriter, r *http.Request, path string, args *jsonx.Object) bool {
	if s.o.Far == nil || !farPaths[path] || s.knows(args) {
		return false
	}
	status, v, far := s.o.Far(r.Method, path, args)
	if far {
		httpx.JSON(w, r, status, v)
	}
	return far
}

// Register adds the swarm routes under group.
func (s *Service) Register(r *router.Registry, group string) {
	get := func(path string, run func(r *http.Request, q *jsonx.Object) (any, error)) {
		r.Handle(http.MethodGet, path, group, false, func(w http.ResponseWriter, req *http.Request, _ []byte, _ bool) error {
			q := queryOf(req)
			if s.far(w, req, path, q) {
				return nil
			}
			v, err := run(req, q)
			send(w, req, v, err)
			return nil
		})
	}
	post := func(path string, run func(b *jsonx.Object) (any, error)) {
		r.Handle(http.MethodPost, path, group, true, func(w http.ResponseWriter, req *http.Request, body []byte, over bool) error {
			b, err := bodyOf(req, body, over)
			if err != nil {
				send(w, req, nil, err)
				return nil
			}
			if s.far(w, req, path, b) {
				return nil
			}
			v, err := run(b)
			send(w, req, v, err)
			return nil
		})
	}
	get("/api/herdr/swarms", func(*http.Request, *jsonx.Object) (any, error) { return s.List(), nil })
	get("/api/herdr/swarm", func(_ *http.Request, q *jsonx.Object) (any, error) { return s.Snapshot(q), nil })
	get("/api/herdr/swarm/read", func(_ *http.Request, q *jsonx.Object) (any, error) { return s.Read(q) })
	get("/api/herdr/swarm/status", func(_ *http.Request, q *jsonx.Object) (any, error) { return s.Status(q) })
	get("/api/herdr/swarm/wait", func(r *http.Request, q *jsonx.Object) (any, error) { return s.Wait(r.Context(), q) })
	post("/api/herdr/swarm/add", func(b *jsonx.Object) (any, error) { return s.Add(b) })
	post("/api/herdr/swarm/post", func(b *jsonx.Object) (any, error) { return s.PostText(b) })
	post("/api/herdr/swarm/kill", func(b *jsonx.Object) (any, error) { return s.Kill(b) })
	post("/api/herdr/swarm/model", func(b *jsonx.Object) (any, error) { return s.Model(b) })
	post("/api/herdr/swarm/title", func(b *jsonx.Object) (any, error) { return s.Title(b) })
	post("/api/herdr/swarm/plan", func(b *jsonx.Object) (any, error) { return s.Plan(b) })
	post("/api/herdr/swarm/channel", func(b *jsonx.Object) (any, error) { return s.ChannelOp(b) })
	post("/api/herdr/swarm/end", func(b *jsonx.Object) (any, error) { return s.End(b) })
}

// queryOf is req.query (Express 5's simple parser): one value a string,
// a repeated key an array.
func queryOf(r *http.Request) *jsonx.Object {
	o := jsonx.NewObject()
	vals, _ := url.ParseQuery(r.URL.RawQuery)
	for _, k := range orderedKeys(r.URL.RawQuery) {
		vs := vals[k]
		if len(vs) == 1 {
			o.Set(k, vs[0])
		} else if len(vs) > 1 {
			o.Set(k, stringsAny(vs))
		}
	}
	return o
}

// orderedKeys is the query's keys in the order they first appear.
func orderedKeys(raw string) []string {
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == '&' }) {
		k, _, _ := strings.Cut(part, "=")
		if d, err := url.QueryUnescape(k); err == nil {
			k = d
		}
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

// bodyOf is express.json() and body(req): the request's JSON object, {}
// for none or a non-object.
func bodyOf(r *http.Request, body []byte, over bool) (*jsonx.Object, error) {
	if over {
		return nil, &Error{413, "too_large", "request entity too large"}
	}
	if b, ok := httpx.JSONBody(r, body, over); ok {
		return b, nil
	}
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if len(body) > 0 && strings.HasPrefix(strings.TrimSpace(ct), "application/json") {
		if _, err := jsonx.Parse(body); err != nil {
			return nil, &Error{400, "bad_json", err.Error()}
		}
	}
	return jsonx.NewObject(), nil
}

// send is routes.ts' send: the answer, or the error as {error:{code,message}}.
func send(w http.ResponseWriter, r *http.Request, v any, err error) {
	if err == nil {
		httpx.JSON(w, r, http.StatusOK, v)
		return
	}
	status, code := http.StatusInternalServerError, "internal"
	var se *Error
	var re *RPCError
	switch {
	case errors.As(err, &se):
		status, code = se.Status, se.Code
	case errors.As(err, &re):
		status, code = http.StatusBadRequest, re.Code
		if re.Code == "herdr_unavailable" {
			status = http.StatusBadGateway
		}
	default:
		log.Printf("[swarm] %v", err)
	}
	e := jsonx.NewObject()
	e.Set("code", code)
	e.Set("message", err.Error())
	out := jsonx.NewObject()
	out.Set("error", e)
	httpx.JSON(w, r, status, out)
}
