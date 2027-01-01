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

func TestCompactDecideSkipsOutsideNotices(t *testing.T) {
	bigHistory := strings.Repeat("日志记录检查上下文压缩", 170_000)
	parseObj := func(raw string) *jsonx.Object {
		t.Helper()
		v, err := jsonx.Parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		return v.(*jsonx.Object)
	}
	makeInput := func(rowsJSON, extra string) *jsonx.Object {
		return parseObj(`{
			"threadId": "th-outside-notice",
			"rows": ` + rowsJSON + `,
			"messages": [
				{"id": "u1", "role": "user", "parts": [{"type": "text", "text": "` + bigHistory + `"}]},
				{"id": "a1", "role": "assistant", "parts": [{"type": "text", "text": "ok"}]},
				{"id": "pn-1", "role": "assistant", "parts": [{"type": "text", "text": "background notice"}]},
				{"id": "u2", "role": "user", "parts": [{"type": "text", "text": "continue"}]}
			],
			"systemPrompt": "You are helpful.",
			"toolDefinitionTokens": 5000,
			"fixedOverheadTokens": 5010,
			"contextWindow": 1000000,
			"threshold": 80,
			"configuredKeepRecentMessages": 2,
			"wireRatio": 1` + extra + `
		}`)
	}

	// Case 1: outside notice after measured assistant reply keeps the real usage anchor
	// and counts both the notice and new user message as appended.
	d, err := DecideTurnStartCompaction(makeInput(`[
		{"id":"r-u1","uiId":"u1","role":"user","metadata":{}},
		{"id":"r-a1","uiId":"a1","role":"assistant","metadata":{"usage":{"inputTokens":110000,"outputTokens":600}}},
		{"id":"r-pn1","uiId":"pn-1","role":"assistant","metadata":{"isOutsideNotice":true}},
		{"id":"r-u2","uiId":"u2","role":"user","metadata":{}}
	]`, `,"thrash":null`))
	if err != nil {
		t.Fatal(err)
	}
	if d.ShouldCompact {
		t.Fatalf("case 1: expected ShouldCompact=false, logs=%+v", d.Logs)
	}
	if len(d.Logs) == 0 || !strings.Contains(d.Logs[len(d.Logs)-1].text, "measured 110600 from a1 + 2 appended message(s)") {
		t.Fatalf("case 1: expected anchor on a1 with 2 appended messages, logs=%+v", d.Logs)
	}

	// Case 2: outside notice after a compaction indicator still skips as post-summary.
	d, err = DecideTurnStartCompaction(parseObj(`{
		"threadId": "th-outside-summary",
		"rows": [
			{"id":"ind-1","uiId":"ind-1","role":"assistant","metadata":{"isCompactionIndicator":true}},
			{"id":"r-pn1","uiId":"pn-1","role":"assistant","metadata":{"isOutsideNotice":true}},
			{"id":"r-u2","uiId":"u2","role":"user","metadata":{}}
		],
		"messages": [
			{"id": "pn-1", "role": "assistant", "parts": [{"type": "text", "text": "background notice"}]},
			{"id": "u2", "role": "user", "parts": [{"type": "text", "text": "continue"}]}
		],
		"systemPrompt": "You are helpful.",
		"toolDefinitionTokens": 1000,
		"fixedOverheadTokens": 1010,
		"contextWindow": 100000,
		"threshold": 80,
		"configuredKeepRecentMessages": 2,
		"wireRatio": 1,
		"thrash": null
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if d.ShouldCompact {
		t.Fatalf("case 2: expected ShouldCompact=false, logs=%+v", d.Logs)
	}
	if len(d.Logs) == 0 || !strings.Contains(d.Logs[0].text, "last assistant message is already a compaction summary") {
		t.Fatalf("case 2: expected post-summary skip log, logs=%+v", d.Logs)
	}

	// Case 3: suspended anti-thrash state stays suspended across a trailing outside notice.
	d, err = DecideTurnStartCompaction(parseObj(`{
		"threadId": "th-outside-thrash",
		"rows": [
			{"id":"r-u1","uiId":"u1","role":"user","metadata":{}},
			{"id":"r-a1","uiId":"a1","role":"assistant","metadata":{"usage":{"inputTokens":180000,"outputTokens":0}}},
			{"id":"r-pn1","uiId":"pn-1","role":"assistant","metadata":{"isOutsideNotice":true}},
			{"id":"r-u2","uiId":"u2","role":"user","metadata":{}}
		],
		"messages": [
			{"id": "u1", "role": "user", "parts": [{"type": "text", "text": "hello"}]},
			{"id": "a1", "role": "assistant", "parts": [{"type": "text", "text": "ok"}]},
			{"id": "pn-1", "role": "assistant", "parts": [{"type": "text", "text": "background notice"}]},
			{"id": "u2", "role": "user", "parts": [{"type": "text", "text": "continue"}]}
		],
		"systemPrompt": "You are helpful.",
		"toolDefinitionTokens": 1000,
		"fixedOverheadTokens": 1010,
		"contextWindow": 200000,
		"threshold": 80,
		"configuredKeepRecentMessages": 2,
		"wireRatio": 1,
		"thrash": "suspended",
		"thrashSuspendedAtTokens": 180000
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if d.ShouldCompact || d.Thrash != "keep" {
		t.Fatalf("case 3: expected ShouldCompact=false Thrash=keep, got %v %q logs=%+v", d.ShouldCompact, d.Thrash, d.Logs)
	}

	// Case 4: an ordinary unmeasured assistant row still terminates the scan (heuristic fallback).
	d, err = DecideTurnStartCompaction(makeInput(`[
		{"id":"r-u1","uiId":"u1","role":"user","metadata":{}},
		{"id":"r-a1","uiId":"a1","role":"assistant","metadata":{"usage":{"inputTokens":110000,"outputTokens":600}}},
		{"id":"r-pn1","uiId":"pn-1","role":"assistant","metadata":{}},
		{"id":"r-u2","uiId":"u2","role":"user","metadata":{}}
	]`, `,"thrash":null`))
	if err != nil {
		t.Fatal(err)
	}
	if !d.ShouldCompact {
		t.Fatalf("case 4: expected ShouldCompact=true on unmeasured ordinary assistant, logs=%+v", d.Logs)
	}
}
