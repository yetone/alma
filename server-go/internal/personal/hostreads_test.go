package personal

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/store"
)

func TestFinalReplyText(t *testing.T) {
	p := func(s string) []any {
		v, err := jsonx.Parse([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return v.([]any)
	}
	for in, want := range map[string]string{
		`[]`: ``,
		`[{"type":"text","text":" a "},{"type":"text","text":"b\n"}]`:                              "a \nb",
		`[{"type":"text","text":"before"},{"type":"tool-Bash"},{"type":"text","text":"after"}]`:    "after",
		`[{"type":"text","text":"before"},{"type":"dynamic-tool"}]`:                                "before",
		`[{"type":"text","text":"x"},{"type":"tool-a"},{"type":"reasoning","text":"r"}]`:           "x",
		`[{"type":"text","text":5},null,"s",[1],{"type":"text","text":"` + "\u00a0y\ufeff" + `"}]`: "y",
		// A run that ends through AttemptCompletion reports its result (X: Xezn_w).
		`[{"type":"text","text":"好的，我来处理。"},{"type":"tool-Bash"},{"type":"tool-AttemptCompletion","input":{"result":"in"},"output":{"result":" Fixed. "}}]`: "Fixed.",
		`[{"type":"text","text":"On it."},{"type":"tool-AttemptCompletion","input":{"result":"Done: 3."}}]`:                                                 "Done: 3.",
		`[{"type":"tool-AttemptCompletion","output":{"result":"Done."}},{"type":"text","text":"More?"}]`:                                                    "Done.\nMore?",
		`[{"type":"text","text":"x"},{"type":"tool-AttemptCompletion","output":{"result":""}}]`:                                                             "x",
	} {
		if got := FinalReplyText(p(in)); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

func TestNodeHostReadsG11(t *testing.T) {
	for _, k := range []string{"ALMA_NODE_GEN_PERSONAL_HOST", "ALMA_NODE_GEN_OWNER", "ALMA_NODE_GEN_REGISTRY"} {
		t.Setenv(k, "")
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, q := range []string{
		`CREATE TABLE chat_threads (id TEXT PRIMARY KEY, model TEXT)`,
		`CREATE TABLE chat_messages (id TEXT PRIMARY KEY, message TEXT)`,
		`CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT NOT NULL)`,
		`INSERT INTO chat_threads VALUES ('t1', 'p:m'), ('t2', NULL), ('t3', '')`,
		`INSERT INTO chat_messages VALUES ('m1', '{"role":"assistant","parts":[{"type":"text","text":"hi"}]}'),
			('m2', '{"role":"user"}'), ('m3', 'null'), ('m4', '{'), ('m5', '{"parts":{"0":1}}')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	var asked []string
	h := &NodeHost{
		DB: func() *sql.DB { return db },
		Call: func(_ context.Context, body any, _ bool) (any, error) {
			asked = append(asked, body.(*jsonx.Object).Val("op").(string))
			return "node", nil
		},
	}
	ctx := context.Background()
	for id, want := range map[string]string{"t1": "p:m", "t2": "", "t3": "", "gone": ""} {
		if got := h.ThreadModel(ctx, id); got != want {
			t.Errorf("model %s: %q", id, got)
		}
	}
	for id, want := range map[string]string{"m1": "hi", "m2": "", "m3": "", "m4": "node", "m5": "", "gone": ""} {
		if got := h.MessageText(ctx, id); got != want {
			t.Errorf("text %s: %q", id, got)
		}
	}
	if got := h.DefaultModel(ctx); got != "" {
		t.Errorf("no settings row: %q", got)
	}
	for raw, want := range map[string]string{
		`{"chat":{"defaultModel":"a:b"}}`: "a:b",
		`{"chat":{"defaultModel":5}}`:     "",
		`{"chat":"x"}`:                    "",
		`[1]`:                             "",
		`{`:                               "",
	} {
		if _, err := db.Exec(`INSERT OR REPLACE INTO app_settings VALUES ('default', ?)`, raw); err != nil {
			t.Fatal(err)
		}
		if got := h.DefaultModel(ctx); got != want {
			t.Errorf("default %s: %q", raw, got)
		}
	}
	h.GenSmallText = func(_ context.Context, system, prompt string, opts SmallTextOptions) (string, bool, bool) {
		model := opts.Model
		switch model {
		case "plugin:x":
			return "", false, false // a model Go does not build
		case "none:x":
			return "", false, true // Node's null
		}
		return system + "|" + prompt + "|" + model, true, true
	}
	if got := h.SmallText(ctx, "s", "p", SmallTextOptions{}); got != "s|p|" {
		t.Errorf("small text: %q", got)
	}
	if got := h.SmallText(ctx, "s", "p", SmallTextOptions{Model: "none:x"}); got != "" {
		t.Errorf("small text null: %q", got)
	}
	if got := h.SmallText(ctx, "s", "p", SmallTextOptions{Model: "plugin:x"}); got != "node" {
		t.Errorf("small text plugin: %q", got)
	}
	if len(asked) != 2 || asked[0] != "messageText" || asked[1] != "smallText" {
		t.Fatalf("asked Node: %v", asked)
	}
	t.Run("quick reply deferred to Node", func(t *testing.T) {
		host := &NodeHost{
			GenSmallText: func(_ context.Context, _, _ string, opts SmallTextOptions) (string, bool, bool) {
				if !opts.QuickReply {
					t.Fatal("lost quick reply in Go")
				}
				return "", false, false
			},
			Call: func(_ context.Context, body any, _ bool) (any, error) {
				if body.(*jsonx.Object).Val("quickReply") != true {
					t.Fatal("lost quick reply on the bridge")
				}
				return "node", nil
			},
		}
		if got := host.SmallText(ctx, "s", "p", SmallTextOptions{QuickReply: true}); got != "node" {
			t.Fatal(got)
		}
	})
	for _, k := range []string{"ALMA_NODE_GEN_PERSONAL_HOST", "ALMA_NODE_GEN_OWNER", "ALMA_NODE_GEN_REGISTRY"} {
		t.Run(k, func(t *testing.T) {
			asked = nil
			t.Setenv(k, "1")
			h.ThreadModel(ctx, "t1")
			h.DefaultModel(ctx)
			h.MessageText(ctx, "m1")
			h.SmallText(ctx, "s", "p", SmallTextOptions{})
			if len(asked) != 4 {
				t.Fatalf("kill switch: %v", asked)
			}
		})
	}
}
