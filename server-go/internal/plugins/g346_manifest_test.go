package plugins

import (
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// G346: a manifest's author email and url and its homepage are checked as
// zod 4 does, so a plugin that gives them (half the official ones) no
// longer leaves the boot's plugin set unknown. Verdicts are zod 4.3.6's.
func TestG346ManifestEmailURL(t *testing.T) {
	for _, c := range []struct {
		s  string
		ok bool
	}{
		{"a@example.invalid", true}, {".a@example.com", false}, {"a..b@example.com", false},
		{"a.@example.com", false}, {"o'k+x@sub.example.co", true}, {"a@b.c", false},
		{"a@-b.com", false}, {"a@b-.com", true}, {"A_B@X.ORG", true}, {"a@b.com ", false},
		{" a@b.com", false}, {"é@b.com", false}, {"a@b.c0m", false}, {"a@b..com", false},
		{"a-@b.com", true},
	} {
		v, vd := zEmail(c.s)
		if (vd == valid) != c.ok || (c.ok && v != c.s) || (!c.ok && vd != invalid) {
			t.Fatalf("email %q: %v %v", c.s, v, vd)
		}
	}
	// zod true → Go valid with the trimmed value, or unsure; zod false →
	// never valid.
	for _, c := range []struct {
		s, out string // out "" : zod fails
		sure   bool
	}{
		{"https://github.com/x/y", "https://github.com/x/y", true},
		{" https://example.com ", "https://example.com", true},
		{"HTTP://Example.com:8080/a?b#c", "HTTP://Example.com:8080/a?b#c", true},
		{"http://localhost", "http://localhost", true},
		{"http://a.b:65535", "http://a.b:65535", true},
		{"https://a-.com", "https://a-.com", true},
		{"https://-a.com/", "https://-a.com/", true},
		{"https://a.b:00080/", "https://a.b:00080/", true},
		{"https://a.com/\\x", "https://a.com/\\x", true},
		{"http://a.b:65536", "", false},
		{"https://x.0x", "", false},
		{"https://999.1.1.1", "", false},
		{"x", "", false},
		{"https://exa mple.com", "", false},
		{"https://xn--a.com", "", false},
		{"https://a.XN--zz.com/", "", false},
		{"https://a..b", "https://a..b", false},
		{"ftp://x.y", "ftp://x.y", false},
		{"https://a.b/ü", "https://a.b/ü", false},
		{"https://xn--bcher-kva.example", "https://xn--bcher-kva.example", false},
	} {
		v, vd := zURL(c.s)
		switch {
		case c.sure && (vd != valid || v != c.out):
			t.Fatalf("url %q: %v %v", c.s, v, vd)
		case !c.sure && vd != unsure:
			t.Fatalf("url %q: %v %v, want unsure", c.s, v, vd)
		}
	}
	if _, vd := zURL(3.0); vd != invalid {
		t.Fatal("number url")
	}
	// The manifest keeps the trimmed homepage and the email as given; a bad
	// email fails the whole manifest, as safeParse does.
	m, vd := parseManifest([]byte(manifestJSON("ok", "1.0.0", `,"homepage":" https://example.com/p ","author":{"name":"Ann","email":"ann@example.invalid","url":"https://example.com"}`)))
	if vd != valid || m.Val("homepage") != "https://example.com/p" || !strings.Contains(jsonx.MarshalString(m), `"email":"ann@example.invalid"`) {
		t.Fatalf("%v %v", m, vd)
	}
	if _, vd := parseManifest([]byte(manifestJSON("ok", "1.0.0", `,"author":{"name":"Ann","email":"not-an-email"}`))); vd != invalid {
		t.Fatalf("bad email: %v", vd)
	}
	if _, vd := parseManifest([]byte(manifestJSON("ok", "1.0.0", `,"author":"Ann <ann@example.invalid>"`))); vd != valid {
		t.Fatalf("string author: %v", vd)
	}
}

func TestPluginIDRejectsTraversalSegments(t *testing.T) {
	for _, bad := range []string{".", "..", "...", "a/../../evil", "@s/../evil", "/etc/p", "a/", "a//b", "a/./b", "a/..."} {
		if _, vd := zPluginID(bad); vd != invalid {
			t.Errorf("zPluginID(%q) = %v, want invalid", bad, vd)
		}
	}
	for _, good := range []string{"a", "a.b", "@s/p", ".hidden", "@org/my.plugin"} {
		if got, vd := zPluginID(good); vd != valid || got != good {
			t.Errorf("zPluginID(%q) = %q, %v, want valid", good, got, vd)
		}
	}
}
