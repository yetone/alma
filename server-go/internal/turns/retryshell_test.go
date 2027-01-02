package turns

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

func TestClassifyRetry(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	cases := []struct {
		name string
		e    *nodebridge.TurnError
		kind string
		typ  string
		ra   string
	}{
		{"empty", &nodebridge.TurnError{Message: "LLM_EMPTY_STREAM"}, nodebridge.RetryEmpty, "", "null"},
		{"timeout", &nodebridge.TurnError{Message: "STREAM_INACTIVITY_TIMEOUT", Name: "StreamInactivityTimeoutError"}, nodebridge.RetryRetryable, "stream inactivity timeout", "null"},
		{"429 retry-after", &nodebridge.TurnError{Message: "Too Many Requests", StatusCode: 429, ResponseHeaders: map[string]string{"retry-after": "7"}}, nodebridge.RetryRetryable, "retryable error (Too Many Requests)", "7000"},
		{"401 fatal", &nodebridge.TurnError{Message: "Unauthorized 500", StatusCode: 401}, "", "", "null"},
		{"usage limit", &nodebridge.TurnError{Message: "429 usage limit reached"}, "", "", "null"},
		{"refused", &nodebridge.TurnError{Message: "fetch failed", Cause: &nodebridge.TurnError{Message: "x", Code: "ECONNREFUSED"}}, "", "", "null"},
		{"terminated", &nodebridge.TurnError{Message: "oops", Cause: &nodebridge.TurnError{Message: "other side closed"}}, nodebridge.RetryRetryable, "retryable error (oops)", "null"},
		{"a cut's text", &nodebridge.TurnError{Name: "Error", Message: "unexpected EOF"}, nodebridge.RetryRetryable, "retryable error (unexpected EOF)", "null"},
		{"a relay's cut", &nodebridge.TurnError{Message: "upstream read: unexpected EOF"}, nodebridge.RetryRetryable, "retryable error (upstream read: unexpected EOF)", "null"},
		{"OpenSSL's cut", &nodebridge.TurnError{Message: "x", Cause: &nodebridge.TurnError{Message: "error:0A000126:SSL routines::unexpected eof while reading"}}, nodebridge.RetryRetryable, "retryable error (x)", "null"},
		{"a parser's EOF", &nodebridge.TurnError{Name: "SyntaxError", Message: "JSON Parse error: Unexpected EOF"}, "", "", "null"},
		{"a tool's syntax error", &nodebridge.TurnError{Message: "syntax error: unexpected EOF"}, "", "", "null"},
		{"plain 400", &nodebridge.TurnError{Message: "bad request", StatusCode: 400}, "", "", "null"},
		{"original's header", &nodebridge.TurnError{Message: "503 Service Unavailable", OriginalError: &nodebridge.TurnError{Message: "y", ResponseHeaders: map[string]string{"Retry-After": "1.5"}}}, nodebridge.RetryRetryable, "retryable error (503 Service Unavailable)", "1500"},
		{"AI_RetryError lastError 12s", &nodebridge.TurnError{Name: "AI_RetryError", Message: "Failed after 3 attempts. Last error: Overloaded", LastError: &nodebridge.TurnError{Name: "AI_APICallError", Message: "Overloaded", StatusCode: 529, ResponseHeaders: map[string]string{"retry-after": "12"}}}, nodebridge.RetryRetryable, "retryable error (Failed after 3 attempts. Last error: Overloaded)", "12000"},
		{"AI_RetryError lastError 529 344s", &nodebridge.TurnError{Name: "AI_RetryError", Message: "Failed after 3 attempts. Last error: Overloaded", LastError: &nodebridge.TurnError{Name: "AI_APICallError", Message: "Overloaded", StatusCode: 529, ResponseHeaders: map[string]string{"retry-after": "344"}}}, "", "", "null"},
		{"exact 60s cap retryable", &nodebridge.TurnError{Message: "529 Overloaded", StatusCode: 529, ResponseHeaders: map[string]string{"Retry-After": "60"}}, nodebridge.RetryRetryable, "retryable error (529 Overloaded)", "60000"},
		{"over 60s cap not retried", &nodebridge.TurnError{Message: "529 Overloaded", StatusCode: 529, ResponseHeaders: map[string]string{"Retry-After": "61"}}, "", "", "null"},
		{"retry-after-ms retryable", &nodebridge.TurnError{Message: "429 Too Many Requests", StatusCode: 429, ResponseHeaders: map[string]string{"Retry-After-Ms": "2500"}}, nodebridge.RetryRetryable, "retryable error (429 Too Many Requests)", "2500"},
		{"retry-after-ms over cap", &nodebridge.TurnError{Message: "429 Too Many Requests", StatusCode: 429, ResponseHeaders: map[string]string{"retry-after-ms": "60001"}}, "", "", "null"},
		{"HTTP-date retryable", &nodebridge.TurnError{Message: "529 Overloaded", StatusCode: 529, ResponseHeaders: map[string]string{"RETRY-AFTER": "Fri, 15 Jan 2027 08:00:30 GMT"}}, nodebridge.RetryRetryable, "retryable error (529 Overloaded)", "30000"},
		{"HTTP-date over cap", &nodebridge.TurnError{Message: "529 Overloaded", StatusCode: 529, ResponseHeaders: map[string]string{"Retry-After": "Fri, 15 Jan 2027 08:05:44 GMT"}}, "", "", "null"},
		{"blank retry-after ignored", &nodebridge.TurnError{Message: "529 Overloaded", StatusCode: 529, ResponseHeaders: map[string]string{"retry-after": "   "}}, nodebridge.RetryRetryable, "retryable error (529 Overloaded)", "null"},
	}
	for _, c := range cases {
		b := classifyRetry(c.e, now)
		if b.Kind != c.kind || b.ErrorType != c.typ || msPtr(b.RetryAfterMs) != c.ra {
			t.Errorf("%s: got %q %q %s", c.name, b.Kind, b.ErrorType, msPtr(b.RetryAfterMs))
		}
	}
}

func TestRetryAfterMsOf(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000) // 2027-01-15T08:00:00Z

	// AI_RetryError wrapping lastError with 344s cooldown -> parsed, not retried.
	long529 := &nodebridge.TurnError{
		Name:    "AI_RetryError",
		Message: "Failed after 3 attempts. Last error: Overloaded",
		LastError: &nodebridge.TurnError{
			Name:            "AI_APICallError",
			Message:         "Overloaded",
			StatusCode:      529,
			ResponseHeaders: map[string]string{"retry-after": "344"},
		},
	}
	if got := msPtr(retryAfterMsOf(long529, now)); got != "344000" {
		t.Fatalf("long529 retryAfterMsOf = %s, want 344000", got)
	}
	if isRetryableTurnError(long529) {
		t.Fatal("long529 should not be retryable when Retry-After > 60s")
	}

	// Blank / whitespace retry-after is ignored (nil, not 0); explicit "0" is 0.
	if got := retryAfterMsOf(&nodebridge.TurnError{ResponseHeaders: map[string]string{"retry-after": ""}}, now); got != nil {
		t.Fatalf("empty retry-after = %v, want nil", *got)
	}
	if got := retryAfterMsOf(&nodebridge.TurnError{ResponseHeaders: map[string]string{"retry-after": " \t "}}, now); got != nil {
		t.Fatalf("whitespace retry-after = %v, want nil", *got)
	}
	if got := msPtr(retryAfterMsOf(&nodebridge.TurnError{ResponseHeaders: map[string]string{"retry-after": "0"}}, now)); got != "0" {
		t.Fatalf("zero retry-after = %s, want 0", got)
	}

	// Past HTTP-date clamps to 0.
	if got := msPtr(retryAfterMsOf(&nodebridge.TurnError{ResponseHeaders: map[string]string{"Retry-After": "Fri, 15 Jan 2027 07:59:00 GMT"}}, now)); got != "0" {
		t.Fatalf("past HTTP-date = %s, want 0", got)
	}

	// Circular cause / lastError chain terminates cleanly.
	a := &nodebridge.TurnError{Message: "529 Overloaded", StatusCode: 529}
	b := &nodebridge.TurnError{Message: "inner", Cause: a}
	a.LastError = b
	a.Cause = b
	if got := retryAfterMsOf(a, now); got != nil {
		t.Fatalf("circular without header = %v, want nil", *got)
	}
	b.ResponseHeaders = map[string]string{"Retry-After": "15"}
	if got := msPtr(retryAfterMsOf(a, now)); got != "15000" {
		t.Fatalf("circular with header = %s, want 15000", got)
	}
}

func TestPublicGenerationError(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	retry := true
	e := &nodebridge.TurnError{Message: "Bad Gateway", StatusCode: 502, IsRetryable: &retry,
		ResponseBody:    ` {"error":{"message":"upstream died","type":"server_error","code":"bad_gateway"},"api_key":"sk-1"} `,
		ResponseHeaders: map[string]string{"retry-after": "3"}}
	got := jsonx.MarshalString(publicGenerationError(e, now))
	want := `{"message":"upstream died","statusCode":502,"type":"server_error","code":"bad_gateway","retryable":true,"responseBody":"{\"error\":{\"message\":\"upstream died\",\"type\":\"server_error\",\"code\":\"bad_gateway\"},\"api_key\":\"[REDACTED]\"}","resetAt":"2027-01-15T08:00:03.000Z"}`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	got = jsonx.MarshalString(publicGenerationError(&nodebridge.TurnError{Message: "read ECONNRESET", Code: "ECONNRESET"}, now))
	if want := `{"message":"read ECONNRESET","code":"ECONNRESET"}`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if d, ok := parseDurationMs("1m30.5s"); !ok || d != 90500 {
		t.Errorf("parseDurationMs: %v %v", d, ok)
	}
	if w, ok := usageLimitResetFromText("try again before 18:00 UTC+8", float64(now.UnixMilli())); !ok || w != "2027-01-15T10:00:00.000Z" {
		t.Errorf("usageLimitResetFromText: %q %v", w, ok)
	}
	if w, ok := usageLimitResetFromText("rate limit reached, resets in 2h 15m", float64(now.UnixMilli())); !ok || w != "2027-01-15T10:15:00.000Z" {
		t.Errorf("usageLimitResetFromText relative: %q %v", w, ok)
	}
	if w, ok := usageLimitResetFromText("Retry-After: 120", float64(now.UnixMilli())); !ok || w != "2027-01-15T08:02:00.000Z" {
		t.Errorf("usageLimitResetFromText retry-after: %q %v", w, ok)
	}
	if w, ok := usageLimitResetFromText("resets 11:30am (America/Los_Angeles)", float64(now.UnixMilli())); !ok || w != "2027-01-15T19:30:00.000Z" {
		t.Errorf("usageLimitResetFromText IANA: %q %v", w, ok)
	}
	// 429 error with reset text in body extracts resetAt even without Retry-After header.
	rateErr := publicGenerationError(&nodebridge.TurnError{
		Message:      "429 Too Many Requests: resets in 30m",
		StatusCode:   429,
		ResponseBody: `{"error":{"message":"Too many requests, resets in 30m","type":"rate_limit_error"}}`,
	}, now)
	if rateErr.Val("resetAt") != "2027-01-15T08:30:00.000Z" {
		t.Errorf("publicGenerationError 429 text resetAt = %v", rateErr.Val("resetAt"))
	}

	// Multi-day durations, month-day + "at", "not asked again before", and latest-timestamp selection.
	dec17 := float64(time.Date(2026, 12, 17, 3, 45, 0, 0, time.UTC).UnixMilli())
	chumyin := "API Error: Request rejected (429) · mini-magpie: Claude Code: You've hit your weekly limit · resets Dec 19 at 3pm (America/Los_Angeles) (out of its allowance: not asked again before Dec 19 15:00 UTC-8) (HTTP 429, rate_limit_error)"
	if w, ok := usageLimitResetFromText(chumyin, dec17); !ok || w != "2026-12-19T23:00:00.000Z" {
		t.Errorf("usageLimitResetFromText chumyin: %q %v", w, ok)
	}
	if w, ok := usageLimitResetFromText("resets in 4d 3h", dec17); !ok || w != "2026-12-21T06:45:00.000Z" {
		t.Errorf("usageLimitResetFromText 4d 3h: %q %v", w, ok)
	}
	if w, ok := usageLimitResetFromText("Retry-After: 2d", dec17); !ok || w != "2026-12-19T03:45:00.000Z" {
		t.Errorf("usageLimitResetFromText Retry-After 2d: %q %v", w, ok)
	}
	if w, ok := usageLimitResetFromText("resets Dec 16 at 15:00 UTC-8", dec17); !ok || w != "2026-12-16T23:00:00.000Z" {
		t.Errorf("usageLimitResetFromText expired month-day: %q %v", w, ok)
	}
	if w, ok := usageLimitResetFromText("5h resets in 2h; weekly resets Dec 19 at 3pm (America/Los_Angeles)", dec17); !ok || w != "2026-12-19T23:00:00.000Z" {
		t.Errorf("usageLimitResetFromText multi latest: %q %v", w, ok)
	}
}

// TestSurrogateCutMatchesNode pins the .slice cuts against Node's output
// (testdata/surrogate_cut_fixture.json, from toPublicGenerationError and the
// classify errorType): a cut inside a surrogate pair keeps the high
// surrogate, which JSON.stringify writes "\udXXX".
func TestSurrogateCutMatchesNode(t *testing.T) {
	raw, err := os.ReadFile("testdata/surrogate_cut_fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx map[string]struct {
		Body, Details, Message, ErrorType string
	}
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}
	now := time.UnixMilli(1_800_000_000_000)
	n := 0
	for k, c := range fx {
		switch {
		case strings.HasPrefix(k, "details."):
			got := jsonx.MarshalString(publicGenerationError(&nodebridge.TurnError{Message: "Bad Gateway", StatusCode: 502, ResponseBody: c.Body}, now))
			if got != c.Details {
				t.Errorf("%s:\n got  %s\n want %s", k, got[len(got)-80:], c.Details[len(c.Details)-80:])
			}
		case strings.HasPrefix(k, "errorType."):
			var want string // as Go reads Node's finish answer
			if err := json.Unmarshal([]byte(c.ErrorType), &want); err != nil {
				t.Fatal(err)
			}
			got := classifyRetry(&nodebridge.TurnError{Message: c.Message, StatusCode: 503}, now).ErrorType
			if got != want {
				t.Errorf("%s: got %q, want %q", k, got, want)
			}
		default:
			t.Fatalf("unknown fixture %s", k)
		}
		n++
	}
	if n != 5 {
		t.Fatalf("%d fixtures, want 5", n)
	}
}

// TestGiveUpMessageMatchesNode: the retry give-up's error text and details
// for errors whose details.message is not a provider's (the error's own
// message, a chained one, the fallback), against
// testdata/giveup_message_fixture.json, which its .gen.ts makes from
// electron/generation-error.ts and goRetryHost giveUp's expression. The
// contract give-ups all carry a provider message, so this is the branch's
// only check.
func TestGiveUpMessageMatchesNode(t *testing.T) {
	raw, err := os.ReadFile("testdata/giveup_message_fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx map[string]struct {
		Input          json.RawMessage
		Error, Details string
	}
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}
	if len(fx) != 8 {
		t.Fatalf("%d fixtures, want 8", len(fx))
	}
	p := &nodebridge.TurnPrepareResponse{ThreadID: "t1", GoEntered: &nodebridge.TurnEnteredFacts{Model: "p:m"}}
	for k, c := range fx {
		var e nodebridge.TurnError
		if err := json.Unmarshal(c.Input, &e); err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		o, why := giveUpPayload(p, &e, nodebridge.RetryRetryable, 3)
		if o == nil {
			t.Fatalf("%s: not built (%s)", k, why)
		}
		if got, _ := o.Val("error").(string); got != c.Error {
			t.Errorf("%s: error %q, want %q", k, got, c.Error)
		}
		if got := jsonx.MarshalString(o.Val("details")); got != c.Details {
			t.Errorf("%s: details\n got  %s\n want %s", k, got, c.Details)
		}
	}
}
