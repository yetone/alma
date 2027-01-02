package mdline

import (
	"os"
	"testing"
)

// The desktop app's copy is this one.
func TestSameAsTheApps(t *testing.T) {
	for _, f := range []string{"mdline.go", "kept.go"} {
		here, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if there, err := os.ReadFile("../../../desktop-native/internal/mdline/" + f); err != nil || string(here) != string(there) {
			t.Errorf("%s: copy it to desktop-native/internal/mdline (%v)", f, err)
		}
	}
}
