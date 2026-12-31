package turnprompt

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

func TestGuideGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/guide-golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		ToolSearch    bool   `json:"toolSearch"`
		ACP           bool   `json:"acp"`
		Artifacts     bool   `json:"artifacts"`
		WorkspacePath string `json:"workspacePath"`
		Length        int    `json:"length"`
		Sha256        string `json:"sha256"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) != 5 {
		t.Fatal(err, len(cases))
	}
	for _, c := range cases {
		p := Guidance(c.ToolSearch, c.ACP, c.Artifacts, c.WorkspacePath)
		sum := sha256.Sum256([]byte(p))
		if n := len(utf16.Encode([]rune(p))); n != c.Length || hex.EncodeToString(sum[:]) != c.Sha256 {
			t.Errorf("%+v: length %d sha %x", c, n, sum)
		}
	}
}

func TestGuideBridge(t *testing.T) {
	var gotZone string
	var gotNow time.Time
	g := &Guide{Clues: func(_ *http.Request, zone string, now time.Time) (string, bool) {
		gotZone, gotNow = zone, now
		if zone == "Mars/Base" {
			return "", false
		}
		return "\n\nCLUES", true
	}}
	post := func(body string) string {
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest(http.MethodPost, GuidePath, strings.NewReader(body)))
		return strings.TrimSpace(w.Body.String())
	}
	if got := post(`{"nowMs":1795000000000,"timeZone":"Asia/Tokyo","toolSearch":true}`); got != `{"result":{"clues":"\n\nCLUES","prompt":"`+strings.ReplaceAll(toolSearchText, "\n", `\n`)+`"}}` {
		t.Fatal(got)
	}
	if gotZone != "Asia/Tokyo" || gotNow.UnixMilli() != 1795000000000 {
		t.Fatal(gotZone, gotNow)
	}
	for _, body := range []string{`{"nowMs":1.5,"timeZone":"UTC"}`, `{"nowMs":1,"timeZone":"Mars/Base"}`} {
		if got := post(body); got != `{"fallback":"turnguide: node"}` {
			t.Fatal(body, got)
		}
	}
	// Isolated blind-review turns skip time-clue lookup even when clues exist (or Clues is nil).
	calledClues := false
	g.Clues = func(_ *http.Request, _ string, _ time.Time) (string, bool) {
		calledClues = true
		return "\n\nSECRET CLUES", true
	}
	if got := post(`{"nowMs":1795000000000,"timeZone":"Asia/Tokyo","toolSearch":true,"isolated":true}`); got != `{"result":{"clues":"","prompt":"`+strings.ReplaceAll(toolSearchText, "\n", `\n`)+`"}}` {
		t.Fatalf("isolated guide: %s", got)
	}
	if calledClues {
		t.Fatal("isolated guide should not call Clues")
	}
	g.Clues = nil
	if got := post(`{"nowMs":1}`); got != `{"fallback":"turnguide: node"}` {
		t.Fatal(got)
	}
	t.Setenv("ALMA_NODE_TURN_GUIDE", "")
	if got := GuideChildEnv([]string{"A=1", GuideEnv + "=old"}, "u"); strings.Join(got, " ") != "A=1 "+GuideEnv+"=u" {
		t.Fatalf("%v", got)
	}
	t.Setenv("ALMA_NODE_TURN_GUIDE", "1")
	if got := GuideChildEnv([]string{GuideEnv + "=old"}, "u"); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}

func TestGuidancePixBrand(t *testing.T) {
	t.Setenv("ALMA_GROK_BOT_MODE", "")
	def := Guidance(false, true, false, "")
	if !strings.Contains(def, "## Alma Workspace & Live Preview") {
		t.Fatalf("default guidance missing Alma header: %q", def)
	}
	t.Setenv("ALMA_GROK_BOT_MODE", "1")
	got := Guidance(false, true, false, "")
	for _, want := range []string{"## Pix Workspace & Live Preview", "a Pix workspace", "Pix's Artifact Sidebar"} {
		if !strings.Contains(got, want) {
			t.Fatalf("pix guidance missing %q: %q", want, got)
		}
	}
	if strings.Contains(got, "Alma") {
		t.Fatalf("pix guidance still contains Alma: %q", got)
	}
}
