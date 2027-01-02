package herdr

import "testing"

// An "@path" being typed: after a space, a bracket or a word of a script
// without spaces; not in a mail address or a package's name@version.
func TestFileQuery(t *testing.T) {
	for _, c := range []struct {
		text, q string
		at      int
		ok      bool
	}{
		{"@", "", 0, true}, {"看看@src/组件", "src/组件", 6, true}, {"(@a.go", "a.go", 1, true}, {"a @b @c-d", "c-d", 5, true},
		{"me@host", "", 0, false}, {"react@19", "", 0, false}, {"@a b", "", 0, false}, {"@a，然后", "", 0, false}, {"no", "", 0, false}, {"git+ssh://git@x", "", 0, false},
	} {
		if q, at, ok := FileQuery(c.text); q != c.q || at != c.at || ok != c.ok {
			t.Errorf("%q: %q %d %v", c.text, q, at, ok)
		}
	}
}
