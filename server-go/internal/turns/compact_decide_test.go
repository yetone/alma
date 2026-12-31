package turns

import (
	"compress/gzip"
	"io"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// testdata/compact_decide_fixture.json.gz is Node's
// decideTurnStartCompactionInNode (electron/turn-compact-decide.ts) on the
// scenarios of testdata/compact_decide_fixture.gen.ts: Go must give the
// same decision, byte for byte as JSON.stringify writes it.
func TestCompactDecideMatchesNode(t *testing.T) {
	f, err := os.Open("testdata/compact_decide_fixture.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(gz)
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
