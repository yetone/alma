//go:build darwin

package text

import (
	"testing"
	"time"
)

// A family macOS could download, but doesn't have, is one the system lacks:
// asking for it neither puts up the system's download dialog nor waits for
// its answer. In a font stack it is passed over.
func TestDownloadableFamilyIsNotWaitedFor(t *testing.T) {
	s := tsSystem(t)
	e, ok := s.engine().(*coreText)
	if !ok {
		t.Skip("no Core Text")
	}
	const family = "Hiragino Sans CNS"
	for _, f := range e.systemFamilies()() {
		if f.Name == family {
			t.Skip(family + " is installed here")
		}
	}
	done := make(chan bool, 1)
	go func() {
		desc := namedDesc(family, 500, false)
		if desc != 0 {
			ct.release(desc)
		}
		done <- desc != 0
	}()
	select {
	case found := <-done:
		if found {
			t.Errorf("%s: found, but not installed", family)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("looking for %s still hasn't returned: it waits for the system's download dialog", family)
	}
}

// Every family the system lists is still found by its name, and so are the
// names it lists none of: another case, a hidden one.
func TestInstalledFamiliesAreFound(t *testing.T) {
	s := tsSystem(t)
	e, ok := s.engine().(*coreText)
	if !ok {
		t.Skip("no Core Text")
	}
	names := []string{"helvetica neue", "PingFang TC", ".SF NS"}
	for _, f := range e.systemFamilies()() {
		names = append(names, f.Name)
	}
	for _, name := range names {
		desc := namedDesc(name, 400, false)
		if desc == 0 {
			t.Errorf("%s: not found", name)
			continue
		}
		ct.release(desc)
	}
	if desc := namedDesc("No Such Family", 400, false); desc != 0 {
		ct.release(desc)
		t.Error("a family nobody has was found")
	}
}
