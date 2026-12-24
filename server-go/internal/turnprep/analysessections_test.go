package turnprep

import (
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func aMsg(t *testing.T, role string, texts ...string) *jsonx.Object {
	t.Helper()
	m := jsonx.NewObject()
	m.Set("role", role)
	parts := []any{}
	for _, s := range texts {
		p := jsonx.NewObject()
		p.Set("type", "text")
		p.Set("text", s)
		parts = append(parts, p)
	}
	m.Set("parts", parts)
	return m
}

func aSkill(id, name, desc string) *jsonx.Object {
	o := jsonx.NewObject()
	o.Set("id", id)
	o.Set("name", name)
	o.Set("description", desc)
	o.Set("enabled", true)
	return o
}

func sections(t *testing.T, in AnalysesInputs) string {
	t.Helper()
	out, why := AnalysesSections(in)
	if why != "" {
		t.Fatalf("why: %s", why)
	}
	return string(jsonx.Marshal(out))
}

func TestAnalysesSectionsAutoTools(t *testing.T) {
	in := AnalysesInputs{
		ThreadID:  "t1",
		Messages:  []*jsonx.Object{aMsg(t, "user", "first"), aMsg(t, "assistant", "reply"), aMsg(t, "user", "hello", "there")},
		ToolKeys:  []any{AutoToolSelection},
		MCP:       []AnalysisMCPTool{{ID: "fs__read", Name: "read", Description: "", ServerName: "fs"}},
		ToolModel: "openai:gpt-4o-mini", MemoryToolModel: "openai:gpt-4o-mini",
		DefaultSelection: "manual", RelayConnected: true,
	}
	want := `{"tools":{"message":"hello\nthere","context":[{"role":"user","text":"first"},{"role":"assistant","text":"reply"}],` +
		`"mcpTools":[{"id":"fs__read","name":"read","description":"read","serverName":"fs"}],"model":"openai:gpt-4o-mini","relayConnected":true},` +
		`"memory":{"message":"hello\nthere","threadId":"t1","toolModel":"openai:gpt-4o-mini"}}`
	if got := sections(t, in); got != want {
		t.Fatalf("\n got  %s\n want %s", got, want)
	}
}

func TestAnalysesSectionsSkills(t *testing.T) {
	in := AnalysesInputs{
		ThreadID: "t1", HasThread: true,
		Messages:  []*jsonx.Object{aMsg(t, "user", "make slides")},
		Skills:    []*jsonx.Object{aSkill("s1", "slides", "Make decks")},
		ToolModel: "anthropic:claude-haiku",
	}
	want := `{"memory":{"message":"make slides","threadId":"t1"},` +
		`"skills":{"message":"make slides","skills":[{"id":"s1","name":"slides","description":"Make decks"}],"context":[],"model":"anthropic:claude-haiku"}}`
	if got := sections(t, in); got != want {
		t.Fatalf("\n got  %s\n want %s", got, want)
	}
	// The thread's own list, or a default other than auto: no skills section.
	in.ThreadSkillIDs = []any{"s1"}
	if got := sections(t, in); strings.Contains(got, `"skills"`) {
		t.Fatalf("explicit skillIds: %s", got)
	}
	in.ThreadSkillIDs = AutoSkillSelection
	in.DefaultSelection = "none"
	if got := sections(t, in); !strings.Contains(got, `"skills":{`) {
		t.Fatalf("thread auto beats the default: %s", got)
	}
	in.ThreadSkillIDs, in.DefaultSelection = nil, 3 // a non-string default is not 'auto'
	if got := sections(t, in); strings.Contains(got, `"skills"`) {
		t.Fatalf("non-string default: %s", got)
	}
}

func TestAnalysesSectionsGates(t *testing.T) {
	base := func() AnalysesInputs {
		return AnalysesInputs{
			ThreadID: "t1", HasThread: true,
			Messages:  []*jsonx.Object{aMsg(t, "user", "hi")},
			ToolKeys:  []any{AutoToolSelection},
			Skills:    []*jsonx.Object{aSkill("s1", "slides", "d")},
			ToolModel: "openai:m",
		}
	}
	keys := func(in AnalysesInputs) string {
		out, why := AnalysesSections(in)
		if why != "" {
			return "why"
		}
		return strings.Join(out.Keys(), ",")
	}
	if k := keys(base()); k != "tools,memory,skills" {
		t.Fatalf("base: %s", k)
	}
	in := base()
	in.Cron = true
	if k := keys(in); k != "memory" {
		t.Fatalf("cron: %s", k)
	}
	in = base()
	in.Source, in.HasSource = "background-resume", true
	if k := keys(in); k != "memory" {
		t.Fatalf("background-resume: %s", k)
	}
	in = base()
	in.Source, in.HasSource = "desktop", true
	if k := keys(in); k != "tools,memory,skills" {
		t.Fatalf("other source: %s", k)
	}
	for _, m := range []string{"plugin:p:x:m", "", "nocolon", ":m"} {
		in = base()
		in.ToolModel = m
		if k := keys(in); k != "memory" {
			t.Fatalf("model %q: %s", m, k)
		}
	}
	in = base()
	in.ToolKeys = []any{AutoToolSelection, "x"}
	if k := keys(in); k != "memory,skills" {
		t.Fatalf("hand-picked tools: %s", k)
	}
	in = base()
	in.Messages = []*jsonx.Object{aMsg(t, "user", "  ")}
	if k := keys(in); k != "" {
		t.Fatalf("blank text: %s", k)
	}
	in = base()
	in.Messages = nil
	if k := keys(in); k != "" {
		t.Fatalf("no user message: %s", k)
	}
	// A tool model Go cannot resolve matters only when a section needs it.
	in = base()
	in.ToolModelWhy = "plugin providers"
	if k := keys(in); k != "why" {
		t.Fatalf("unresolved, needed: %s", k)
	}
	in.ToolKeys, in.Skills = nil, nil
	if k := keys(in); k != "memory" {
		t.Fatalf("unresolved, unneeded: %s", k)
	}
	in.MemoryToolModelWhy = "x"
	if k := keys(in); k != "why" {
		t.Fatalf("memory model unresolved: %s", k)
	}
}

func TestAnalysesSectionsMemoryUser(t *testing.T) {
	user := func(text string, m *ChannelMapping) any {
		out, why := AnalysesSections(AnalysesInputs{ThreadID: "t", Messages: []*jsonx.Object{aMsg(t, "user", text)}, Mapping: m})
		if why != "" {
			t.Fatal(why)
		}
		mem, _ := jsonx.AsObject(out.Val("memory"))
		v, present := mem.Get("userId")
		if !present {
			return "<absent>"
		}
		return v
	}
	cases := []struct {
		text string
		m    *ChannelMapping
		want any
	}{
		{"hi", nil, "<absent>"},
		{"[id:42] hi [id:7]", nil, "telegram:42"},
		{"hi", &ChannelMapping{"discord", "u1"}, "discord:u1"},
		{"[id:9] hi", &ChannelMapping{"discord", "u1"}, "discord:9"},
		{"[id:9] hi", &ChannelMapping{"", "u1"}, "telegram:9"},
		{"[id:] hi", nil, "<absent>"},
	}
	for _, c := range cases {
		if got := user(c.text, c.m); got != c.want {
			t.Errorf("%q %v: got %v want %v", c.text, c.m, got, c.want)
		}
	}
}

func TestAnalysesSectionsContext(t *testing.T) {
	long := strings.Repeat("a", 600)
	in := AnalysesInputs{ThreadID: "t", ToolKeys: []any{AutoToolSelection}, ToolModel: "o:m",
		Messages: []*jsonx.Object{aMsg(t, "user", "zero"), aMsg(t, "system", "sys"), aMsg(t, "assistant", long), aMsg(t, "assistant", "  "), aMsg(t, "user", "now")}}
	out, why := AnalysesSections(in)
	if why != "" {
		t.Fatal(why)
	}
	tools, _ := jsonx.AsObject(out.Val("tools"))
	ctx := string(jsonx.Marshal(tools.Val("context")))
	// Only the two messages before the user's: the long one cut at 500,
	// the blank one dropped.
	if want := `[{"role":"assistant","text":"` + strings.Repeat("a", 500) + `"}]`; ctx != want {
		t.Fatalf("context %s", ctx)
	}
	// A cut that splits a pair defers.
	in.Messages[2] = aMsg(t, "assistant", strings.Repeat("a", 499)+"😀")
	if _, why := AnalysesSections(in); why == "" {
		t.Fatal("a cut pair answered")
	}
	// A null part in a context message: Node throws.
	in.Messages[2] = aMsg(t, "assistant")
	in.Messages[2].Set("parts", []any{nil})
	if _, why := AnalysesSections(in); why == "" {
		t.Fatal("a null part answered")
	}
}

func TestAnalysesPersistedPrompt(t *testing.T) {
	user := aMsg(t, "user", "hello")
	user.Set("id", "u1")
	in := AnalysesInputs{ThreadID: "t", Messages: []*jsonx.Object{user}}
	if got := sections(t, in); got != `{"memory":{"message":"hello","threadId":"t","userMessageId":"u1"}}` {
		t.Fatal(got)
	}
	in.NoUser = true
	if got := sections(t, in); !strings.Contains(got, `"recallOnly":true`) {
		t.Fatal(got)
	}
	in.Cron = true
	if got := sections(t, in); strings.Contains(got, "userMessageId") {
		t.Fatal(got)
	}
}
