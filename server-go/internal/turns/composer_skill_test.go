package turns

import (
	"bytes"
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/routetest"
	"github.com/yetone/alma/server-go/internal/skills"
	"github.com/yetone/alma/server-go/internal/turnprep"
)

type chipBridge struct{}

func (chipBridge) SkillsEnv(context.Context) (string, error)                       { return "", nil }
func (chipBridge) SkillsRemoteScan(context.Context, string, string) ([]any, error) { return nil, nil }
func (chipBridge) SkillsEffect(context.Context, *jsonx.Object) error               { return nil }

// 走真实的技能目录、提示词组装和模型序列化，只把最后的模型换成本地 HTTP 替身。
func TestComposerSkillModelRequest(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "alma", "skills", "pdf")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: pdf\ndescription: Read documents\n---\nSYNTHETIC-PDF-BODY\n"), 0600); err != nil {
		t.Fatal(err)
	}
	db := routetest.DB(t, `CREATE TABLE skills (id TEXT PRIMARY KEY, path TEXT NOT NULL, enabled INTEGER NOT NULL DEFAULT 1, sort_order INTEGER NOT NULL DEFAULT 0, updated_at TEXT NOT NULL);
        CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT NOT NULL);
        CREATE TABLE workspaces (id TEXT PRIMARY KEY, path TEXT NOT NULL, remote_host_id TEXT);
        CREATE TABLE chat_messages (id TEXT PRIMARY KEY, thread_id TEXT, timestamp INTEGER, metadata TEXT);`)
	svc := &skills.Service{DB: func() *sql.DB { return db }, Bridge: chipBridge{}, Home: func() (string, error) { return home, nil }}
	list, err := svc.TurnSkills(t.Context(), "")
	if err != nil || len(list) != 1 {
		t.Fatalf("skills %v: %v", list, err)
	}
	id := list[0].Val("id").(string)
	const text = "请用 <pdf> 检查 <pdf>，费用 $19.99，变量 $HOME"
	chip := jsonx.NewObject()
	chip.Set("id", id)
	chip.Set("name", "pdf")
	in := turnprep.SkillsBodyInputs{ThreadID: "t1", RawUserText: text, NoToolModel: true, SlashSelectedSkills: []any{chip, chip}, Enabled: []turnprep.OfferedSkill{{ID: id, Name: "pdf", Offered: true}}}
	body := turnprep.SkillsBody(in)
	if body.Why != "" {
		t.Fatal(body.Why)
	}
	w := httptest.NewRecorder()
	svc.ServeTurn(w, httptest.NewRequest(http.MethodPost, skills.TurnPath, bytes.NewReader(jsonx.Marshal(body.Value))))
	prompt := parseObj(t, `{"prompt":{"result":{"systemPrompt":"BASE","dynamicContext":""}},"project":{"result":""},"refs":{"result":""}}`)
	prompt.Set("skills", parseObj(t, w.Body.String()))
	head, why := turnprep.ComposeHead(prompt, parseObj(t, `{"result":{"prompt":""}}`))
	if why != "" {
		t.Fatalf("%s: %s", why, w.Body.String())
	}
	l := &llm{script: []func(http.ResponseWriter, http.Flusher){sse(chunk(`{"role":"assistant","content":"ok"}`, ""), chunk(`{}`, "stop"), usageChunk)}}
	_, fin := startTurn(t, l, newFakeBridge(), &fakeThreads{}, func(p map[string]any) {
		p["systemPrompt"] = head.SystemPrompt
		p["modelMessages"] = []any{map[string]any{"role": "user", "content": text}}
		p["turnContexts"] = &nodebridge.TurnContextsWire{UserIDs: []string{"u1"}, Once: head.Once}
	})
	if fin.Error != nil || len(l.bodies) != 1 || strings.Count(l.bodies[0], "SYNTHETIC-PDF-BODY") != 1 || !strings.Contains(l.bodies[0], "$HOME") || strings.Contains(head.SystemPrompt, "SYNTHETIC-PDF-BODY") {
		t.Fatalf("finish %v, requests %q", fin.Error, l.bodies)
	}
}
