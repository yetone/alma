package turns

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/provider"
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
	fresh, file := turnContext{memory: "MEM2", dynamic: "date2 FILE"}, "FILE"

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

	dup := map[string]turnContext{"u1": {memory: "MEM2", dynamic: "date1 FILE"}}
	c, _, _ = placeTurnContexts([]ai.ModelMessage{tcUser("one"), tcAssistant("ok"), tcUser("two")}, []string{"u1", "u2"}, dup, fresh, file, nil)
	if c != (turnContext{memory: "", dynamic: "date2 "}) {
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

// File memory is a current state: consecutive identical blocks are said once,
// a changed block is said again, and returning to an earlier block is a change
// too. Turns without a block (it was unchanged) are skipped; if compaction
// dropped every visible copy, the block comes back.
func TestPlaceTurnContextsFileMemory(t *testing.T) {
	block := func(pref string) string {
		return "\n\nFILE-BASED MEMORY — Your persistent memory across sessions. Read these to remember context. Write to ~/.config/alma/memory/2026-12-29.md for today's notes, and update ~/.config/alma/MEMORY.md for long-term memories.\n\n## Long-term Memory (/home/u/.config/alma/MEMORY.md)\nLanguage = " + pref
	}
	plain := func(pref string) string {
		return "\n\nMEMORY — What you remember from earlier conversations:\n\n## Long-term Memory (/home/u/.config/alma/MEMORY.md)\nLanguage = " + pref
	}
	// ask places a turn whose fresh dynamic carries the file-memory block.
	ask := func(saved map[string]turnContext, id string, ids []string, fm string) string {
		var msgs []ai.ModelMessage
		for range ids {
			msgs = append(msgs, tcUser("q"), tcAssistant("ok"))
		}
		msgs = append(msgs, tcUser("q"))
		c, _, _ := placeTurnContexts(msgs, append(append([]string{}, ids...), id), saved, turnContext{dynamic: "<reminder>date</reminder>" + fm}, fm, nil)
		saved[id] = c
		return c.dynamic
	}
	for _, tc := range []struct {
		name  string
		prefs []string
		want  []bool
	}{
		{"A → A → B", []string{"A", "A", "B"}, []bool{true, false, true}},
		{"A → B → A", []string{"A", "B", "A"}, []bool{true, true, true}},
		{"A → A → B → A", []string{"A", "A", "B", "A"}, []bool{true, false, true, true}},
	} {
		saved := map[string]turnContext{}
		var ids []string
		for i, pref := range tc.prefs {
			id := fmt.Sprintf("u%d", i+1)
			got := ask(saved, id, ids, block(pref))
			ids = append(ids, id)
			has := strings.Contains(got, "FILE-BASED MEMORY")
			if has != tc.want[i] {
				t.Errorf("%s turn %d: contains file memory = %t, want %t (%q)", tc.name, i+1, has, tc.want[i], got)
			}
		}
	}
	// Compaction dropped the turn that carried the block; u2 carried none.
	{
		saved := map[string]turnContext{}
		ask(saved, "u1", nil, block("A"))
		ask(saved, "u2", []string{"u1"}, block("A"))
		if got := ask(saved, "u3", []string{"u2"}, block("A")); !strings.Contains(got, "FILE-BASED MEMORY") {
			t.Errorf("compacted away: %q", got)
		}
	}
	// A new day changes the header, so the block is sent again.
	{
		saved := map[string]turnContext{}
		yesterday := strings.Replace(block("A"), "2026-12-29", "2026-12-28", 1)
		ask(saved, "u1", nil, yesterday)
		if got := ask(saved, "u2", []string{"u1"}, block("A")); !strings.Contains(got, "2026-12-29") {
			t.Errorf("new day's block omitted: %q", got)
		}
	}
	// A shorter block is not the same as a longer one that contains it.
	{
		saved := map[string]turnContext{}
		ask(saved, "u1", nil, block("A")+"\nExtra line")
		if got := ask(saved, "u2", []string{"u1"}, block("A")); !strings.Contains(got, "FILE-BASED MEMORY") {
			t.Errorf("shorter block treated as unchanged: %q", got)
		}
	}
	// A block from another source (plain chat) is not this block.
	{
		saved := map[string]turnContext{}
		ask(saved, "u1", nil, block("A"))
		ask(saved, "u2", []string{"u1"}, plain("B"))
		if got := ask(saved, "u3", []string{"u1", "u2"}, block("A")); !strings.Contains(got, "FILE-BASED MEMORY") {
			t.Errorf("another source suppressed the block: %q", got)
		}
	}
	// The block is followed by thread, activity and once sections.
	{
		saved := map[string]turnContext{}
		fm := block("A")
		dyn := "<reminder>date</reminder>" + fm + "\n\nTHREAD ID - Your current thread ID is: t1.\n\n## Recent activity context\n- x\n\n<emotion_rules>\nR\n</emotion_rules>"
		first, _, _ := placeTurnContexts([]ai.ModelMessage{tcUser("q")}, []string{"u1"}, saved, turnContext{dynamic: dyn}, fm, nil)
		saved["u1"] = first
		if got := ask(saved, "u2", []string{"u1"}, fm); strings.Contains(got, "FILE-BASED MEMORY") {
			t.Errorf("unchanged block repeated: %q", got)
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
