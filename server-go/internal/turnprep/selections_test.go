package turnprep

import (
	"encoding/json"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

func parseObj(t *testing.T, s string) *jsonx.Object {
	t.Helper()
	v, err := jsonx.Parse([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	o, _ := jsonx.AsObject(v)
	return o
}

func TestBuildSelectionsBytes(t *testing.T) {
	mem, why := MemoryAnswer(parseObj(t, `{"result":{"context":"c","usedMemories":[{"id":"m1","content":"x<y"}]}}`))
	if why != "" {
		t.Fatal(why)
	}
	names := map[string]string{"s1": "One"}
	got := string(jsonx.Marshal(BuildSelections([]string{"Bash", "Read"}, true, []string{"s1", "s2"}, []string{"s1"}, func(id string) string { return names[id] }, mem)))
	want := `{"autoSelectedTools":["Bash","Read"],"autoSelectedSkills":["s1","s2"],"autoSelectedSkillNames":["One","s2"],"autoSkillPicks":["s1"],"usedMemories":[{"id":"m1","content":"x<y","type":"used"}]}`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if got := string(jsonx.Marshal(BuildSelections([]string{"Bash"}, false, nil, nil, nil, []any{}))); got != `{}` {
		t.Fatalf("empty: %s", got)
	}
}

func TestSelectionAnswers(t *testing.T) {
	if m, why := MemoryAnswer(parseObj(t, `{"timeout":true}`)); why != "" || m == nil || len(m) != 0 {
		t.Fatalf("timeout: %v %q", m, why)
	}
	if _, why := MemoryAnswer(parseObj(t, `{"fallback":"off"}`)); why == "" {
		t.Fatal("fallback built")
	}
	if _, why := MemoryAnswer(nil); why == "" {
		t.Fatal("absent built")
	}
	if ids, auto, why := SkillsAnswer(parseObj(t, `{"result":{"skillIds":[],"autoSkillPicks":["a"],"prompt":""}}`)); why != "" || ids == nil || len(auto) != 1 || auto[0] != "a" {
		t.Fatalf("skills: %v %v %q", ids, auto, why)
	}
	if ids, auto, why := SkillsAnswer(parseObj(t, `{"result":{"skillIds":[],"prompt":""}}`)); why != "" || ids == nil || auto == nil || len(auto) != 0 {
		t.Fatalf("skills without auto picks: %v %v %q", ids, auto, why)
	}
	keys, auto, why := KeysAnswer(parseObj(t, `{"result":{"effectiveToolKeys":["Bash"]}}`), []any{"__auto__"})
	if why != "" || !auto || len(keys) != 1 {
		t.Fatalf("keys: %v %v %q", keys, auto, why)
	}
	// Tools chosen by hand: the keys answer is Go's; gateChosenTools cuts it later (applyChosen).
	if keys, auto, why := KeysAnswer(parseObj(t, `{"result":{"effectiveToolKeys":["Bash"]}}`), []any{"Bash"}); why != "" || auto || len(keys) != 1 {
		t.Fatalf("chosen: %v %v %q", keys, auto, why)
	}
}

func TestCheckSelectionsAdopts(t *testing.T) {
	q := &Request{Memories: []any{}, SkillIDs: []string{}, Keys: []string{"Bash"}, Auto: true}
	p := &nodebridge.TurnPrepareResponse{UsedMemories: json.RawMessage(`[]`), EffectiveToolKeys: []string{"Bash"},
		FinalizeWindow: &nodebridge.TurnFinalizeResponse{Selections: json.RawMessage(`{"autoSelectedTools":["Bash"]}`)}}
	sel := []Outcome{checkMemories(q, p), checkSkillIDs(q, p), checkToolKeys(q, p)}
	for _, o := range sel {
		if !o.Agrees {
			t.Fatalf("%s: %+v", o.Part, o)
		}
	}
	if o := checkSelections(q, p, sel); !o.Agrees {
		t.Fatalf("selections: %+v", o)
	}
	p.FinalizeWindow.Selections = json.RawMessage(`{}`)
	if o := checkSelections(q, p, sel); o.Agrees || o.Diff == "" {
		t.Fatalf("a differing window agreed: %+v", o)
	}
}
