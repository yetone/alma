package router

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// What goes around a group is given each of its routes, registered before or
// after, with the path parameters its handler reads, and no other group's.
func TestAround(t *testing.T) {
	g := New("-off")
	said := ""
	h := func(name string) Handler {
		return func(_ http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
			said += name + "(" + Param(r, "id") + ")"
			return nil
		}
	}
	g.Handle("GET", "/a/list", "a", false, h("list"))
	g.Around("a", func(rt *Route, next Handler) Handler {
		return func(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
			said += rt.Method + " " + rt.Path + "[" + Param(r, "id") + "] "
			if Param(r, "id") == "stop" {
				return nil
			}
			return next(w, r, body, over)
		}
	})
	g.Around("off", func(*Route, Handler) Handler { t.Fatal("a group that is off"); return nil })
	g.Handle("DELETE", "/a/:id", "a", false, h("delete"))
	g.Handle("GET", "/b/:id", "b", false, h("b"))
	g.Handle("GET", "/off", "off", false, h("off"))
	for _, c := range []struct{ method, uri, want string }{
		{"GET", "/A/list/", "GET /a/list[] list()"},
		{"HEAD", "/a/list", "GET /a/list[] list()"},
		{"DELETE", "/a/hc:box%2F1-a", "DELETE /a/:id[hc:box/1-a] delete(hc:box/1-a)"},
		{"DELETE", "/a/stop", "DELETE /a/:id[stop] "},
		{"GET", "/b/1", "b(1)"},
	} {
		r := httptest.NewRequest(c.method, c.uri, nil)
		said = ""
		rt := g.Lookup(r)
		if rt == nil {
			t.Fatal("no route", c.uri)
		}
		if err := rt.Handler(httptest.NewRecorder(), r, nil, false); err != nil || said != c.want {
			t.Errorf("%s %s: %q %v, want %q", c.method, c.uri, said, err, c.want)
		}
	}
	if g.Lookup(httptest.NewRequest("GET", "/off", nil)) != nil || g.Lookup(httptest.NewRequest("GET", "/none", nil)) != nil {
		t.Fatal("a route there isn't")
	}
}
