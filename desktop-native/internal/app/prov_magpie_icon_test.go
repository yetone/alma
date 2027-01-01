package app

import "testing"

// One rule for the icon a provider is drawn with (provIconFor, also
// providerIconOf in electron and providers.IconOf in server-go): the icon
// the user picked, else Magpie's mark for the preset and for any provider —
// any type — at Magpie's local gateway; others keep theirs.
func TestProvMagpieIcon(t *testing.T) {
	if provMagpieIcon == nil {
		t.Fatal("Magpie's mark did not parse")
	}
	for _, c := range []struct{ id, icon, base, want string }{
		{"magpie", "", "", "magpie"},
		{"magpie", "OpenAI", "", "OpenAI"},
		{"trustedrouter", "", "", "trustedrouter"},
		{"trustedrouter", "OpenAI", "", "OpenAI"},
		{"cust-1", "", "", ""},
		// An "openai" provider added by hand for Magpie drew OpenAI's knot.
		{"muq", "", "http://127.0.0.1:3425/v1", "magpie"},
		{"muq", "", "http://localhost:3425", "magpie"},
		{"muq", "DeepSeek", "http://127.0.0.1:3425/v1", "DeepSeek"},
		{"o", "", "https://api.openai.com/v1", ""},
		{"o", "", "http://127.0.0.1:34250/v1", ""},
	} {
		if got := provIconFor(c.id, c.icon, c.base); got != c.want {
			t.Errorf("provIconFor(%q, %q, %q) = %q, want %q", c.id, c.icon, c.base, got, c.want)
		}
	}
}
