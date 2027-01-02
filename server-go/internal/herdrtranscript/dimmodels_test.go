package herdrtranscript

import (
	"fmt"
	"strings"
	"testing"
)

const (
	dimOwn     = "78d400dd-f7ce-475c-8ea3-36a20b441f59"
	dimSession = "11111111-2222-4333-8444-555555555555"
)

// dimList adds Dim's lists of providers and models, as alpha.46 keeps them.
func (d dimTestDB) list() {
	d.Helper()
	for _, q := range []string{
		"CREATE TABLE providers (provider_id TEXT NOT NULL PRIMARY KEY, revision INTEGER NOT NULL, record TEXT NOT NULL)",
		"CREATE TABLE provider_models (provider_id TEXT NOT NULL, source TEXT NOT NULL, model_id TEXT NOT NULL, position INTEGER NOT NULL, entry TEXT NOT NULL, PRIMARY KEY (provider_id, source, model_id))",
		"CREATE TABLE provider_model_state (provider_id TEXT NOT NULL, field TEXT NOT NULL, position INTEGER NOT NULL, value TEXT NOT NULL, PRIMARY KEY (provider_id, field, position))",
		"CREATE TABLE provider_selections (scope TEXT NOT NULL PRIMARY KEY, provider_id TEXT, model_id TEXT, revision INTEGER NOT NULL)",
	} {
		d.exec(q)
	}
	for id, record := range map[string]string{
		"openai":  `{"displayName":"OpenAI","enabled":true,"credential":"sk-secret"}`,
		"off":     `{"displayName":"Switched off","enabled":false}`,
		"strange": `not json`,
		dimOwn:    `{"displayName":"My relay","credential":"sk-secret"}`,
	} {
		d.exec("INSERT INTO providers VALUES (?, 1, ?)", id, record)
	}
	const limits = `"capabilities":{"contextWindow":1000,"maxOutputTokens":100}`
	for i, m := range [][4]string{
		{"openai", "default", "gpt-5.2", `{"displayName":"GPT-5.2",` + limits + `,"metadata":{"reasoning":{"supported":true,"effortOptions":["none","low","high"],"defaultEnabled":false,"effort":"high"}}}`},
		{"openai", "default", "gpt-old", `{` + limits + `}`},
		{"openai", "default", "hidden", `{` + limits + `}`},
		{"off", "default", "nobody", `{` + limits + `}`},
		{"gone", "default", "nobody", `{` + limits + `}`},
		{dimOwn, "default", "bare", `{"displayName":"bare"}`},
		{dimOwn, "default", "deep-3", `{"displayName":"deep-3"}`},
		{dimOwn, "override", "deep-3", `{` + limits + `}`},
		{dimOwn, "user", "team/think", `{"displayName":"Think",` + limits + `,"metadata":{"reasoning":{"supported":true,"effortOptions":["low","high"],"defaultEnabled":true,"effort":"high"}}}`},
	} {
		d.exec("INSERT INTO provider_models VALUES (?, ?, ?, ?, ?)", m[0], m[1], m[2], i, m[3])
	}
	d.exec(`INSERT INTO provider_model_state VALUES ('openai', 'disabledModelIds', 0, '"hidden"')`)
	d.exec("INSERT INTO provider_selections VALUES ('global', ?, 'team/think', 1)", dimOwn)
}

func TestDimModels(t *testing.T) {
	d := newDimDB(t)
	if got := DimModels(d.path); len(got) != 0 {
		t.Fatalf("a Dim that keeps no list: %+v", got)
	}
	if got := DimStartModel(d.path); got != "" {
		t.Fatalf("starts on %q", got)
	}
	d.list()
	var got []string
	for _, m := range DimModels(d.path) {
		got = append(got, fmt.Sprintf("%s|%s|%s|%s|%s|%s|%s", m.ID, m.Provider, m.Model, m.ProviderName, m.Label, strings.Join(m.Efforts, ","), m.DefaultEffort))
	}
	want := []string{
		"My-relay/deep-3|" + dimOwn + "|deep-3|My relay|||",
		"My-relay/team/think|" + dimOwn + "|team/think|My relay|Think|low,high|high",
		"openai/gpt-5.2|openai|gpt-5.2|OpenAI|GPT-5.2|none,low,high|",
		"openai/gpt-old|openai|gpt-old|OpenAI|||",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("models\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if got := DimStartModel(d.path); got != "My-relay/team/think" {
		t.Errorf("starts on %q", got)
	}
	// Two providers of one name can't be told apart by it.
	d.exec("INSERT INTO providers VALUES ('99999999-f7ce-475c-8ea3-36a20b441f59', 1, '{\"displayName\":\"my relay\"}')")
	if got := DimStartModel(d.path); got != dimOwn+"/team/think" {
		t.Errorf("with a namesake: %q", got)
	}
}

// A session is opened in a new window for another model: its chat has the
// model and the level from then on, before anything is said.
func TestDimHistoryModelSwitch(t *testing.T) {
	d := newDimDB(t)
	d.list()
	d.session(dimFixture{ID: dimSession, Updated: 1, Cwd: "/w", Head: 9})
	configured := func(seq int, provider, model, config string) {
		d.event(dimSession, dimEvent(seq, seq, "context/configured", fmt.Sprint("c", seq),
			`{"settings":{"systemPrompt":"SECRET","providerId":"`+provider+`","modelId":"`+model+`","config":`+config+`}}`))
	}
	dir := t.TempDir()
	// what the chat's header shows, and how many switches it was told of
	shown := func(want string, switches int) {
		t.Helper()
		file, ok := DimHistoryCopy(dimSession, d.path, dir)
		if !ok {
			t.Fatal("no copy")
		}
		copied := dimRead1(t, file)
		if strings.Contains(string(copied), "SECRET") {
			t.Error("the system prompt is in the copy")
		}
		if n := strings.Count(string(copied), `"model_switched"`); n != switches {
			t.Errorf("%d switches, want %d:\n%s", n, switches, copied)
		}
		s, err := ReadAgentSettings(copied)
		if err != nil {
			t.Fatal(err)
		}
		or := func(p *string) string {
			if p == nil {
				return "-"
			}
			return *p
		}
		if got := or(s.Provider) + " " + or(s.Model) + " " + or(s.Effort); got != want {
			t.Errorf("shown %q, want %q", got, want)
		}
	}
	configured(1, "openai", "gpt-5.2", `{"reasoning":{"effort":"low"}}`)
	d.event(dimSession, dimEvent(2, 2, "input/message", "in", `{"user":{"content":[{"type":"text","text":"hi"}]}}`))
	d.event(dimSession, dimEvent(3, 3, "input/applied", "ap", `{"input_id":"in"}`))
	d.event(dimSession, dimEvent(4, 4, "model/call", "m", `{"request":{"providerId":"openai","modelId":"gpt-5.2","config":{"reasoning":{"effort":"low"}}}}`))
	d.event(dimSession, dimEvent(5, 5, "step/text", "w1", `{"delta":"Hello"}`))
	shown("openai gpt-5.2 low", 1)
	configured(6, "openai", "gpt-5.2", `{"reasoning":{"effort":"low"}}`) // opened again, as it was
	shown("openai gpt-5.2 low", 1)
	if m, e := DimSessionModel(dimSession, d.path); m != "openai/gpt-5.2" || e != "low" {
		t.Errorf("session is on %q %q", m, e)
	}
	configured(7, dimOwn, "team/think", `{}`)
	if m, e := DimSessionModel(dimSession, d.path); m != "My-relay/team/think" || e != "" {
		t.Errorf("session went to %q %q", m, e)
	}
	shown("My-relay team/think -", 2)
	d.event(dimSession, dimEvent(8, 8, "model/call", "m2", `{"request":{"providerId":"`+dimOwn+`","modelId":"team/think","config":{}}}`))
	d.event(dimSession, dimEvent(9, 9, "step/text", "w2", `{"delta":"Hi again"}`))
	shown("My-relay team/think -", 2)
}
