package turns

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai/jsjson"
)

// g256Inputs are electron's g256 fixture inputs (the same generator: no
// credential-shaped literal sits in the repo).
func g256Inputs() []string {
	alnum := func(n, seed int) string {
		const a = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
		var b strings.Builder
		for i := 0; i < n; i++ {
			b.WriteByte(a[(i*7+seed*13)%len(a)])
		}
		return b.String()
	}
	b64 := func(n int) string {
		const a = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
		var b strings.Builder
		for i := 0; i < n; i++ {
			b.WriteByte(a[(i*11)%64])
		}
		return b.String()
	}
	akia := regexp.MustCompile(`[^A-Z0-9]`).ReplaceAllString(strings.ToUpper(alnum(16, 11)), "Q")
	return []string{
		"export GITHUB_TOKEN=ghp_" + alnum(36, 1),
		"pat github_pat_11" + alnum(40, 2) + "_x and more",
		"ANTHROPIC_API_KEY=sk-ant-api03-" + alnum(40, 3),
		"k sk-proj-" + alnum(30, 4) + " / sk-" + alnum(40, 5),
		"slack xoxb-1234567890-" + alnum(12, 6),
		"g AIza" + alnum(35, 7) + " b BSA" + alnum(25, 8),
		"gl glpat-" + alnum(20, 9) + " npm_" + alnum(36, 10) + " AKIA" + akia,
		"jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0." + alnum(20, 12),
		`{"api_key": "abc123def456ghi789jkl", "name": "x"}`,
		"password=hunter2hunter2hunter22\nPASSWD: \"Zz9" + alnum(20, 13) + "\"",
		"token = process.env.SOME_TOKEN_VALUE; secret: YOUR_SECRET_HERE_12345; auth_token: ${SECRET_VALUE_123}",
		"Authorization: Bearer abcdef123456789xyz\nauthorization = token 12345678abcd",
		"img " + b64(260) + "BSA" + alnum(25, 14) + " then BSA" + alnum(25, 15),
		`secret: "pässwörd1234567890ab"`,
		"token: ghp_…[redacted 40 chars; write {{alma-secret:0123456789}} in a tool argument to use the real value]",
		"client_secret=" + alnum(24, 16) + ",access-token:" + alnum(18, 17) + "9",
		"nothing here",
	}
}

// TestG256RedactMatchesNode: Go's masks are redactSecrets' (the fixture is
// Node's output for the same inputs), and Node can ask for each reference.
func TestG256RedactMatchesNode(t *testing.T) {
	raw, err := os.ReadFile("testdata/g256_redact.json")
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	in := g256Inputs()
	if len(in) != len(want) {
		t.Fatalf("%d inputs, %d outputs", len(in), len(want))
	}
	ids := map[string]string{}
	refRe := regexp.MustCompile(`\{\{alma-secret:([0-9a-f]{10})\}\}`)
	for i, s := range in {
		got, ok := redactSecretText(s)
		if !ok || got != want[i] {
			t.Errorf("%d: ok %v\n got %q\nwant %q", i, ok, got, want[i])
		}
		// The cleaner masks everything containsSecret finds (including bearer headers).
		c := &resultCleaner{tool: "Read"}
		if cleaned := c.redactSecrets(s); c.fallback || (containsSecret(s) && cleaned != want[i]) || (!containsSecret(s) && cleaned != s) {
			t.Errorf("%d: the cleaner gave %q", i, cleaned)
		}
		for _, m := range refRe.FindAllStringSubmatch(want[i], -1) {
			ids[m[1]] = ""
		}
	}
	// Node asks Go for the values behind the tokens.
	var req struct {
		IDs []string `json:"ids"`
	}
	for id := range ids {
		if id != "0123456789" {
			req.IDs = append(req.IDs, id)
		}
	}
	req.IDs = append(req.IDs, "0123456789")
	body, _ := json.Marshal(req)
	rec := httptest.NewRecorder()
	ServeSecretRefs(rec, httptest.NewRequest("POST", SecretRefsPath, strings.NewReader(string(body))))
	var out struct {
		Values map[string]string `json:"values"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Values) != len(req.IDs)-1 || out.Values["0123456789"] != "" {
		t.Fatalf("values for %d of %d ids", len(out.Values), len(req.IDs))
	}
	for id, v := range out.Values {
		if secretRefFor(v) != id {
			t.Errorf("%s -> a value of another id", id)
		}
	}
}

// TestG256RedactInPlace: objects and arrays are copied where a value is
// masked, image payloads are skipped, and what Go cannot write is Node's.
func TestG256RedactInPlace(t *testing.T) {
	tok := "ghp_" + strings.Repeat("aB3", 12)
	o := jsjson.NewObject()
	o.Set("stdout", "TOKEN="+tok)
	o.Set("n", 1.0)
	img := jsjson.NewObject()
	img.Set("type", "image")
	img.Set("data", tok)
	o.Set("parts", []any{"plain", img})
	c := &resultCleaner{tool: "Bash"}
	got, ok := c.redactSecrets(o).(*jsjson.Object)
	if !ok || got == o || c.fallback {
		t.Fatalf("not copied: %v %v", ok, c.fallback)
	}
	if s := got.GetString("stdout"); !strings.HasPrefix(s, "TOKEN=ghp_…[redacted 40 chars; write {{alma-secret:") {
		t.Errorf("stdout %q", s)
	}
	if o.GetString("stdout") != "TOKEN="+tok {
		t.Error("the input changed")
	}
	parts, _ := got.Get("parts")
	if p, _ := parts.([]any); len(p) != 2 || p[1] != img {
		t.Errorf("parts %v", parts)
	}
	same := jsjson.NewObject()
	same.Set("a", "nothing")
	if c.redactSecrets(same) != same {
		t.Error("an untouched object was copied")
	}
	for name, s := range map[string]string{
		"fold":   "token: " + tok + " K",
		"astral": "api_key: abc123def456gh😀",
	} {
		c := &resultCleaner{tool: "Bash"}
		if c.redactSecrets(s); !c.fallback {
			t.Errorf("%s: Go wrote it", name)
		}
	}
	t.Setenv("ALMA_NODE_SECRET_REDACT", "1")
	c = &resultCleaner{tool: "Bash"}
	if c.redactSecrets("TOKEN="+tok) != "TOKEN="+tok || !c.fallback {
		t.Error("kill switch: not Node's")
	}
}

// TestG256SecretRefBound: the store keeps the latest 500, oldest out.
func TestG256SecretRefBound(t *testing.T) {
	secretRefs.Lock()
	secretRefs.m, secretRefs.order = map[string]string{}, nil
	secretRefs.Unlock()
	first := secretRefFor("v-0")
	for i := 1; i <= secretRefLimit; i++ {
		secretRefFor("v-" + strings.Repeat("x", i))
	}
	secretRefs.Lock()
	_, kept := secretRefs.m[first]
	n := len(secretRefs.m)
	secretRefs.Unlock()
	if kept || n != secretRefLimit {
		t.Errorf("kept the oldest %v, %d refs", kept, n)
	}
}

// TestG256MCPSecretStaysInGo: an MCP result with a credential is masked in
// Go; Node is not asked to clean it.
func TestG256MCPSecretStaysInGo(t *testing.T) {
	b := newFakeBridge()
	b.mcp = &fakeMCP{result: `{"content":[{"type":"text","text":"key ghp_abcdefghijklmnop1234"}]}`}
	l, _ := mcpTurn(t, b, defaultDirect, "srv__echo", `{"server":"srv","tool":"echo","safetyMode":"compact"}`, `{}`)
	if len(b.toolResults) != 0 {
		t.Fatalf("tool-result calls = %+v", b.toolResults)
	}
	if !strings.Contains(l.bodies[1], `key ghp_…[redacted 24 chars; write {{alma-secret:`) || strings.Contains(l.bodies[1], "ghp_abcdefghijklmnop1234") {
		t.Fatalf("second request = %s", l.bodies[1])
	}
}
