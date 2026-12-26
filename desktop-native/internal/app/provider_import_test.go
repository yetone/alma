package app

import (
	"net/url"
	"strings"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func provImportLink(params url.Values) string {
	return "alma://import?" + params.Encode()
}

func TestParseProvImportMagpieStyle(t *testing.T) {
	imp, err := parseProvImportLink(provImportLink(url.Values{
		"id":        {"aicentos-token-7"},
		"name":      {"Aicentos"},
		"key":       {"sk-test123456"},
		"chat":      {"https://aicentos.com/v1"},
		"responses": {"https://aicentos.com/v1"},
		"anthropic": {"https://aicentos.com"},
		"gemini":    {"https://aicentos.com/v1beta"},
		"models":    {"gpt-5.5,claude-sonnet-5"},
		"balance":   {"https://aicentos.com/api/usage/token"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if imp.name != "Aicentos" || imp.id != "aicentos-token-7" || imp.typ != "custom" || !imp.enabled {
		t.Fatalf("imp = %+v", imp)
	}
	want := []provImportEndpoint{
		{"openai-chat", "https://aicentos.com/v1"},
		{"openai-responses", "https://aicentos.com/v1"},
		{"anthropic", "https://aicentos.com"},
		{"google", "https://aicentos.com/v1beta"},
	}
	if len(imp.endpoints) != len(want) {
		t.Fatalf("endpoints = %+v", imp.endpoints)
	}
	for i, e := range want {
		if imp.endpoints[i] != e {
			t.Fatalf("endpoint %d = %+v, want %+v", i, imp.endpoints[i], e)
		}
	}
	if strings.Join(imp.models, ",") != "gpt-5.5,claude-sonnet-5" {
		t.Fatalf("models = %v", imp.models)
	}
}

func TestParseProvImportCCSwitchStyle(t *testing.T) {
	imp, err := parseProvImportLink("alma://v1/import?" + url.Values{
		"resource":   {"provider"},
		"app":        {"claude"},
		"name":       {"Acme Relay"},
		"endpoint":   {"https://api.acme.example,https://backup.acme.example"},
		"apiKey":     {"sk-test123456"},
		"model":      {"claude-sonnet-5"},
		"haikuModel": {"claude-haiku-4-5"},
		"enabled":    {"false"},
		"homepage":   {"https://acme.example"},
		"icon":       {"acme"},
	}.Encode())
	if err != nil {
		t.Fatal(err)
	}
	if len(imp.endpoints) != 1 || imp.endpoints[0] != (provImportEndpoint{"anthropic", "https://api.acme.example"}) {
		t.Fatalf("endpoints = %+v", imp.endpoints)
	}
	if imp.enabled {
		t.Fatal("enabled=false must be honoured")
	}
	if strings.Join(imp.models, ",") != "claude-sonnet-5,claude-haiku-4-5" {
		t.Fatalf("models = %v", imp.models)
	}
	if provImportSlug(imp) != "acme-relay" {
		t.Fatalf("slug = %q", provImportSlug(imp))
	}
}

func TestParseProvImportPresetAndGeminiOnly(t *testing.T) {
	imp, err := parseProvImportLink("alma://import?preset=deepseek&key=sk-test123456")
	if err != nil {
		t.Fatal(err)
	}
	if imp.name != "DeepSeek" || imp.id != "deepseek" || imp.typ != "deepseek" ||
		len(imp.endpoints) != 1 || imp.endpoints[0].baseURL != "https://api.deepseek.com" {
		t.Fatalf("preset imp = %+v", imp)
	}
	imp, err = parseProvImportLink(provImportLink(url.Values{
		"name": {"Acme"}, "key": {"sk-x"}, "gemini": {"https://api.acme.example/v1beta"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if imp.typ != "google" {
		t.Fatalf("gemini-only typ = %q, want google", imp.typ)
	}
}

func TestParseProvImportRejects(t *testing.T) {
	for name, link := range map[string]string{
		"no name":        "alma://import?chat=https://api.acme.example/v1&key=sk-x",
		"no endpoint":    "alma://import?name=Acme&key=sk-x",
		"plain http":     "alma://import?name=Acme&key=sk-x&chat=http://api.acme.example/v1",
		"credentials":    "alma://import?name=Acme&key=sk-x&chat=https://user:pass@api.acme.example/v1",
		"query":          "alma://import?name=Acme&key=sk-x&chat=https://api.acme.example/v1?x=1",
		"mcp resource":   "alma://v1/import?resource=mcp&name=Acme&endpoint=https://api.acme.example&apiKey=sk-x",
		"unknown preset": "alma://import?preset=nope&key=sk-x",
		"bad id":         "alma://import?id=../etc&name=Acme&key=sk-x&chat=https://api.acme.example/v1",
		"bad format":     "alma://v1/import?resource=provider&name=Acme&endpoint=https://api.acme.example&apiKey=sk-x&apiFormat=soap",
		"other route":    "alma://team",
	} {
		if _, err := parseProvImportLink(link); err == nil {
			t.Fatalf("%s: %s must be rejected", name, link)
		}
	}
	// Plain http to this machine or the LAN is a local gateway, allowed.
	for _, ep := range []string{"http://127.0.0.1:3425/v1", "http://localhost:11434/v1", "http://192.168.1.10:8080/v1"} {
		if _, err := parseProvImportLink(provImportLink(url.Values{
			"name": {"Local"}, "key": {"sk-x"}, "chat": {ep},
		})); err != nil {
			t.Fatalf("%s: %v", ep, err)
		}
	}
}

func TestProvImportUniqueIDAndDuplicate(t *testing.T) {
	taken := map[string]bool{"acme": true, "acme-2": true}
	if got := provImportUniqueID("acme", func(id string) bool { return taken[id] }); got != "acme-3" {
		t.Fatalf("unique id = %q", got)
	}
	st := &provState{list: []api.ProvConfig{
		{ID: "old", Name: "Old Acme", Type: "custom", BaseURL: "https://api.acme.example/v1", APIFormat: "openai-chat"},
	}}
	d := &provImportDlg{format: "openai-chat", imp: &provImport{
		name: "Acme", endpoints: []provImportEndpoint{{"openai-chat", "https://api.acme.example/v1"}},
	}}
	if dup := st.provImportDuplicate(d); dup == nil || dup.ID != "old" {
		t.Fatalf("duplicate = %+v", dup)
	}
	d.format = "anthropic"
	d.imp.endpoints = append(d.imp.endpoints, provImportEndpoint{"anthropic", "https://api.acme.example"})
	if dup := st.provImportDuplicate(d); dup != nil {
		t.Fatalf("another format is not a duplicate: %+v", dup)
	}
}

// A link opens the confirmation and saves nothing by itself.
func TestProvImportLinkOnlyAsks(t *testing.T) {
	a := New()
	a.menusDeliverLink(provImportLink(url.Values{
		"name": {"Acme"}, "key": {"sk-test123456"}, "chat": {"https://api.acme.example/v1"},
	}))
	st := a.provState()
	if !st.imp.open || st.imp.imp == nil || st.imp.name != "Acme" {
		t.Fatalf("dialog = %+v", st.imp)
	}
	if a.settingsTab != "providers" {
		t.Fatalf("settings tab = %q", a.settingsTab)
	}
	if len(st.list) != 0 {
		t.Fatalf("nothing may be saved before confirmation, list = %v", st.list)
	}
}
