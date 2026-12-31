package turns

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestEditDiffMatchesNode replays testdata/edit_diff_fixture.json, which its
// .gen.ts makes from electron/tools/editDiff.ts: Go tells the model the same of
// every change and of every old_string that is not in the file.
func TestEditDiffMatchesNode(t *testing.T) {
	raw, err := os.ReadFile("testdata/edit_diff_fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx struct {
		Diffs   []struct{ Name, Before, After, Diff, Tagged string }
		NoMatch []struct{ Name, File, Old, Message string }
	}
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}
	if len(fx.Diffs) < 80 || len(fx.NoMatch) < 50 {
		t.Fatalf("%d diffs, %d misses", len(fx.Diffs), len(fx.NoMatch))
	}
	tag := func(line string, n int) (string, bool) {
		h, ok := hashLine(n, line)
		return strconv.Itoa(n) + "#" + h, ok
	}
	for _, c := range fx.Diffs {
		if got, ok := editDiff(c.Before, c.After, nil); !ok || got != c.Diff {
			t.Errorf("%s: %v\n got %s\nwant %s", c.Name, ok, got, c.Diff)
		}
		if got, ok := editDiff(c.Before, c.After, tag); !ok || got != c.Tagged {
			t.Errorf("%s, tagged: %v\n got %s\nwant %s", c.Name, ok, got, c.Tagged)
		}
	}
	for _, c := range fx.NoMatch {
		file := strings.Replace(c.File, "FAKE_KEY", "sk-ant-api03-"+strings.Repeat("Ab1", 30), 1) // the generator's fakeKey
		if got, ok := editNoMatchMessage("src/x.go", file, c.Old); !ok || got != c.Message {
			t.Errorf("%s: %v\n got %s\nwant %s", c.Name, ok, got, c.Message)
		}
	}
}
