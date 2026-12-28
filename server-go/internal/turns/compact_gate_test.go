package turns

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

func TestEstimateTextTokens(t *testing.T) {
	for s, want := range map[string]int{"": 0, "abcd": 1, "abcde": 2, "你好ab": 2, "한": 1, "😀": 1, "😀😀a": 2} {
		if got := estimateTextTokens(s); got != want {
			t.Errorf("%q: %d want %d", s, got, want)
		}
	}
}

func estJSON(t *testing.T, raw string, wireSafe bool) int {
	t.Helper()
	v, err := jsonx.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	n, err := estimateModelMessageTokens(v, wireSafe)
	if err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return n
}

// The expected values are estimateModelMessageTokens' (context-compactor.ts).
func TestEstimateModelMessageTokens(t *testing.T) {
	big := strings.Repeat("A", 5000)
	placeholder := strings.Repeat("I", 6400)
	cases := []struct {
		raw      string
		wireSafe bool
		want     int
	}{
		{`{"role":"user","content":"abcdefgh"}`, false, 12},
		{`{"role":"user"}`, false, 10},
		{`{"role":"assistant","content":[null,{"type":"text","text":"abcd"},{"type":"reasoning"},{"type":"tool-call","input":{"a":1}}]}`, false, 10 + 1 + 0 + 2 + 8},
		{`{"role":"tool","content":[{"type":"tool-result","output":{"type":"text","value":"hello world"}}]}`, false,
			10 + estimateTextTokens(`{"type":"text","value":"hello world"}`) + 8},
		{`{"role":"tool","content":[{"type":"tool-result","output":"plain"}]}`, false, 10 + 2 + 8},
		{`{"role":"tool","content":[{"type":"tool-result"}]}`, false, 10 + 1 + 8},
		// Content output, native: text by text, images at 1600, the rest stringified.
		{`{"role":"tool","content":[{"type":"tool-result","output":{"type":"content","value":[{"type":"text","text":"abcd"},{"type":"image-data","data":"x"},{"type":"file-data","mediaType":"image/png"},{"type":"x"}]}}]}`, false,
			10 + 1 + 1600 + 1600 + estimateTextTokens(`{"type":"x"}`) + 8},
		// Wire-safe: promoted images leave, the rest is stringified, inline binary billed per char.
		{`{"role":"tool","content":[{"type":"tool-result","output":{"type":"content","value":[{"type":"text","text":"abcd"},{"type":"image-data","data":"x"},{"type":"file-data","mediaType":"application/pdf","data":"` + big + `"}]}}]}`, true,
			10 + 1600 + estimateTextTokens(`{"type":"content","value":[{"type":"text","text":"abcd"},{"type":"file-data","mediaType":"application/pdf","data":"`+placeholder+`"}]}`) + 5000 + 8},
		{`{"role":"tool","content":[{"type":"tool-result","output":{"type":"json","value":{"blob":"` + big + `","list":["` + big + `"]}}}]}`, false,
			10 + estimateTextTokens(`{"type":"json","value":{"blob":"`+placeholder+`","list":["`+big+`"]}}`) + 8},
		{`{"role":"tool","content":[{"type":"tool-result","output":{"type":"json","value":{"data":["` + big + `"]}}}]}`, true,
			10 + estimateTextTokens(`{"type":"json","value":{"data":["`+big+`"]}}`) + 5000 + 8},
		{`{"role":"user","content":[{"type":"image","image":"abc"},{"type":"file","mediaType":"application/pdf","data":"abcdefgh"},{"type":"file","data":""}]}`, false, 10 + 1600 + 2 + 100},
		{`{"role":"user","content":[{"type":"file","mediaType":"application/pdf","data":"abcdefgh"},{"type":"file"},{"type":"file","mediaType":"image/png"}]}`, true, 10 + 8 + 100 + 1600},
		{`{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,` + big + `"}},{"type":"file","data":"data:image/png;base64,` + big + `"}]}`, true, 10 + 1600 + 1600},
		{`{"role":"tool","content":[{"type":"tool-result","output":{"type":"content","value":[{"type":"text","text":"abcd"},{"type":"image","data":"` + big + `","mimeType":"image/png"}]}}]}`, true,
			10 + 1600 + estimateTextTokens(`{"type":"content","value":[{"type":"text","text":"abcd"}]}`) + 8},
		{`{"role":"user","content":[{"type":"source","x":"abcd"},"abcd"]}`, false, 10 + estimateTextTokens(`{"type":"source","x":"abcd"}`) + 1},
	}
	for _, c := range cases {
		if got := estJSON(t, c.raw, c.wireSafe); got != c.want {
			t.Errorf("%.120s (wireSafe %v): %d want %d", c.raw, c.wireSafe, got, c.want)
		}
	}
	// Values Node coerces in ways not ported: Node decides.
	for _, raw := range []string{
		`{"role":"user","content":[{"type":"text","text":7}]}`,
		`{"role":"user","content":[{"type":"file","mediaType":{"a":1}}]}`,
		`{"role":"user","content":[["x"]]}`,
		`7`,
	} {
		v, _ := jsonx.Parse([]byte(raw))
		if _, err := estimateModelMessageTokens(v, true); err == nil {
			t.Errorf("%s estimated in Go", raw)
		}
	}
}

func TestEstimateToolMessagesTokens(t *testing.T) {
	msgs := []ai.ModelMessage{{Role: "tool", Parts: []ai.ModelPart{{Type: "tool-result", ToolCallID: "c1", ToolName: "Bash",
		Output: &provider.ToolResultOutput{Type: "text", Value: "hello"}}}}}
	raw, _ := json.Marshal(msgs)
	v, _ := jsonx.Parse(raw)
	want, err := estimateModelMessageTokens(v.([]any)[0], false)
	if err != nil {
		t.Fatal(err)
	}
	got, err := estimateToolMessagesTokens(msgs, false)
	if err != nil || got != want || got < 18 {
		t.Fatalf("%d %v want %d (%s)", got, err, want, raw)
	}
}

func gateFor(t *testing.T, settings string, cw float64, out *float64) *compactGate {
	t.Helper()
	g := newCompactGate(json.RawMessage(settings), &cw, out, false, false)
	if g == nil {
		t.Fatal("no gate")
	}
	return g
}

func usageOf(in, out, cache int) ai.Usage {
	u := ai.Usage{InputTokens: &in, OutputTokens: &out}
	u.InputTokenDetails.CacheReadTokens = &cache
	return u
}

func TestCompactGateDecide(t *testing.T) {
	ol := 8000.0
	g := gateFor(t, `{"enabled":true,"threshold":80}`, 200_000, &ol) // trigger 160000
	for _, c := range []struct {
		u     ai.Usage
		local bool
	}{
		{usageOf(100_000, 500, 0), true},
		{usageOf(151_000, 900, 0), true},     // 151950 < 152000
		{usageOf(151_000, 1000, 0), false},   // 152050: inside the margin
		{usageOf(10_000, 0, 150_000), false}, // cache > in: in+cache+out
		{usageOf(150_000, 0, 140_000), true}, // cache <= in: in+out
		{ai.Usage{}, false},                  // no usage
		{usageOf(0, 10, 0), false},
	} {
		if v := g.decide(c.u, nil); v.local != c.local {
			t.Errorf("%+v: %+v", c.u, v)
		}
	}
	// The output reserve caps the trigger: 100000 - 32000 = 68000.
	g = gateFor(t, `{"threshold":95}`, 100_000, nil)
	if v := g.decide(usageOf(60_000, 0, 0), nil); v.trigger != 68_000 || !v.local {
		t.Fatalf("%+v", v)
	}
	// Overflow: a zero output limit reserves OUTPUT_TOKEN_MAX for isOverflow
	// but nothing for the trigger. 50000 > 40000 - 32000.
	zero := 0.0
	g = gateFor(t, `{"threshold":0}`, 40_000, &zero)
	if v := g.decide(usageOf(9_000, 0, 0), nil); v.trigger != 32_000 || v.local {
		t.Fatalf("%+v", v)
	}
	// Tool results count: 1000 'a' = 250 tokens + 18.
	g = gateFor(t, `{}`, 10_000, &ol) // trigger min(8000, 2000) = 2000 → 1900
	tools := []ai.ModelMessage{{Role: "tool", Content: strings.Repeat("a", 1000)}}
	if v := g.decide(usageOf(1500, 0, 0), tools); v.current != 1500+260+50 || !v.local {
		t.Fatalf("%+v", v)
	}
	if v := g.decide(usageOf(1700, 0, 0), tools); v.local {
		t.Fatalf("%+v", v)
	}
	// Settings Node would coerce oddly: no gate.
	cw := 1000.0
	if newCompactGate(json.RawMessage(`{"threshold":"80"}`), &cw, nil, false, false) != nil || newCompactGate(nil, &cw, nil, false, false) != nil {
		t.Fatal("odd settings gated")
	}
}

func TestCompactGateExplicitOutputReserve(t *testing.T) {
	ol := 393_216.0
	cw := 1_000_000.0
	g := newCompactGate(json.RawMessage(`{"enabled":true,"threshold":80}`), &cw, &ol, true, false)
	if g == nil {
		t.Fatal("no gate")
	}
	if g.reserve() != 393_216 || g.inputBudget() != 606_784 || g.trigger() != 606_784 {
		t.Fatalf("reserve=%v inputBudget=%v trigger=%v", g.reserve(), g.inputBudget(), g.trigger())
	}
	// 550k input stays under the 606784 input budget with the local margin;
	// 600k fits the budget but is close enough that Node decides; 610k
	// exceeds it and compacts.
	if v := g.decide(usageOf(550_000, 0, 0), nil); v.compact || !v.local {
		t.Fatalf("550k: %+v", v)
	}
	if v := g.decide(usageOf(600_000, 0, 0), nil); v.compact || v.local {
		t.Fatalf("600k: %+v", v)
	}
	if v := g.decide(usageOf(610_000, 0, 0), nil); !v.compact || v.local {
		t.Fatalf("610k: %+v", v)
	}
	// The same capability not sent explicitly keeps the 32k reserve.
	g = newCompactGate(json.RawMessage(`{"enabled":true,"threshold":80}`), &cw, &ol, false, false)
	if g.reserve() != 32_000 || g.inputBudget() != 1_000_000 || g.trigger() != 800_000 {
		t.Fatalf("non-explicit reserve=%v inputBudget=%v trigger=%v", g.reserve(), g.inputBudget(), g.trigger())
	}
	if v := g.decide(usageOf(610_000, 0, 0), nil); v.compact {
		t.Fatalf("non-explicit 610k compacted: %+v", v)
	}
}

func TestMidTurnCompactionLocalNone(t *testing.T) {
	f := &fakeCompactBridge{}
	none := func(r nodebridge.TurnCompactRequest) *nodebridge.TurnCompactResponse {
		return &nodebridge.TurnCompactResponse{Kind: "none", State: r.State}
	}
	ol := 8000.0
	cw := 200_000.0
	p := compactPrepared(func(p *nodebridge.TurnPrepareResponse) { p.ContextWindow, p.CompactOutputLimit = &cw, &ol })
	c := newMidTurnCompaction(f, p)
	c.startCall()
	stepAt := func(n, in int, tools []string) {
		steps := make([]*ai.StepResult, n)
		for i := range steps {
			steps[i] = &ai.StepResult{Usage: usageOf(in, 10, 0)}
		}
		c.step(context.Background(), ai.PrepareStepOptions{StepNumber: n, Steps: steps}, nil, tools, func() {})
	}
	f.answers = append(f.answers, none)
	stepAt(1, 1000, []string{"Bash", "Read"}) // the first ask goes to Node
	stepAt(2, 2000, []string{"Read", "Bash"}) // same set: local
	stepAt(3, 3000, []string{"Read", "Bash"})
	if len(f.reqs) != 1 {
		t.Fatalf("%d asks", len(f.reqs))
	}
	f.answers = append(f.answers, none)
	stepAt(4, 4000, []string{"Read", "Bash", "Grep"}) // the set widened: Node remembers it
	stepAt(5, 5000, []string{"Read", "Bash", "Grep"})
	if len(f.reqs) != 2 {
		t.Fatalf("%d asks", len(f.reqs))
	}
	f.answers = append(f.answers, none)
	stepAt(6, 155_000, []string{"Read", "Bash", "Grep"}) // near the trigger: Node
	if len(f.reqs) != 3 {
		t.Fatalf("%d asks", len(f.reqs))
	}
	// A step without usage is Node's.
	f.answers = append(f.answers, none)
	c.step(context.Background(), ai.PrepareStepOptions{StepNumber: 7, Steps: []*ai.StepResult{{}}}, nil, []string{"Read", "Bash", "Grep"}, func() {})
	if len(f.reqs) != 4 {
		t.Fatalf("%d asks", len(f.reqs))
	}

	// ALMA_NODE_STEP_COMPACT_GATE=1: every step asks Node.
	t.Setenv("ALMA_NODE_STEP_COMPACT_GATE", "1")
	f.reqs = nil
	c = newMidTurnCompaction(f, p)
	c.startCall()
	f.answers = append(f.answers, none, none)
	stepAt(1, 1000, nil)
	stepAt(2, 1000, nil)
	if len(f.reqs) != 2 {
		t.Fatalf("%d asks with the gate off", len(f.reqs))
	}
}

// toolStat is compactOverheadForWire's entry for one tool.
func toolStat(name, toolJSON string) []any {
	nb, _ := json.Marshal(name)
	entry := string(nb) + ":" + toolJSON
	cjk := 0
	for _, r := range entry {
		if isCJKRune(r) {
			cjk++
		}
	}
	return []any{name, float64(jsLength(entry)), float64(cjk)}
}

// The overhead prepareStepCompaction prices is the system prompt's estimate
// plus estimateTokensFromText(JSON.stringify(active subset)); Go rebuilds
// the second from the per-tool lengths.
func TestOverheadModelTokens(t *testing.T) {
	read := `{"description":"读取文件 read a file","inputSchema":{"type":"object"}}`
	bash := `{"description":"run a shell command","inputSchema":{"type":"object","properties":{"command":{"type":"string"}}}}`
	tools := [][]any{toolStat("Read", read), toolStat("Bash", bash), {"Fn", -1.0, 0.0}}
	m := newOverheadModel(&nodebridge.CompactOverhead{SystemPromptTokens: 100, Tools: &tools})
	if m == nil {
		t.Fatal("no model")
	}
	for _, c := range []struct {
		active []string
		json   string
	}{
		{nil, `{"Read":` + read + `,"Bash":` + bash + `}`},
		{[]string{"Bash", "Missing"}, `{"Bash":` + bash + `}`},
		{[]string{"Fn"}, `{}`},
		{[]string{"Read"}, `{"Read":` + read + `}`},
	} {
		if got, want := m.tokens(c.active), 100+float64(estimateTextTokens(c.json)); got != want {
			t.Errorf("%v: %v want %v", c.active, got, want)
		}
	}
	// No selectedTools: the system prompt alone.
	if got := newOverheadModel(&nodebridge.CompactOverhead{SystemPromptTokens: 7}).tokens([]string{"Read"}); got != 7 {
		t.Fatalf("%v", got)
	}
	bad := [][]any{{"Read", 1.5, 0.0}}
	if newOverheadModel(&nodebridge.CompactOverhead{Tools: &bad}) != nil || newOverheadModel(nil) != nil {
		t.Fatal("odd stats accepted")
	}
}

// With compactOverhead, Go decides every step: Node is asked only when the
// trigger fires (or the previous request overflowed) and when the overhead
// it remembered moved; those asks are quiet (Go logged the step line).
func TestMidTurnCompactionGoDecides(t *testing.T) {
	f := &fakeCompactBridge{}
	none := func(r nodebridge.TurnCompactRequest) *nodebridge.TurnCompactResponse {
		return &nodebridge.TurnCompactResponse{Kind: "none", State: r.State}
	}
	ol := 8000.0
	cw := 200_000.0 // trigger 160000
	bashJSON := `{"description":"run"}`
	grepJSON := `{"description":"grep files"}`
	tools := [][]any{toolStat("Bash", bashJSON), toolStat("Grep", grepJSON)}
	remembered := 50 + float64(estimateTextTokens(`{"Bash":`+bashJSON+`}`))
	p := compactPrepared(func(p *nodebridge.TurnPrepareResponse) {
		p.ContextWindow, p.CompactOutputLimit = &cw, &ol
		p.CompactOverhead = &nodebridge.CompactOverhead{SystemPromptTokens: 50, Remembered: &remembered, Tools: &tools}
	})
	c := newMidTurnCompaction(f, p)
	c.startCall()
	msgs := []ai.ModelMessage{{Role: "user", Parts: []ai.ModelPart{{Type: "text", Text: "hi"}}}}
	stepAt := func(n, in int, active []string) {
		steps := make([]*ai.StepResult, n)
		for i := range steps {
			steps[i] = &ai.StepResult{Usage: usageOf(in, 10, 0)}
		}
		c.step(context.Background(), ai.PrepareStepOptions{StepNumber: n, Steps: steps}, msgs, active, func() {})
	}
	stepAt(1, 1000, []string{"Bash"})    // prepare remembered this overhead: no ask
	stepAt(2, 155_000, []string{"Bash"}) // under the trigger, inside the old margin: still Go's
	if len(f.reqs) != 0 {
		t.Fatalf("%d asks", len(f.reqs))
	}
	// The set widened: one quiet ask to remember the new overhead, no messages.
	f.answers = append(f.answers, none)
	stepAt(3, 2000, []string{"Bash", "Grep"})
	stepAt(4, 3000, []string{"Grep", "Bash"})
	if len(f.reqs) != 1 || !f.reqs[0].Input.Quiet || !f.reqs[0].Input.RememberOverhead || f.reqs[0].Input.Messages != nil {
		t.Fatalf("asks %+v", f.reqs)
	}
	// The trigger fires: one quiet ask with the messages, nothing to remember.
	f.answers = append(f.answers, none)
	stepAt(5, 159_000, []string{"Bash", "Grep"}) // 159010 + 50 >= 160000? no: 159060 < 160000
	if len(f.reqs) != 1 {
		t.Fatalf("%d asks under the trigger", len(f.reqs))
	}
	stepAt(6, 160_000, []string{"Bash", "Grep"})
	if len(f.reqs) != 2 || !f.reqs[1].Input.Quiet || f.reqs[1].Input.RememberOverhead || f.reqs[1].Input.Messages == nil {
		t.Fatalf("asks %+v", f.reqs[1:])
	}
	// No usage: the heuristic estimate of the messages + overhead + 50.
	c.step(context.Background(), ai.PrepareStepOptions{StepNumber: 7, Steps: []*ai.StepResult{{}}}, msgs, []string{"Bash", "Grep"}, func() {})
	if len(f.reqs) != 2 {
		t.Fatalf("%d asks without usage", len(f.reqs))
	}
	// Node disagreeing (need-messages to a remember-only ask) gets them.
	f.answers = append(f.answers, func(r nodebridge.TurnCompactRequest) *nodebridge.TurnCompactResponse {
		return &nodebridge.TurnCompactResponse{Kind: "need-messages", State: r.State}
	}, none)
	stepAt(9, 1000, []string{"Bash"})
	if len(f.reqs) != 4 || f.reqs[3].Input.Messages == nil || !f.reqs[3].Input.Quiet || !f.reqs[3].Input.RememberOverhead {
		t.Fatalf("asks %+v", f.reqs[2:])
	}

	// ALMA_NODE_COMPACT=1: Node decides every step again.
	t.Setenv("ALMA_NODE_COMPACT", "1")
	f.reqs = nil
	c = newMidTurnCompaction(f, p)
	c.startCall()
	f.answers = append(f.answers, none, none)
	stepAt(1, 1000, []string{"Bash"})
	stepAt(2, 1000, []string{"Bash"})
	if len(f.reqs) != 2 || f.reqs[0].Input.Quiet {
		t.Fatalf("%d asks with the kill switch", len(f.reqs))
	}
}
