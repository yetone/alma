package mdline

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestCases(t *testing.T) {
	raw, err := os.ReadFile("../../../shared/lib/plainLine.cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, MD, Line string
		All            bool
	}
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) == 0 {
		t.Fatalf("%d cases, %v", len(cases), err)
	}
	for _, c := range cases {
		of := Opening
		if c.All {
			of = All
		}
		if got := of(c.MD); got != c.Line {
			t.Errorf("%s:\n got %q\nwant %q", c.Name, got, c.Line)
		}
	}
}

// A paragraph without an end is looked at only as far as a line has room.
func TestLong(t *testing.T) {
	got := Opening("**" + strings.Repeat("字*a_ [", 200_000))
	if n := len([]rune(got)); n > most || strings.HasPrefix(got, "**") {
		t.Fatalf("%d characters, %q", n, got[:20])
	}
}
