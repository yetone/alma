package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// The TrustedRouter preset is a custom provider at a fixed address: what
// Enable and the quick setup send for it.
func TestTrustedRouterPreset(t *testing.T) {
	d := provPredefByID("trustedrouter")
	if d == nil {
		t.Fatal("no trustedrouter preset")
	}
	b := provPredefBody(d, "sk-tr-v1-x")
	for k, want := range map[string]any{"id": "trustedrouter", "name": "TrustedRouter", "type": "custom", "apiKey": "sk-tr-v1-x",
		"baseURL": "https://api.trustedrouter.com/v1", "apiFormat": "openai-chat", "icon": provTrustedRouterIconID} {
		if b[k] != want {
			t.Errorf("%s = %v, want %v", k, b[k], want)
		}
	}
	raw, _ := b["customHeaders"].(string)
	var h map[string]string
	if err := json.Unmarshal([]byte(raw), &h); err != nil || len(h) != 1 || h["X-Title"] != "Alma" {
		t.Errorf("customHeaders = %q (%v)", raw, err)
	}
	for i := range provPredefined {
		if o := &provPredefined[i]; o.id != d.id {
			if v, ok := provPredefBody(o, "k")["customHeaders"]; ok {
				t.Errorf("%s got customHeaders %v", o.id, v)
			}
		}
	}
	if provPresetIcons[d.id] == nil {
		t.Error("no mark for the preset")
	}
	if l := provAPIKeyLinks[d.id]; !strings.HasPrefix(l[0], "https://trustedrouter.com/console/api-keys") {
		t.Errorf("key link = %v", l)
	}
	if s := provT(d.descKey); s == d.descKey || !strings.Contains(s, "TrustedRouter") {
		t.Errorf("description = %q", s)
	}
}

// Its card takes its own record, or one added by hand at its address, and
// no other custom provider: not even one with no address yet.
func TestTrustedRouterCardClaims(t *testing.T) {
	d := provPredefByID("trustedrouter")
	st := &provState{list: []api.ProvConfig{
		{ID: "a", Type: "custom", BaseURL: "https://gateway.example.com/v1"},
		{ID: "b", Type: "custom"},
	}}
	if got := st.forPredef(d); got != nil {
		t.Fatalf("the card took %q", got.ID)
	}
	if n := len(st.customList()); n != 2 {
		t.Fatalf("%d custom providers, want 2", n)
	}
	st.list = append(st.list, api.ProvConfig{ID: "c", Type: "custom", BaseURL: d.baseURL})
	if got := st.forPredef(d); got == nil || got.ID != "c" {
		t.Fatalf("by address: %v", got)
	}
	st.list = append(st.list, api.ProvConfig{ID: "trustedrouter", Type: "custom", BaseURL: d.baseURL})
	if got := st.forPredef(d); got == nil || got.ID != "trustedrouter" {
		t.Fatalf("by id: %v", got)
	}
}
