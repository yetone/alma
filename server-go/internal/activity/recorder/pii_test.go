package recorder

import "testing"

func TestRedactBuiltInPatterns(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "openai project key",
			in:   "openai sk-proj-AbCdEf0123456789_xyz-9876543210",
			want: "openai [REDACTED:API_KEY]",
		},
		{
			name: "anthropic key",
			in:   "anthropic sk-ant-api03-AbCdEf0123456789_xyz-9876543210",
			want: "anthropic [REDACTED:API_KEY]",
		},
		{
			name: "openrouter key",
			in:   "openrouter sk-or-v1-0123456789abcdef0123456789abcdef",
			want: "openrouter [REDACTED:API_KEY]",
		},
		{
			name: "github fine-grained pat",
			in:   "gh github_pat_11ABCDEFG0_abcdefghijklmnopqrstuvwxyz1234",
			want: "gh [REDACTED:API_KEY]",
		},
		{
			name: "github oauth token",
			in:   "gh gho_1234567890abcdefABCD1234",
			want: "gh [REDACTED:API_KEY]",
		},
		{
			name: "slack user token",
			in:   "slack xoxp-1234567890-abcdef",
			want: "slack [REDACTED:API_KEY]",
		},
		{
			name: "bearer jwt redacted as bearer token",
			in:   "auth: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.payload.signature",
			want: "auth: [REDACTED:BEARER_TOKEN]",
		},
		{
			name: "standalone jwt redacted as jwt",
			in:   "jwt: eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abcDEF123456",
			want: "jwt: [REDACTED:JWT]",
		},
		{
			name: "ordinary text untouched",
			in:   "short sk-test-123 and normal log output",
			want: "short sk-test-123 and normal log output",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := redact(tc.in, nil)
			if !ok {
				t.Fatalf("redact(%q) fell back to Node", tc.in)
			}
			if got != tc.want {
				t.Errorf("redact(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
