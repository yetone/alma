package app

import (
	"path/filepath"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// TestTsLooksLikeFilePathDomain: inline code naming a site is no file
// reference by shape (Discord: sukkk), a file name still is.
func TestTsLooksLikeFilePathDomain(t *testing.T) {
	for _, c := range []struct {
		in   string
		want bool
	}{
		{"course.educg.net", false},
		{"www.example.com", false},
		{"alma.now", false},
		{"example.com:8080", false},
		{"github.com/yetone/alma", false},
		{"src/app/main.go", true},
		{"README.md", true},
		{"setup.py", true},
		{"foo.config.js", true},
		{"lib/net/conn.rs:12", true},
		{"Makefile.in", true},
		{"logo.cc", true},
		{"docs/site.net/index.html", true},
	} {
		if got := tsLooksLikeFilePath(c.in); got != c.want {
			t.Errorf("tsLooksLikeFilePath(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

// TestTsCodeLinkDottedName: a dotted name in inline code (a setting, a
// method) is no file link by shape, its click said it was not in the
// workspace (#463); a file of a known type is one before it is written,
// and any file that is there, in the tree or on the disk, still is.
func TestTsCodeLinkDottedName(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	ws := t.TempDir()
	leadLinksWrite(t, filepath.Join(ws, "server.log"))
	a := New()
	s := a.artS()
	s.wsPath, s.wsID = ws, "ws1"
	s.files.tree = []*api.ArtFileNode{{Name: "theme.debug", Path: "conf/theme.debug", Type: "file"}}
	var st msgUIState
	a.tsMdOptions(paletteLight, &st)
	for code, want := range map[string]bool{
		"csharpAutoBrackets.debug": false,
		"editor.fontSize":          false,
		"console.log":              false,
		"process.env":              false,
		"android.util.Log":         false,
		"theme.debug":              true, // in the tree
		"server.log":               true, // on the disk, not in the tree
		"server.log:12":            true,
		"plan.md":                  true, // not written yet
		"main.go:42":               true,
		"src/theme.dark":           true, // a folder says it is a path
		`src\theme.dark`:           true,
	} {
		if dest, _ := st.prose.CodeLink(code); (dest != "") != want {
			t.Errorf("CodeLink(%q) = %q, want a link: %v", code, dest, want)
		}
	}
}

// TestTsResolveFileRefIndex: the tree index answers as the walk it
// replaced did (Discord: Sloan), exact, unique suffix, folded and
// ambiguous alike.
func TestTsResolveFileRefIndex(t *testing.T) {
	f := func(p string) *api.ArtFileNode { return &api.ArtFileNode{Name: p, Path: p, Type: "file"} }
	tree := []*api.ArtFileNode{
		{Name: "src", Path: "src", Type: "directory", Children: []*api.ArtFileNode{
			f("src/main.go"), f("src/util/Util.java"), f("src/a/x.ts"), f(`src\win\Name.cs`),
		}},
		{Name: "lib", Path: "lib", Type: "directory", Children: []*api.ArtFileNode{f("lib/a/x.ts")}},
		f("README.md"), f("Café.txt"),
	}
	for in, want := range map[string]string{
		"src/main.go":    "src/main.go",
		"main.go":        "src/main.go",
		"util/Util.java": "src/util/Util.java",
		"util/util.JAVA": "src/util/Util.java",
		"x.ts":           "", // two of them
		"a/x.ts":         "",
		"lib/a/x.ts":     "lib/a/x.ts",
		"README.md":      "README.md",
		"Name.cs":        "src/win/Name.cs",
		"nope.go":        "",
		"ain.go":         "", // not at a "/"
		"src/main.go:12": "src/main.go",
		"./src/main.go":  "src/main.go",
	} {
		if got := tsResolveFileRef(in, tree, "/ws"); got != want {
			t.Errorf("tsResolveFileRef(%q) = %q, want %q", in, got, want)
		}
	}
}
