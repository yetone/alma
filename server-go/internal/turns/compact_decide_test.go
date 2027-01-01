package turns

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// testdata/compact_decide_fixture.json is Node's
// decideTurnStartCompactionInNode (electron/turn-compact-decide.ts) on the
// scenarios of testdata/compact_decide_fixture.gen.ts: Go must give the
// same decision, byte for byte as JSON.stringify writes it.
func TestCompactDecideMatchesNode(t *testing.T) {
	raw, err := os.ReadFile("testdata/compact_decide_fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	fx, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	cases := fx.([]any)
	if len(cases) < 20 {
		t.Fatalf("%d scenarios", len(cases))
	}
	for _, cv := range cases {
		sc := cv.(*jsonx.Object)
		t.Run(jsonx.ToString(sc.Val("name")), func(t *testing.T) {
			in, _ := jsonx.AsObject(sc.Val("input"))
			d, err := DecideTurnStartCompaction(in)
			if err != nil {
				t.Fatalf("fallback: %v", err)
			}
			got, err := jsjson.Marshal(d.object())
			if err != nil {
				t.Fatal(err)
			}
			if want := jsonx.ToString(sc.Val("output")); string(got) != want {
				t.Errorf("decision\n got %s\nwant %s", got, want)
			}
		})
	}
}

// A value the decision would read differently in Go falls back to Node.
func TestCompactDecideFallsBack(t *testing.T) {
	body := func(rows, extra string) string {
		return `{"threadId":"t","rows":` + rows + `,"messages":[{"id":"u","role":"user","parts":[{"type":"text","text":"hi"}]}],` +
			`"systemPrompt":"s","toolDefinitionTokens":0,"fixedOverheadTokens":0,"contextWindow":1000,"threshold":80,` +
			`"configuredKeepRecentMessages":4,"wireRatio":1` + extra + `}`
	}
	ok := body(`[{"id":"r","uiId":"a","role":"assistant","metadata":{"usage":{"inputTokens":5}}}]`, `,"thrash":null`)
	for name, b := range map[string]string{
		"string input tokens":  body(`[{"id":"r","uiId":"a","role":"assistant","metadata":{"usage":{"inputTokens":"5"}}}]`, `,"thrash":null`),
		"string output tokens": body(`[{"id":"r","uiId":"a","role":"assistant","metadata":{"usage":{"inputTokens":5,"outputTokens":"1"}}}]`, `,"thrash":null`),
		"no metadata":          body(`[{"id":"r","uiId":"a","role":"assistant"}]`, `,"thrash":null`),
		"unknown thrash":       body(`[]`, `,"thrash":"other"`),
		"no window":            strings.Replace(ok, `"contextWindow":1000`, `"contextWindow":0`, 1),
		"string threshold":     strings.Replace(ok, `"threshold":80`, `"threshold":"80"`, 1),
		"message not object":   strings.Replace(ok, `"messages":[`, `"messages":[null,`, 1),
	} {
		v, err := jsonx.Parse([]byte(b))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		in, _ := jsonx.AsObject(v)
		if _, err := DecideTurnStartCompaction(in); err == nil {
			t.Errorf("%s: decided in Go", name)
		}
	}
	rec := httptest.NewRecorder()
	ServeCompactDecide(rec, httptest.NewRequest("POST", CompactDecidePath, strings.NewReader(ok)))
	if got := rec.Body.String(); !strings.HasPrefix(got, `{"result":{"shouldCompact":false,"wireRatio":`) {
		t.Errorf("served %s", got)
	}
	rec = httptest.NewRecorder()
	ServeCompactDecide(rec, httptest.NewRequest("POST", CompactDecidePath, strings.NewReader(strings.Replace(ok, `"threshold":80`, `"threshold":"80"`, 1))))
	if got := rec.Body.String(); !strings.HasPrefix(got, `{"fallback":`) {
		t.Errorf("served %s", got)
	}
}

func TestCompactDecideChildEnv(t *testing.T) {
	has := func(env []string) bool {
		for _, kv := range env {
			if strings.HasPrefix(kv, CompactDecideEnv+"=") {
				return true
			}
		}
		return false
	}
	if !has(CompactDecideChildEnv([]string{CompactDecideEnv + "=stale"}, "http://x")) {
		t.Fatal("no url")
	}
	t.Setenv("ALMA_NODE_COMPACT_DECIDE", "1")
	if has(CompactDecideChildEnv([]string{CompactDecideEnv + "=stale"}, "http://x")) {
		t.Fatal("kill switch kept the url")
	}
	t.Setenv("ALMA_NODE_COMPACT_DECIDE", "")
	t.Setenv("ALMA_NODE_COMPACT", "1")
	if has(CompactDecideChildEnv(nil, "http://x")) {
		t.Fatal("ALMA_NODE_COMPACT kept the url")
	}
}

func TestCompactDecidePrefersContextTokens(t *testing.T) {
	decide := func(usage, extra string, appendText string) *CompactDecision {
		t.Helper()
		body := `{"threadId":"t-acp","rows":[` +
			`{"id":"t-acp--u1","uiId":"u1","role":"user","metadata":{}},` +
			`{"id":"t-acp--a1","uiId":"a1","role":"assistant","metadata":{"usage":` + usage + `}},` +
			`{"id":"t-acp--u2","uiId":"u2","role":"user","metadata":{}}` +
			`],"messages":[` +
			`{"id":"u1","role":"user","parts":[{"type":"text","text":"q"}]},` +
			`{"id":"a1","role":"assistant","parts":[{"type":"text","text":"a"}]},` +
			`{"id":"u2","role":"user","parts":[{"type":"text","text":"` + appendText + `"}]}` +
			`],"systemPrompt":"s","toolDefinitionTokens":0,"fixedOverheadTokens":0,` +
			`"contextWindow":100000,"threshold":65,"configuredKeepRecentMessages":1,` +
			`"wireRatio":1,"thrash":"verify"` + extra + `}`
		v, err := jsonx.Parse([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		in, _ := jsonx.AsObject(v)
		d, err := DecideTurnStartCompaction(in)
		if err != nil {
			t.Fatalf("unexpected fallback: %v", err)
		}
		return d
	}

	// Measured contextTokens=60000 clears anti-thrash instead of adding outputTokens=8000 (68000 -> suspended).
	clear := decide(`{"inputTokens":60000,"cachedInputTokens":55000,"outputTokens":8000,"contextTokens":60000}`, ``, `hi`)
	if clear.ShouldCompact || clear.Thrash != "delete" {
		t.Fatalf("contextTokens=60000: got shouldCompact=%v thrash=%q, want false/delete", clear.ShouldCompact, clear.Thrash)
	}
	if !strings.Contains(strings.Join(logTexts(clear.Logs), "\n"), "measured 60000 ") {
		t.Fatalf("expected measured 60000 in logs: %+v", clear.Logs)
	}

	// Image delta is applied once on top of contextTokens (70000 - 7000 = 63000, not 68000 - 7000 = 61000).
	withDelta := decide(`{"inputTokens":60000,"cachedInputTokens":55000,"outputTokens":8000,"contextTokens":70000}`, `,"excludedImageTokenDelta":-7000`, `hi`)
	if withDelta.ShouldCompact || withDelta.Thrash != "delete" {
		t.Fatalf("contextTokens=70000 delta=-7000: got shouldCompact=%v thrash=%q, want false/delete", withDelta.ShouldCompact, withDelta.Thrash)
	}
	if !strings.Contains(strings.Join(logTexts(withDelta.Logs), "\n"), "measured 63000 ") {
		t.Fatalf("expected measured 63000 in logs: %+v", withDelta.Logs)
	}

	// Missing or invalid contextTokens falls back to input + output (68000 -> suspended).
	for name, u := range map[string]string{
		"missing":  `{"inputTokens":60000,"cachedInputTokens":55000,"outputTokens":8000}`,
		"zero":     `{"inputTokens":60000,"cachedInputTokens":55000,"outputTokens":8000,"contextTokens":0}`,
		"neg":      `{"inputTokens":60000,"cachedInputTokens":55000,"outputTokens":8000,"contextTokens":-1}`,
		"string":   `{"inputTokens":60000,"cachedInputTokens":55000,"outputTokens":8000,"contextTokens":"60000"}`,
		"overflow": `{"inputTokens":60000,"cachedInputTokens":55000,"outputTokens":8000,"contextTokens":1e999}`,
	} {
		fb := decide(u, ``, `hi`)
		if fb.ShouldCompact || fb.Thrash != "suspended" || fb.ThrashSuspendedAtTokens != 68000 {
			t.Fatalf("%s: got shouldCompact=%v thrash=%q suspendedAt=%v, want false/suspended/68000",
				name, fb.ShouldCompact, fb.Thrash, fb.ThrashSuspendedAtTokens)
		}
	}

	// Large append on top of measured contextTokens=60000 still triggers compaction.
	large := decide(`{"inputTokens":60000,"cachedInputTokens":55000,"outputTokens":8000,"contextTokens":60000}`, ``, strings.Repeat("x", 40000))
	if !large.ShouldCompact || large.Thrash != "delete" {
		t.Fatalf("large append: got shouldCompact=%v thrash=%q, want true/delete", large.ShouldCompact, large.Thrash)
	}
}

func logTexts(logs []decideLog) []string {
	out := make([]string, len(logs))
	for i, l := range logs {
		out[i] = l.text
	}
	return out
}
