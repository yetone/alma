package toolmodel

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

const schema = `
CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT NOT NULL, created_at TEXT, updated_at TEXT);
CREATE TABLE providers (id TEXT PRIMARY KEY, name TEXT, type TEXT NOT NULL, models TEXT NOT NULL DEFAULT '[]',
	available_models TEXT NOT NULL DEFAULT '[]', api_key TEXT NOT NULL, base_url TEXT, enabled INTEGER NOT NULL DEFAULT 1,
	acp_args TEXT, acp_mcp_server_ids TEXT, acp_model_mapping TEXT, created_at TEXT NOT NULL);`

func setup(t *testing.T) (*router.Registry, *sql.DB) {
	db := routetest.DB(t, schema)
	reg := router.New("")
	Register(reg, func() *sql.DB { return db })
	return reg, db
}

func TestConfigured(t *testing.T) {
	reg, db := setup(t)
	db.Exec(`INSERT INTO app_settings VALUES ('default', '{"toolModel":{"model":"p:m"},"quickReplyModel":{"model":"p:fast","thinking":"medium"},"memory":{"toolModel":"p:mem"}}', '', '')`)
	if got := jsonx.MarshalString(routetest.Obj(t, reg, "GET", "/api/tool-model", "", 200)); got != `{"model":"p:m","isAutoDetected":false}` {
		t.Fatal(got)
	}
	if got := jsonx.MarshalString(routetest.Obj(t, reg, "GET", "/api/tool-model/memory", "", 200)); got != `{"model":"p:mem","isAutoDetected":false}` {
		t.Fatal(got)
	}
}

func TestQuickReplyChoice(t *testing.T) {
	_, db := setup(t)
	for _, tc := range []struct{ settings, model, thinking string }{
		{`{}`, "", ""},
		{`{"toolModel":{"model":"p:tool","thinking":"high"}}`, "", "high"},
		{`{"quickReplyModel":{"model":"  ","thinking":"medium"}}`, "", ""},
		{`{"quickReplyModel":{"model":"p:fast"}}`, "p:fast", "least"},
		{`{"quickReplyModel":{"model":"plugin:a:b:c","thinking":"model"}}`, "plugin:a:b:c", "model"},
	} {
		if _, err := db.Exec(`INSERT OR REPLACE INTO app_settings (id, settings_data) VALUES ('default', ?)`, tc.settings); err != nil {
			t.Fatal(err)
		}
		model, thinking, err := QuickReplyChoice(db)
		if err != nil || model != tc.model || thinking != tc.thinking {
			t.Fatalf("%s: got %q/%q, %v", tc.settings, model, thinking, err)
		}
	}
}

func TestAutoDetect(t *testing.T) {
	reg, db := setup(t)
	// No database provider decides: plugin providers might, Node answers.
	if _, err := routetest.Do(t, reg, "GET", "/api/tool-model", ""); !errors.Is(err, httpx.ErrDefer) {
		t.Fatal("must defer with no providers")
	}
	db.Exec(`INSERT INTO providers (id, type, api_key, created_at) VALUES ('ant', 'anthropic', 'k', '2024-01-02')`)
	db.Exec(`INSERT INTO providers (id, type, api_key, created_at, enabled) VALUES ('off', 'openai', 'k', '2024-01-03', 0)`)
	db.Exec(`INSERT INTO providers (id, type, api_key, created_at) VALUES ('nokey', 'openai', '', '2024-01-04')`)
	db.Exec(`INSERT INTO providers (id, type, api_key, base_url, models, created_at) VALUES ('glm', 'openai', 'k', 'https://open.bigmodel.cn/api', '["glm-4"]', '2024-01-05')`)
	if got := jsonx.MarshalString(routetest.Obj(t, reg, "GET", "/api/tool-model/memory", "", 200)); got != `{"model":"ant:claude-haiku-4-5-20251001","isAutoDetected":true}` {
		t.Fatal(got)
	}
	db.Exec(`INSERT INTO providers (id, type, api_key, base_url, models, available_models, created_at) VALUES ('px', 'openai', 'k', 'http://proxy:8080/v1', '["x"]', '[{"id":"gpt-4o"}]', '2024-01-01')`)
	if got := jsonx.MarshalString(routetest.Obj(t, reg, "GET", "/api/tool-model", "", 200)); got != `{"model":"px:gpt-4o","isAutoDetected":true}` {
		t.Fatal(got)
	}
	// G421: a URL this port does not parse but whose host cannot be an
	// official one is third-party, as new URL makes it.
	db.Exec(`INSERT INTO providers (id, type, api_key, base_url, created_at) VALUES ('odd', 'openai', 'k', 'https://user@host', '2024-01-09')`)
	if got := jsonx.MarshalString(routetest.Obj(t, reg, "GET", "/api/tool-model", "", 200)); got != `{"model":"odd:gpt-4o-mini","isAutoDetected":true}` {
		t.Fatal(got)
	}
	db.Exec(`INSERT INTO providers (id, type, api_key, base_url, created_at) VALUES ('odd2', 'openai', 'k', 'https://user@api.openai.com', '2024-01-10')`)
	if _, err := routetest.Do(t, reg, "GET", "/api/tool-model", ""); !errors.Is(err, httpx.ErrDefer) || httpx.DeferWhy(err) != "base URL Go cannot parse" {
		t.Fatalf("unparsed base URL that may be official must defer: %v", err)
	}
}

// TestG421NotOfficialAnyParse: what no parse can make official.
func TestG421NotOfficialAnyParse(t *testing.T) {
	s := func(v string) *string { return &v }
	for in, want := range map[string]bool{
		"localhost:11434/v1": true, "ftp://example.invalid": true, "https://my_host.example.invalid/v1": true,
		"http://[::1]:8080": true, " https://proxy.example.invalid ": true, "https://user:pw@example.invalid": true,
		"ftp://api.openai.com": false, "https://u@API.Anthropic.com": false, "https://api.open\tai.com": false,
		"https://api%2Eopenai.com": false, "https://ａpi.openai.com": false,
	} {
		if got := notOfficialAnyParse(in); got != want {
			t.Errorf("%q: %v", in, got)
		}
		if isOff, ok := official(s(in)); isOff || ok != want {
			t.Errorf("official(%q) = %v %v", in, isOff, ok)
		}
	}
	reg, _ := setup(t)
	if _, err := routetest.Do(t, reg, "GET", "/api/tool-model", ""); httpx.DeferWhy(err) != "plugin providers decide" {
		t.Errorf("no providers: %v", err)
	}
}

func TestOfficial(t *testing.T) {
	s := func(v string) *string { return &v }
	for in, want := range map[string]bool{"https://API.openai.com/v1": true, "https://api.openai.com:443": true, "http://localhost:1234": false, "https://api.openai.com:99999": false} {
		got, ok := official(s(in))
		if !ok || got != want {
			t.Errorf("%s: %v %v", in, got, ok)
		}
	}
	if got, ok := official(nil); !got || !ok {
		t.Error("nil is official")
	}
}

func TestNoPluginProviders(t *testing.T) {
	reg, db := setup(t)
	empty := true
	SetPluginsEmpty(func() bool { return empty })
	t.Cleanup(func() { SetPluginsEmpty(nil) })
	// No provider at all and no plugin provider: Node's loop finds nothing.
	for _, path := range []string{"/api/tool-model", "/api/tool-model/memory"} {
		if got := jsonx.MarshalString(routetest.Obj(t, reg, "GET", path, "", 200)); got != `{"model":null,"isAutoDetected":true}` {
			t.Fatal(path, got)
		}
	}
	// A database provider without a preferred model decides nothing either.
	db.Exec(`INSERT INTO providers (id, type, api_key, created_at) VALUES ('ds', 'deepseek', 'k', '2024-01-02')`)
	if res, err := Resolve(db, true); err != nil || jsonx.MarshalString(res) != `{"model":null,"isAutoDetected":true}` {
		t.Fatal(res, err)
	}
	// A registry Node did not say is empty: its plugin providers decide.
	empty = false
	if _, err := Resolve(db, false); !errors.Is(err, httpx.ErrDefer) {
		t.Fatal("must defer while plugin providers may exist")
	}
	empty = true
	t.Setenv("ALMA_NODE_TOOL_MODEL_PLUGINS", "1")
	if _, err := Resolve(db, false); !errors.Is(err, httpx.ErrDefer) {
		t.Fatal("ALMA_NODE_TOOL_MODEL_PLUGINS=1 must defer")
	}
	t.Setenv("ALMA_NODE_TOOL_MODEL_PLUGINS", "")
	// A base URL this port does not parse still defers.
	db.Exec(`INSERT INTO providers (id, type, api_key, base_url, created_at) VALUES ('odd', 'openai', 'k', 'https://user@api.openai.com', '2024-01-09')`)
	if _, err := Resolve(db, false); !errors.Is(err, httpx.ErrDefer) {
		t.Fatal("unparsed base URL must defer")
	}
}
