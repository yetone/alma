package turns

import (
	"reflect"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/internal/turnprompt"
)

// The cases of electron/turnContext.test.ts, plus string content and a
// message without a text part.
func tcUser(text string) ai.ModelMessage {
	return ai.ModelMessage{Role: "user", Parts: []ai.ModelPart{ai.TextPart(text)}}
}

func tcAssistant(text string) ai.ModelMessage {
	return ai.ModelMessage{Role: "assistant", Parts: []ai.ModelPart{ai.TextPart(text)}}
}

func TestApplyTurnContext(t *testing.T) {
	m := tcUser("hi")
	applyTurnContext(&m, turnContext{memory: "MEM", dynamic: "DYN"})
	want := []ai.ModelPart{ai.TextPart("[Context: DYN]\n\nMEM"), ai.TextPart("hi")}
	if !reflect.DeepEqual(m.Parts, want) {
		t.Fatalf("parts = %#v", m.Parts)
	}
	s := ai.UserMessage("hi")
	applyTurnContext(&s, turnContext{memory: "MEM", dynamic: "DYN"})
	if s.Content != "[Context: DYN]\n\nMEM\n\nhi" || s.HasParts() {
		t.Fatalf("string content = %q", s.Content)
	}
	img := ai.ModelMessage{Role: "user", Parts: []ai.ModelPart{{Type: "image", Data: "x"}}}
	applyTurnContext(&img, turnContext{dynamic: "D"})
	if len(img.Parts) != 2 || !reflect.DeepEqual(img.Parts[0], ai.TextPart("[Context: D]")) {
		t.Fatalf("no text part: %#v", img.Parts)
	}
	// The part keeps its other fields; the caller's slice is not written.
	orig := []ai.ModelPart{{Type: "text", Text: "a", ProviderOptions: provider.ProviderOptions{"x": nil}}}
	keep := ai.ModelMessage{Role: "user", Parts: orig}
	applyTurnContext(&keep, turnContext{dynamic: "D"})
	if keep.Parts[0].Text != "[Context: D]\n\na" || keep.Parts[0].ProviderOptions == nil || orig[0].Text != "a" {
		t.Fatalf("part = %#v, orig %#v", keep.Parts[0], orig[0])
	}
}

func TestPlaceTurnContexts(t *testing.T) {
	file := "\n\nFILE-BASED MEMORY — FILE"
	fresh := turnContext{memory: "MEM2", dynamic: "date2" + file}

	saved := map[string]turnContext{"u1": {memory: "MEM1", dynamic: "date1"}}
	first := []ai.ModelMessage{tcUser("one")}
	placeTurnContexts(first, []string{"u1"}, saved, fresh, file, nil)
	second := []ai.ModelMessage{tcUser("one"), tcAssistant("ok"), tcUser("two")}
	c, isNew, ok := placeTurnContexts(second, []string{"u1", "u2"}, saved, fresh, file, nil)
	if !reflect.DeepEqual(second[0], first[0]) || c != fresh || !isNew || !ok {
		t.Fatalf("replay: %#v vs %#v; %v %v %v", second[0], first[0], c, isNew, ok)
	}

	cont := []ai.ModelMessage{tcUser("one"), tcAssistant("calling a tool")}
	c, isNew, _ = placeTurnContexts(cont, []string{"u1"}, saved, fresh, file, nil)
	if c != saved["u1"] || isNew || cont[0].Parts[0].Text != "[Context: date1]\n\nMEM1" {
		t.Fatalf("continuing: %v %v %q", c, isNew, cont[0].Parts[0].Text)
	}

	dup := map[string]turnContext{"u1": {memory: "MEM2", dynamic: "date1" + file}}
	c, _, _ = placeTurnContexts([]ai.ModelMessage{tcUser("one"), tcAssistant("ok"), tcUser("two")}, []string{"u1", "u2"}, dup, fresh, file, nil)
	if c != (turnContext{memory: "", dynamic: "date2"}) {
		t.Fatalf("dedupe: %#v", c)
	}

	unknown := []ai.ModelMessage{tcUser("one"), tcAssistant("ok"), tcUser("two")}
	placeTurnContexts(unknown, []string{"u0", "u1", "u2"}, map[string]turnContext{"u1": {dynamic: "date1"}}, fresh, file, nil)
	if !reflect.DeepEqual(unknown[0], tcUser("one")) {
		t.Fatalf("unknown pairing touched the first message: %#v", unknown[0])
	}

	if _, _, ok := placeTurnContexts([]ai.ModelMessage{tcAssistant("x")}, []string{"u1"}, nil, fresh, file, nil); ok {
		t.Fatal("no user message: want Node's null")
	}
}

// The skills picked and the cards of the objects mentioned are said once, and
// again only when they change or the message that said them is gone.
func TestPlaceTurnContextsOnce(t *testing.T) {
	a, a2, r := "<a>\n1\n</a>", "<a>\n1\n2\n</a>", "<r>\nrules\n</r>"
	saved := map[string]turnContext{}
	ask := func(id string, ids []string, once ...string) string {
		var msgs []ai.ModelMessage
		for range ids {
			msgs = append(msgs, tcUser("q"), tcAssistant("ok"))
		}
		msgs = append(msgs, tcUser("q"))
		c, _, _ := placeTurnContexts(msgs, append(append([]string{}, ids...), id), saved, turnContext{dynamic: "date"}, "", once)
		saved[id] = c
		return c.dynamic
	}
	for _, tc := range []struct {
		name, id string
		earlier  []string
		once     []string
		want     string
	}{
		{"first", "u1", nil, []string{a, r}, "date\n\n" + a + "\n\n" + r},
		{"unchanged", "u2", []string{"u1"}, []string{a, r}, "date"},
		{"one grew", "u3", []string{"u1", "u2"}, []string{a2, r}, "date\n\n" + a2},
		{"back to an older one: the newer one is what stands", "u4", []string{"u1", "u2", "u3"}, []string{a, r}, "date\n\n" + a},
		{"compacted away", "u5", []string{"u4"}, []string{a, r}, "date\n\n" + r},
	} {
		if got := ask(tc.id, tc.earlier, tc.once...); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// What was said once stands until something else of its kind was said after
// it: a note or a list that changed and changed back is said again, while an
// unchanged one is not (X: @ycyc0421).
func TestPlaceTurnContextsScopedCatalog(t *testing.T) {
	oldScope, newScope := strings.Repeat("a", 64), strings.Repeat("b", 64)
	oldBlock := "<other_skills:" + oldScope + ">\n- \"Private\"\n</other_skills>"
	newBlock := "<other_skills:" + newScope + ">\n- \"Public\"\n</other_skills>"
	empty := "<other_skills:" + newScope + ">\n(empty)\n</other_skills>"
	saved := map[string]turnContext{"u1": {dynamic: "day1\n\n" + oldBlock}}
	fresh := turnContext{dynamic: "day2"}

	messages := []ai.ModelMessage{ai.UserMessage("first"), ai.UserMessage("second")}
	c, isNew, _ := placeTurnContexts(messages, []string{"u1", "u2"}, saved, fresh, "", []string{newBlock})
	if !isNew || strings.Contains(messages[0].Content, "Private") ||
		!strings.Contains(messages[1].Content, "<other_skills>\n- \"Public\"") || strings.Contains(messages[1].Content, newScope) {
		t.Fatalf("scoped replay: %#v", messages)
	}
	saved["u2"] = c
	messages = []ai.ModelMessage{ai.UserMessage("first")}
	_, isNew, _ = placeTurnContexts(messages, []string{"u1"}, saved, fresh, "", []string{newBlock})
	if isNew || strings.Contains(messages[0].Content, "Private") || !strings.Contains(messages[0].Content, "Public") {
		t.Fatalf("retry after scope change: %#v", messages)
	}
	messages = []ai.ModelMessage{ai.UserMessage("second"), ai.UserMessage("third")}
	c, _, _ = placeTurnContexts(messages, []string{"u2", "u3"}, saved, fresh, "", []string{empty})
	if !strings.Contains(c.dynamic, empty) || !strings.Contains(messages[1].Content, "<other_skills>\n(empty)") {
		t.Fatalf("cleared catalog: %#v", messages)
	}
	messages = []ai.ModelMessage{ai.UserMessage("new")}
	c, _, _ = placeTurnContexts(messages, []string{"new"}, saved, fresh, "", []string{empty})
	if c != fresh {
		t.Fatalf("empty catalog on a fresh thread: %+v", c)
	}
}

func TestPlaceTurnContextsACPClearOnScopeChange(t *testing.T) {
	old := "<other_skills:acp:" + strings.Repeat("a", 64) + ">\n- \"old\"\n</other_skills>"
	empty := "<other_skills:acp:" + strings.Repeat("b", 64) + ">\n(empty)\n</other_skills>"
	saved := map[string]turnContext{"u1": {dynamic: "first\n\n" + old}}
	for _, ids := range [][]string{{"u1", "u2"}, {"u1"}} {
		var msgs []ai.ModelMessage
		for _, id := range ids {
			msgs = append(msgs, ai.UserMessage(id))
		}
		placeTurnContexts(msgs, ids, saved, turnContext{}, "", []string{empty})
		if !strings.Contains(msgs[len(msgs)-1].Content, "<other_skills>\n(empty)") || strings.Contains(msgs[0].Content, "\"old\"") {
			t.Fatalf("scope change: %#v", msgs)
		}
	}
}

func TestPlaceTurnContextsACPTransientEmpty(t *testing.T) {
	empty := "<other_skills:acp:" + strings.Repeat("a", 64) + ">\n(empty)\n</other_skills>"
	saved := map[string]turnContext{"u1": {dynamic: "first\n\n" + empty}}
	for _, ids := range [][]string{{"u1", "u2"}, {"u2"}} {
		msgs := []ai.ModelMessage{ai.UserMessage("first"), ai.UserMessage("second")}
		c, _, _ := placeTurnContexts(msgs, ids, saved, turnContext{dynamic: "now"}, "", []string{empty})
		if !strings.Contains(msgs[1].Content, "<other_skills>\n(empty)") || c.dynamic != "now" {
			t.Fatalf("ACP needs the latest state even when history is unavailable: %#v", msgs)
		}
	}
}

func TestPlaceTurnContextsRetryRefreshesCatalog(t *testing.T) {
	scope := strings.Repeat("a", 64)
	block := func(rows string) string {
		return "<other_skills:" + scope + ">\n" + rows + "\n</other_skills>"
	}
	a, b := `- "alpha": first description`, `- "beta": private description`
	original := block(a + "\n" + b)
	saved := map[string]turnContext{
		"u1": {memory: "past memory", dynamic: "day1\n\n" + original + "\n\n<facts>earlier facts</facts>"},
		"u2": {memory: "current memory", dynamic: "day2\n\n<facts>current facts</facts>"},
	}
	fresh := turnContext{memory: "fresh", dynamic: "day3"}
	replay := func(catalog, last string) (string, string, bool) {
		msgs := []ai.ModelMessage{ai.UserMessage("first"), ai.UserMessage("second")}
		_, isNew, _ := placeTurnContexts(msgs, []string{"u1", last}, saved, fresh, "", []string{catalog})
		return msgs[0].Content, msgs[1].Content, isNew
	}
	before, current, isNew := replay(original, "u2")
	if isNew || strings.Contains(current, "<other_skills>") {
		t.Fatalf("unchanged retry: %q, %q, isNew=%v", before, current, isNew)
	}
	after, update, isNew := replay(original, "u2")
	if isNew || after != before || update != current {
		t.Fatalf("unchanged retry differed: %q, %q", after, update)
	}
	added := block(a + "\n" + b + "\n" + `- "gamma": new skill`)
	for _, id := range []string{"u2", "new"} {
		after, update, _ = replay(added, id)
		if after != before || !strings.Contains(update, "new skill") {
			t.Errorf("added skill for %s: %q, %q", id, after, update)
		}
	}
	after, update, _ = replay(block(`- "Alpha": updated description`+"\n"+b), "u2")
	if after != before || !strings.Contains(update, "updated description") {
		t.Errorf("updated description: %q, %q", after, update)
	}
	kept := saved["u2"]
	kept.dynamic += "\n\n" + original
	saved["u2"] = kept
	for _, replacement := range []string{a, "(empty)"} {
		after, update, _ = replay(block(replacement), "u2")
		if strings.Contains(after+update, "private description") || !strings.Contains(after, "earlier facts") ||
			!strings.Contains(update, replacement) || !strings.Contains(update, "current facts") ||
			!strings.Contains(update, "current memory") {
			t.Errorf("restricted catalog: %q, %q", after, update)
		}
		after, update, _ = replay(block(replacement), "new")
		if strings.Contains(after+update, "private description") {
			t.Errorf("restricted catalog on a new turn: %q, %q", after, update)
		}
	}
}

func TestPlaceTurnContextsACPRevokedPath(t *testing.T) {
	scope := "acp:" + strings.Repeat("a", 64)
	block := func(rows string) string {
		return "<other_skills:" + scope + ">\n" + rows + "\n</other_skills>"
	}
	oldLine := `- "alpha": Description mentions (read: "decoy")` + "\t" + `(read: "/skills/old (read: &quot;literal&quot;)/SKILL.md")`
	newLine := strings.Replace(oldLine, "/skills/old", "/skills/replacement", 1)
	saved := map[string]turnContext{"u1": {dynamic: "day1\n\n" + block(oldLine)}}
	fresh := turnContext{dynamic: "day2"}
	replay := func(catalog string, ids ...string) []ai.ModelMessage {
		msgs := make([]ai.ModelMessage, len(ids))
		for i, id := range ids {
			msgs[i] = ai.UserMessage(id)
		}
		placeTurnContexts(msgs, ids, saved, fresh, "", []string{catalog})
		return msgs
	}
	initial := replay(block(oldLine), "u1")
	if !strings.Contains(initial[0].Content, "/skills/old") || strings.Contains(initial[0].Content, scope) {
		t.Errorf("initial ACP: %q", initial[0].Content)
	}
	again := replay(block(oldLine), "u1", "u2")
	if !strings.Contains(again[1].Content, "/skills/old") || strings.Contains(again[0].Content, "/skills/old") {
		t.Fatalf("bounded replay needs the current catalog on the last user message: %#v", again)
	}
	added := replay(block(oldLine+"\n"+`- "beta"`+"\t"+`(read: "/beta/SKILL.md")`), "u1", "u2")
	if strings.Contains(added[0].Content, "/skills/old") || !strings.Contains(added[1].Content, "/skills/old") || !strings.Contains(added[1].Content, "/beta/SKILL.md") {
		t.Errorf("bounded ACP replay has the wrong paths: %#v", added)
	}
	for _, ids := range [][]string{{"u1", "u2"}, {"u1"}} {
		replaced := replay(block(newLine), ids...)
		if strings.Contains(replaced[0].Content, "/skills/old") ||
			!strings.Contains(replaced[len(replaced)-1].Content, "/skills/replacement") {
			t.Errorf("replaced ACP path: %#v", replaced)
		}
	}
	saved["u1"] = turnContext{dynamic: "day1\n\n" + block(`- "alpha": /skills/old (read: missing quote)`)}
	unparseable := replay(block(newLine), "u1", "u2")
	if strings.Contains(unparseable[0].Content, "/skills/old") {
		t.Errorf("unverifiable ACP path was replayed: %q", unparseable[0].Content)
	}
}

func TestPlaceTurnContextsFileMemoryStands(t *testing.T) {
	mem := func(day, notes string) string {
		return "\n\nFILE-BASED MEMORY — Today is " + day + ".\n\n" + notes
	}
	a, b := mem("Monday", "- deploy to blue"), mem("Monday", "- deploy to green")
	longer := a + "\n- ask before pushing"
	nextDay := mem("Tuesday", "- deploy to blue")
	plain := "\n\nMEMORY — What you remember from earlier conversations:\n- blue"
	thread, tags := "\n\nTHREAD ID - t1", "\n\n<active_tasks>\nx\n</active_tasks>"
	for _, tc := range []struct {
		name    string
		earlier []string
		file    string
		said    bool // again, in this turn
	}{
		{"never said", []string{"date"}, a, true},
		{"unchanged", []string{"date" + a, "date"}, a, false},
		{"unchanged, other sections behind it", []string{"date" + a + thread + tags}, a, false},
		{"unchanged, a once block behind it", []string{"date" + a + tags}, a, false},
		{"changed", []string{"date" + a}, b, true},
		{"changed and changed back", []string{"date" + a, "date" + b}, a, true},
		{"back, then unchanged", []string{"date" + a, "date" + b, "date" + a, "date"}, a, false},
		{"twice unchanged, then the other", []string{"date" + a, "date", "date" + b, "date"}, a, true},
		{"a new day", []string{"date" + a}, nextDay, true},
		{"one line fewer", []string{"date" + longer}, a, true},
		{"the copies were compacted away", []string{"date"}, a, true},
		{"plain chat memory, unchanged", []string{"date" + plain}, plain, false},
		{"another kind of memory said later", []string{"date" + a, "date" + plain}, a, false},
	} {
		var msgs []ai.ModelMessage
		var ids []string
		saved := map[string]turnContext{}
		for i, d := range tc.earlier {
			id := string(rune('a' + i))
			ids, saved[id] = append(ids, id), turnContext{dynamic: d}
			msgs = append(msgs, tcUser("q"), tcAssistant("ok"))
		}
		c, _, _ := placeTurnContexts(append(msgs, tcUser("q")), append(ids, "now"), saved, turnContext{dynamic: "date" + tc.file + thread}, tc.file, nil)
		want := "date" + thread
		if tc.said {
			want = "date" + tc.file + thread
		}
		if c.dynamic != want {
			t.Errorf("%s: %q, want %q", tc.name, c.dynamic, want)
		}
	}
}

// The task list rides once until it changes; that none is left is said only
// to a history that names some (X: @ycyc0421).
func TestPlaceTurnContextsTasks(t *testing.T) {
	list := func(s string) string { return "<active_tasks>\nACTIVE TASKS — " + s + "\n</active_tasks>" }
	one, two, none := list("1. ship"), list("1. ship\n2. reply"), turnprompt.NoTasksBlock
	for _, tc := range []struct {
		name    string
		earlier []string
		block   string
		said    bool
	}{
		{"a fresh chat without tasks", nil, none, false},
		{"never any", []string{"date", "date"}, none, false},
		{"the first list", []string{"date"}, one, true},
		{"unchanged", []string{"date\n\n" + one, "date"}, one, false},
		{"one more", []string{"date\n\n" + one}, two, true},
		{"back to one", []string{"date\n\n" + one, "date\n\n" + two}, one, true},
		{"all done", []string{"date\n\n" + one, "date"}, none, true},
		{"all done, said", []string{"date\n\n" + one, "date\n\n" + none, "date"}, none, false},
		{"all done after the old inline list", []string{"date\n\nACTIVE TASKS — 1. ship\n\nTHREAD ID - t1"}, none, true},
		{"the list was compacted away", []string{"date"}, one, true},
	} {
		var msgs []ai.ModelMessage
		var ids []string
		saved := map[string]turnContext{}
		for i, d := range tc.earlier {
			id := string(rune('a' + i))
			ids, saved[id] = append(ids, id), turnContext{dynamic: d}
			msgs = append(msgs, tcUser("q"), tcAssistant("ok"))
		}
		c, _, _ := placeTurnContexts(append(msgs, tcUser("q")), append(ids, "now"), saved, turnContext{dynamic: "date"}, "", []string{tc.block})
		want := "date"
		if tc.said {
			want += "\n\n" + tc.block
		}
		if c.dynamic != want {
			t.Errorf("%s: %q, want %q", tc.name, c.dynamic, want)
		}
	}
}

func TestTurnContextsChildEnv(t *testing.T) {
	for _, tc := range []struct {
		key  string
		want bool
	}{{"", true}, {"ALMA_NODE_GEN_TURN_CONTEXTS", false}, {"ALMA_NODE_GEN_OWNER", false}, {"ALMA_NODE_GEN_REGISTRY", false}} {
		if tc.key != "" {
			t.Setenv(tc.key, "1")
		}
		env := TurnContextsChildEnv([]string{"A=1", TurnContextsEnv + "=1"}, true)
		got := len(env) == 2 && env[1] == TurnContextsEnv+"=1"
		if got != tc.want || env[0] != "A=1" {
			t.Fatalf("%s: env %v", tc.key, env)
		}
		if tc.key != "" {
			t.Setenv(tc.key, "")
		}
	}
	if env := TurnContextsChildEnv(nil, false); len(env) != 0 {
		t.Fatalf("no go turns: %v", env)
	}
}
