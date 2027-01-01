package turns

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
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
		// The cleaner masks what containsSecret finds (redactInPlace).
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

// TestBearerSecret: a bearer header is a credential whatever its value looks
// like (secretRedaction.test.ts has the same cases).
func TestBearerSecret(t *testing.T) {
	for _, s := range []string{
		"Authorization: Bearer opaque-nonpattern-value-9988",
		`{"headers": {"Authorization": "Bearer opaque-nonpattern-value-9988"}}`,
		"authorization = token opaque-nonpattern-value-9988",
	} {
		c := &resultCleaner{tool: "Bash"}
		if got := c.redactSecrets(s).(string); c.fallback || strings.Contains(got, "opaque-nonpattern") || !strings.Contains(got, "opaq…[redacted 28 chars") {
			t.Errorf("%q", got)
		}
	}
	for _, doc := range []string{"$API_KEY_2", "${API_KEY_2}", "<your-token-1>", "YOUR_API_KEY_1", "your-key-123", "process.env.KEY_1", "credentials"} {
		if containsSecret(`curl -H "Authorization: Bearer ` + doc + `"`) {
			t.Errorf("%s is a credential", doc)
		}
	}
}

// TestArchiveIsClosedAndMasked: what the model is not shown of a credential
// the archive does not hold either, and no other account may read it.
func TestArchiveIsClosedAndMasked(t *testing.T) {
	secretRefs.Lock()
	secretRefs.m, secretRefs.order = map[string]string{}, nil
	secretRefs.Unlock()
	other := secretRefFor("another chat's")
	dir := filepath.Join(t.TempDir(), "tool-overflow")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&log, "Authorization: Bearer opaque-value-%d\n", i)
	}
	c := &resultCleaner{tool: "Bash", dir: dir, spill: true}
	sp := c.spillOverflow("stdout", log.String(), 0)
	if sp == nil || c.fallback {
		t.Fatal("not archived")
	}
	b, err := os.ReadFile(sp.path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "opaque-value") || strings.Count(string(b), "\n") != 2000 || int64(len(b)) != sp.bytes {
		t.Fatalf("archived %.200s", b)
	}
	if n := strings.Count(string(b), "alma-secret:"); n != archiveRefLimit {
		t.Errorf("%d references", n)
	}
	secretRefs.Lock()
	_, kept := secretRefs.m[other]
	secretRefs.Unlock()
	if !kept {
		t.Error("another chat's reference is gone")
	}
	// `jq -C` puts a colour between the key and its value.
	sp = c.spillOverflow("stdout", "\x1b[1;34m\"api_key\"\x1b[0m: \x1b[0;32m\"opaque-nonpattern-value-9988\"\x1b[0m\n\x1b[36mAuthorization\x1b[0m: \x1b[32mBearer opaque-value-1\x1b[0m\n", 0)
	if b, err = os.ReadFile(sp.path); err != nil {
		t.Fatal(err)
	}
	if s := string(b); !strings.HasPrefix(s, `"api_key": "opa…[redacted 28 chars; `) || !strings.Contains(s, "]\"\nAuthorization: Bearer opaq…[redacted 14 chars; ") || strings.Contains(s, "\x1b") {
		t.Errorf("archived %q", s)
	}
	if runtime.GOOS != "windows" {
		for p, want := range map[string]os.FileMode{dir: 0o700, sp.path: 0o600} {
			if st, err := os.Stat(p); err != nil || st.Mode().Perm() != want {
				t.Errorf("%s: %v %v", p, st.Mode(), err)
			}
		}
	}
	// A character JS counts as two at the end of what a mask keeps: the
	// archive is still Go's to write.
	if got := redactForArchive("Authorization: Bearer opa😀que-value-1"); !strings.HasPrefix(got, "Authorization: Bearer opa…[redacted 16 chars") {
		t.Errorf("%q", got)
	}
	// Long enough only as JS counts them; what is left has its characters.
	if got := redactForArchive("🚀 \ue000\nAuthorization: Bearer 😀1😀2😀\n🚀"); !strings.HasPrefix(got, "🚀 \ue000\nAuthorization: Bearer 😀1…[redacted 8 chars;") || !strings.HasSuffix(got, " value]\n🚀") {
		t.Errorf("%q", got)
	}
	if s := "🚀 no credential 😀"; redactForArchive(s) != s {
		t.Errorf("%q", redactForArchive(s))
	}
}

// TestMaskedOnce: a masked text is masked once, and stays as it is
// (secretRedaction.test.ts, "a masked text").
func TestMaskedOnce(t *testing.T) {
	for value, s := range map[string]string{
		"ghp_" + strings.Repeat("aB3", 12):        "Authorization: Bearer ghp_" + strings.Repeat("aB3", 12),
		"ab12-session-" + strings.Repeat("9", 16): "Authorization: Bearer ab12-session-" + strings.Repeat("9", 16),
		"1ab" + strings.Repeat("x", 20):           "api_key=1ab" + strings.Repeat("x", 20),
	} {
		once, ok := redactSecretText(s)
		if !ok || strings.Count(once, "…[redacted") != 1 || !strings.Contains(once, "{{alma-secret:"+secretRefFor(value)+"}}") {
			t.Errorf("%v %q", ok, once)
		}
		if twice, _ := redactSecretText(once); containsSecret(once) || twice != once {
			t.Errorf("masked again: %q", twice)
		}
		if got := redactForArchive(s); got != once {
			t.Errorf("archived %q", got)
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

// A pattern whose literal is wrong would let its credentials through.
func TestCredentialLiteralsMatchPatterns(t *testing.T) {
	if len(credentialLiterals) != len(credentialPatterns) || len(credentialKeeps) != len(credentialPatterns) {
		t.Fatalf("%d patterns, %d literals, %d keeps", len(credentialPatterns), len(credentialLiterals), len(credentialKeeps))
	}
	body := strings.Repeat("A1B2", 10)
	for i, lits := range credentialLiterals {
		for _, lit := range lits {
			v := lit + body
			switch lit {
			case "xox":
				v = lit + "b-" + body
			case "AKIA":
				v = lit + body[:16]
			case "ey":
				v = lit + body + "." + body + "." + body
			}
			if !credentialPatterns[i].MatchString("x " + v + " y") {
				t.Errorf("%s: pattern %d does not take its own literal", lit, i)
			}
			if !containsSecret("x " + v + " y") {
				t.Errorf("%s: not seen as a secret", lit)
			}
		}
		if src := strings.TrimPrefix(credentialPatterns[i].String(), `\b`); i != 1 && !strings.HasPrefix(src, lits[0]) {
			t.Errorf("pattern %d starts %q, its literal is %q", i, src, lits[0])
		}
	}
	if re := credentialPatterns[1].String(); !strings.HasPrefix(re, `\bgh[pousr]_`) {
		t.Errorf("the gh pattern changed to %q: list its literals again", re)
	}
}
