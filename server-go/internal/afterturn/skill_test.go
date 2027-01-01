package afterturn

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/server-go/internal/store"
)

func TestSkillGate(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), store.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT);
		CREATE TABLE chat_threads (id TEXT PRIMARY KEY, is_incognito INTEGER, metadata TEXT,
			is_favorited INTEGER DEFAULT 0, favorite_pinned_order INTEGER);
		CREATE TABLE chat_messages (id TEXT PRIMARY KEY, thread_id TEXT, message TEXT, metadata TEXT)`); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	settings := func(s string) {
		exec(`DELETE FROM app_settings`)
		if s != "" {
			exec(`INSERT INTO app_settings VALUES ('default', ?)`, s)
		}
	}
	msg := func(id, thread, message string, meta any) {
		exec(`INSERT INTO chat_messages VALUES (?, ?, ?, ?)`, id, thread, message, meta)
	}
	// Five tool calls as AI SDK 5 stores them, one of them the legacy form,
	// between parts that are not tool calls.
	five := `{"role":"assistant","parts":[{"type":"step-start"},` +
		`{"type":"tool-Bash","toolCallId":"c1","state":"output-available","input":{},"output":"a"},` +
		`{"type":"tool-Read","toolCallId":"c2","state":"output-error","input":{},"errorText":"e"},` +
		`{"type":"dynamic-tool","toolName":"mcp_x","toolCallId":"c3","state":"output-available","input":{},"output":"b"},` +
		`{"type":"tool-invocation","toolInvocation":{"toolName":"Grep"}},` +
		`{"type":"tool-Bash","toolCallId":"c4","state":"input-available","input":{}},` +
		`{"type":"text","text":"x"},{"type":"reasoning","text":"r"},{"type":7},"tool-y",3,null]}`
	two := `{"role":"assistant","parts":[{"type":"tool-Bash","toolCallId":"c5","state":"output-available","input":{},"output":"a"},{"type":"tool-Write","toolCallId":"c6","state":"output-available","input":{},"output":"b"}]}`

	exec(`INSERT INTO chat_threads (id, is_incognito) VALUES ('t0', 0), ('t5', 0), ('inc', 1), ('dedup', 0), ('back', 0), ('odd', 0)`)
	exec(`INSERT INTO chat_threads (id, metadata, is_favorited, favorite_pinned_order) VALUES
		('hidden', '{"personalRun":{"kind":"dispatch"}}', 0, NULL),
		('favorite', '{"personalRun":{"kind":"dispatch"}}', 1, NULL),
		('pinned', '{"personalRun":{"kind":"dispatch"}}', 0, 0),
		('inbound', '{"personalRun":{"kind":"inbound"}}', 0, NULL)`)
	for _, id := range []string{"hidden", "favorite", "pinned", "inbound"} {
		msg(id, id, five, nil)
	}
	msg("a", "t0", `{"role":"user","parts":[{"type":"text","text":"hi"},{"type":"source-url"}]}`, nil)
	msg("b", "t5", five, `{"skillExtractionAnalyzed":false,"skillExtractionToolCallCount":9}`)
	msg("c", "inc", five, nil)
	msg("d", "dedup", five, `{"skillExtractionAnalyzed":true,"skillExtractionToolCallCount":3}`)
	msg("e", "dedup", five, nil)
	// 12 calls, 7 at the last analysis: 5 new, and a re-analysis needs
	// max(min, 7) — the thread doubling its calls, not min more.
	msg("g", "back", five, `{"skillExtractionAnalyzed":true,"skillExtractionToolCallCount":7}`)
	msg("h", "back", five, nil)
	msg("i", "back", two, nil)
	msg("f", "odd", `{"role":"user","parts":{"0":{"type":"tool-Bash"}}}`, nil)

	cases := []struct {
		settings, thread string
		pass             bool
		why              string
	}{
		{"", "t0", false, ""},
		{"not json", "t5", true, "analysis"},
		{`{"skillExtraction":{"enabled":0}}`, "t5", false, ""},
		{`{"skillExtraction":{"enabled":null,"minToolCalls":5}}`, "t5", true, "analysis"},
		{`{"skillExtraction":{"minToolCalls":6}}`, "t5", false, ""},
		{`{"skillExtraction":{"minToolCalls":"5"}}`, "t5", true, "settings"},
		{"", "inc", false, ""},
		{"", "hidden", false, ""},
		{`{"skillExtraction":{"autoSave":true}}`, "hidden", true, "analysis"},
		{`{"skillExtraction":{"autoSave":"true"}}`, "hidden", false, ""},
		{"", "favorite", true, "analysis"},
		{"", "pinned", true, "analysis"},
		{"", "inbound", true, "analysis"},
		{"", "missing", false, ""},
		{`{"skillExtraction":{"minToolCalls":0}}`, "missing", true, "analysis"},
		// 10 calls, 3 at the last analysis: 7 new >= max(5, 3).
		{"", "dedup", true, "analysis"},
		// 7 new < 8.
		{`{"skillExtraction":{"minToolCalls":8}}`, "dedup", false, ""},
		// 5 new < max(5, 7).
		{"", "back", false, ""},
		{`{"skillExtraction":{"minToolCalls":2}}`, "back", false, ""},
		{"", "odd", true, "messages"},
	}
	for _, c := range cases {
		settings(c.settings)
		pass, why := skillGate(ctx, db, c.thread)
		if pass != c.pass || why != c.why {
			t.Errorf("settings %q thread %s: pass=%v why=%q, want %v %q", c.settings, c.thread, pass, why, c.pass, c.why)
		}
	}
}

func TestJSNum(t *testing.T) {
	for f, want := range map[float64]string{0: "0", 5: "5", -3: "-3", 2.5: "2.5", 1e21: "1e+21"} {
		if got := jsNum(f); got != want {
			t.Errorf("jsNum(%v) = %q, want %q", f, got, want)
		}
	}
}
