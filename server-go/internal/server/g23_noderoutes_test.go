package server

import "testing"

func TestG23NodeRoutesMatch(t *testing.T) {
	m := nodeRoutes()
	if !m.ok {
		t.Fatal("noderoutes.json did not load")
	}
	matches := func(p string) bool {
		segs := splitPath(p)
		for _, f := range m.http {
			if f(segs, p) {
				return true
			}
		}
		return false
	}
	for _, p := range []string{
		"/api/threads/abc",
		"/api/threads/abc/",
		"/API/Threads/abc",
		"/api/workspaces/w1/files/a/b/c.txt", // {*filePath}
		"/api/gallery/cache/x/y.png",         // a mount
		"/api/iab/anything/below",
		"/api/settings",
		"/api/model-presets",
		"/api/model-presets/activate",
	} {
		if !matches(p) {
			t.Errorf("%s: no Node route matched", p)
		}
	}
	for _, p := range []string{"/api/ct-no-such-route/x", "/api/threads/abc/no-such-leaf/deeper"} {
		if matches(p) {
			t.Errorf("%s: matched a Node route", p)
		}
	}
	if !m.wsPath["/ws/threads"] || m.wsPath["/ws/ct-no-such-socket"] {
		t.Errorf("ws paths: %v", m.wsPath)
	}
	pre := false
	for _, p := range m.wsPre {
		pre = pre || p == "/ws/terminal/"
	}
	if !pre {
		t.Errorf("ws prefixes: %v", m.wsPre)
	}
}

func TestG23NodeRoutesUnreadable(t *testing.T) {
	if m := buildNodeRoutes([]NodeRouteRow{{Method: "GET", Path: "/api/x"}, {Method: "ALL", Path: "(?<=a)b", Regexp: true}}); m.ok {
		t.Fatal("a regexp RE2 cannot compile left the table usable")
	}
	if m := buildNodeRoutes([]NodeRouteRow{{Method: "ALL", Path: "^\\/api\\/a$", Regexp: true, Flags: "y"}}); m.ok {
		t.Fatal("a sticky regexp left the table usable")
	}
	if m := buildNodeRoutes(nil); m.ok {
		t.Fatal("an empty table is usable")
	}
}

func TestG23PlainPath(t *testing.T) {
	for p, want := range map[string]bool{
		"/api/a-b_c.d~e/1": true,
		"/api/a%2fb":       false,
		"/api/./a":         false,
		"/api/a/../b":      false,
		"/api//a":          false,
		"/api/a b":         false,
	} {
		if plainPath(p) != want {
			t.Errorf("plainPath(%q) = %v", p, !want)
		}
	}
}
