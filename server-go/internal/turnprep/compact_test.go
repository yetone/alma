package turnprep

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

func TestAutoCompactBytes(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{``, `{"enabled":true,"threshold":80,"keepRecentMessages":4,"summaryModel":null}`},
		{`{"chat":{}}`, `{"enabled":true,"threshold":80,"keepRecentMessages":4,"summaryModel":null}`},
		{`{"chat":{"autoCompact":[]}}`, `{"enabled":true,"threshold":80,"keepRecentMessages":4,"summaryModel":null}`},
		{`{"chat":{"autoCompact":{"enabled":false,"threshold":"9","keepRecentMessages":2.5,"summaryModel":"p:m"}}}`,
			`{"enabled":false,"threshold":80,"keepRecentMessages":2.5,"summaryModel":"p:m"}`},
		{`{"chat":{"autoCompact":{"enabled":1,"threshold":70,"summaryModel":null}}}`, `{"enabled":true,"threshold":70,"keepRecentMessages":4,"summaryModel":null}`},
	} {
		var o *jsonx.Object
		if c.in != "" {
			o = parseObj(t, c.in)
		}
		if got := string(jsonx.Marshal(AutoCompact(o))); got != c.want {
			t.Errorf("%s: got %s want %s", c.in, got, c.want)
		}
	}
}

func TestEffectiveContextWindow(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "context-limits.json"),
		[]byte(`{"m1":{"rejectedAt":100000,"updatedAt":1},"m2":{"rejectedAt":100000,"acceptedAt":90000,"updatedAt":1},"m3":{"updatedAt":1},"m4":{"rejectedAt":1000},"m5":{"acceptedAt":400000,"updatedAt":1},"m6":{"rejectedAt":1103946,"acceptedAt":194286,"updatedAt":1},"m7":{"rejectedAt":300000,"acceptedAt":280000,"updatedAt":1}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	obs := ObservedLimits(dir)
	for _, c := range []struct {
		key      string
		declared float64
		reserve  float64
		want     float64
	}{
		{"x", 0, 0, 128000}, {"x", 20_000_000, 0, 128000}, {"x", 4_194_304, 0, 4_194_304}, {"x", 200000, 0, 200000}, {"x", 4000, 0, 8000},
		{"m1", 200000, 0, 85000}, {"m2", 200000, 0, 90000}, {"m3", 200000, 0, 200000}, {"m4", 200000, 0, 8000},
		// Accepted only: a window nothing declares grows to it, a declared
		// one stays (Discord: tangcuyu).
		{"m5", 0, 0, 400000}, {"m5", 200000, 0, 200000}, {"m5", 1_000_000, 0, 1_000_000}, {"m2", 0, 0, 90000},
		// An explicit max_tokens is reserved whole: 1M - 393216 = 606784.
		{"x", 1_000_000, 393_216, 606_784},
		// The rejection clamp subtracts it too: floor(1103946*0.85) - 393216.
		{"m6", 1_000_000, 393_216, 545_138},
		// The accepted floor is an input budget as well: 280000 - 100000.
		{"m7", 1_000_000, 100_000, 180_000},
		// A reserve larger than the window still leaves the 8k floor.
		{"x", 200_000, 393_216, 8000},
	} {
		if got, ok := EffectiveContextWindow(obs, c.key, c.declared, c.reserve); !ok || got != c.want {
			t.Errorf("%s %v reserve %v: got %v want %v", c.key, c.declared, c.reserve, got, c.want)
		}
	}
	if n := len(ObservedLimits(t.TempDir())); n != 0 {
		t.Fatalf("missing file: %d", n)
	}
}

func TestBuildPresendExplicitOutputReserve(t *testing.T) {
	settings := jsonx.NewObject()
	settings.Set("enabled", true)
	win := 1_000_000.0
	limit := 393_216.0
	q := &Request{
		ThreadID: "presend-explicit",
		Compact:  &Compact{Settings: settings, Window: &win, OutputLimit: &limit, OutputExplicit: true},
		Head:     &Head{SystemPrompt: "sys"},
		Tools:    []string{},
		Presend:  &PresendInputs{Rows: []any{}, Model: "m", Summary: jsonx.NewObject()},
	}
	nd := jsonx.NewObject()
	nd.Set("toolDefinitionTokens", 0.0)
	node := jsonx.NewObject()
	node.Set("decide", nd)
	w, _, why := buildPresend(q, &nodebridge.TurnPrepareResponse{}, node)
	if w == nil {
		t.Fatal(why)
	}
	d, ok := jsonx.AsObject(w.Val("decide"))
	if !ok {
		t.Fatal("no decide block")
	}
	if got := d.Val("contextWindow"); got != 606_784.0 {
		t.Fatalf("contextWindow=%v want 606784", got)
	}
	// Not sent explicitly: the full window stays.
	q.Compact.OutputExplicit = false
	w, _, why = buildPresend(q, &nodebridge.TurnPrepareResponse{}, node)
	if w == nil {
		t.Fatal(why)
	}
	d, _ = jsonx.AsObject(w.Val("decide"))
	if got := d.Val("contextWindow"); got != 1_000_000.0 {
		t.Fatalf("non-explicit contextWindow=%v want 1000000", got)
	}
}

func TestCheckAutoCompactAdopts(t *testing.T) {
	w := 128000.0
	q := &Request{Compact: &Compact{Settings: AutoCompact(nil), Window: &w}}
	node := 128000.0
	p := &nodebridge.TurnPrepareResponse{AutoCompactSettings: json.RawMessage(`{"enabled":true,"threshold":80,"keepRecentMessages":4,"summaryModel":null}`), ContextWindow: &node}
	for _, o := range checkAutoCompact(q, p) {
		if !o.Agrees {
			t.Fatalf("%s: %+v", o.Part, o)
		}
	}
	node = 64000
	p.ContextWindow = &node
	if o := checkAutoCompact(q, p)[1]; o.Agrees || o.Diff == "" {
		t.Fatalf("a differing window agreed: %+v", o)
	}
	off := &Request{Compact: &Compact{Settings: parseObj(t, `{"enabled":false,"threshold":80,"keepRecentMessages":4,"summaryModel":null}`)}}
	p = &nodebridge.TurnPrepareResponse{AutoCompactSettings: json.RawMessage(`{"enabled":false,"threshold":80,"keepRecentMessages":4,"summaryModel":null}`)}
	for _, o := range checkAutoCompact(off, p) {
		if !o.Agrees {
			t.Fatalf("off %s: %+v", o.Part, o)
		}
	}
}

func TestInsertOptionsBytes(t *testing.T) {
	p, slot := "u1", "s1"
	for _, c := range []struct {
		got  *jsonx.Object
		want string
	}{
		{RetryInsert(&p, nil, 3, "a1"), `{"parentId":"u1","slotId":"a1","depth":3,"appendToActivePath":true,"replaceAtMessageId":"a1"}`},
		{RetryInsert(nil, &slot, 0, "a1"), `{"parentId":null,"slotId":"s1","depth":0,"appendToActivePath":true,"replaceAtMessageId":"a1"}`},
		{AppendInsert(nil), `{"parentId":null,"slotId":null,"depth":0,"appendToActivePath":true}`},
		{AppendInsert(parseObj(t, `{"activePath":["u0","a0","u1"]}`)), `{"parentId":"u1","slotId":null,"depth":3,"appendToActivePath":true}`},
		{AppendInsert(parseObj(t, `{"activePath":"x"}`)), `{"parentId":null,"slotId":null,"depth":0,"appendToActivePath":true}`},
	} {
		if s := string(jsonx.Marshal(c.got)); s != c.want {
			t.Errorf("got %s want %s", s, c.want)
		}
	}
}

func TestMaxOutRequestBytes(t *testing.T) {
	c := 64000.0
	if got := string(jsonx.Marshal(MaxOutRequest("m", "opencode-go", "anthropic", true, &c))); got != `{"modelId":"m","hasProvider":true,"providerType":"opencode-go","effectiveProviderType":"anthropic","overrideSet":true,"capsMaxOutputTokens":64000}` {
		t.Fatal(got)
	}
	if got := string(jsonx.Marshal(MaxOutRequest("m", "openai", "openai", false, nil))); got != `{"modelId":"m","hasProvider":true,"providerType":"openai","effectiveProviderType":"openai","overrideSet":false}` {
		t.Fatal(got)
	}
}
