package turns

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/toolapproval"
)

func TestRunScriptCodePreview(t *testing.T) {
	short := strings.Repeat("a", 4000)
	if p, ok := runScriptCodePreview(short); !ok || p != short {
		t.Fatalf("4000 units: %q %v", p, ok)
	}
	long := strings.Repeat("a", 3999) + "€x"
	if p, ok := runScriptCodePreview(long); !ok || p != strings.Repeat("a", 3999)+"€\n…(truncated)" {
		t.Fatalf("cut after €: %q %v", p, ok)
	}
	// 😀 is two UTF-16 units: the cut at 4000 falls between them.
	split := strings.Repeat("a", 3999) + "😀x"
	if _, ok := runScriptCodePreview(split); ok {
		t.Fatal("a split surrogate pair must go to Node")
	}
	whole := strings.Repeat("a", 3998) + "😀x"
	if p, ok := runScriptCodePreview(whole); !ok || p != strings.Repeat("a", 3998)+"😀\n…(truncated)" {
		t.Fatalf("pair kept whole: %q %v", p, ok)
	}
}

func TestRunScriptDenialMessage(t *testing.T) {
	why, empty := "too risky", ""
	for _, c := range []struct {
		d    toolapproval.Decision
		want string
	}{
		{toolapproval.Decision{Reason: "aborted"}, "[run_script] Generation was stopped while waiting for approval."},
		{toolapproval.Decision{Reason: "timeout"}, "[run_script] Approval timed out with no response. Denied automatically."},
		{toolapproval.Decision{Reason: "rejected", DenyReason: &why}, "[run_script] Denied by user: too risky"},
		{toolapproval.Decision{Reason: "rejected", DenyReason: &empty}, "[run_script] Denied by user."},
		{toolapproval.Decision{Reason: "no-window"}, "[run_script] Denied by user."},
	} {
		if got := runScriptDenialMessage(c.d); got != c.want {
			t.Errorf("%+v: %q, want %q", c.d, got, c.want)
		}
	}
}

func TestRunScriptReadInput(t *testing.T) {
	in := jsjson.Obj("description", "d", "code", "x")
	r, ok := runScriptReadInput(in)
	if !ok || r.code != "x" || r.language != "typescript" || r.timeout != 120000 {
		t.Fatalf("defaults: %+v %v", r, ok)
	}
	r, ok = runScriptReadInput(jsjson.Obj("code", "x", "language", "javascript", "timeout_ms", float64(500)))
	if !ok || r.language != "javascript" || r.timeout != 500 {
		t.Fatalf("given: %+v %v", r, ok)
	}
	if _, ok := runScriptReadInput(jsjson.Obj("code", float64(1))); ok {
		t.Fatal("a non-string code must go to Node")
	}
}

func TestRunScriptHardCap(t *testing.T) {
	dir := t.TempDir()
	c := &resultCleaner{tool: "run_script", dir: dir, spill: true}
	if got := string(runScriptHardCap(c, "ok", "stdout")); got != `"ok"` {
		t.Fatalf("short: %s", got)
	}
	big := strings.Repeat("a", runScriptHardCapMax) + "tail"
	v, err := jsjson.Decode(runScriptHardCap(c, big, "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	s := v.(string)
	head, rest, _ := strings.Cut(s, "\n...[run_script stdout hard-capped: 256004 chars; full output saved to ")
	if head != strings.Repeat("a", runScriptHardCapMax) || !strings.HasSuffix(rest, " — read it with Read offset/limit or grep]") {
		t.Fatalf("capped: …%q", s[len(s)-200:])
	}
	path := strings.TrimSuffix(rest, " — read it with Read offset/limit or grep]")
	if filepath.Dir(path) != dir || !strings.HasPrefix(filepath.Base(path), "run_script-stdout-") {
		t.Fatalf("spill path %q", path)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != big {
		t.Fatalf("spilled content: %v", err)
	}

	foldBig := "\u212a" + strings.Repeat("a", runScriptHardCapMax) + "tail"
	if foldRaw := runScriptHardCap(c, foldBig, "stdout"); !c.spillRedactFallback || string(foldRaw) != string(jsjson.MustMarshal(foldBig)) {
		t.Fatalf("expected un-capped fallback JSON on asciiFold: fb=%v", c.spillRedactFallback)
	}

	// No overflow store: no pointer.
	off := &resultCleaner{tool: "run_script"}
	v, _ = jsjson.Decode(runScriptHardCap(off, big, "stderr"))
	if !strings.HasSuffix(v.(string), "\n...[run_script stderr hard-capped: 256004 chars]") {
		t.Fatal("no pointer expected")
	}

	// The cut splits 😀: JS keeps its high surrogate, which only JSON can carry.
	split := strings.Repeat("a", runScriptHardCapMax-1) + "😀b"
	raw := runScriptHardCap(off, split, "stdout")
	want := `\ud83d` + "\\n...[run_script stdout hard-capped: 256002 chars]\""
	if !strings.HasSuffix(string(raw), want) || !hasSurrogateEscape(raw) {
		t.Fatalf("split: …%s", raw[len(raw)-80:])
	}
}

func TestHasSurrogateEscape(t *testing.T) {
	for s, want := range map[string]bool{`"\ud83d"`: true, `"\uDFFF"`: true, `"é"`: false, `"😀"`: false, `""`: false} {
		if got := hasSurrogateEscape([]byte(s)); got != want {
			t.Errorf("%s: %v", s, got)
		}
	}
}

func TestRunScriptCleanProfile(t *testing.T) {
	c := &resultCleaner{tool: "run_script"}
	out := c.clean(jsjson.Obj("success", true, "stdout", strings.Repeat("x\n", 500)), "compact")
	if c.fallback {
		t.Fatal("run_script has a Go profile now")
	}
	if _, ok := out.(*jsjson.Object); !ok {
		t.Fatalf("clean: %T", out)
	}
}
