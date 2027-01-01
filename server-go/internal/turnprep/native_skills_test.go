package turnprep

import (
	"encoding/json"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

func skillsObjs(t *testing.T, raw string) []*jsonx.Object {
	t.Helper()
	v, err := jsonx.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	var out []*jsonx.Object
	for _, e := range v.([]any) {
		o, _ := jsonx.AsObject(e)
		out = append(out, o)
	}
	return out
}

func skillsReq(t *testing.T, raw string) *jsonx.Object {
	t.Helper()
	v, err := jsonx.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	o, _ := jsonx.AsObject(v)
	return o
}

func TestNativeSkills(t *testing.T) {
	sorted := skillsObjs(t, `[{"id":"a","name":"A","path":"/a","enabled":true,"x":1},{"id":"b","name":"B","path":"/b","enabled":false},{"id":"h","name":"H","path":"/h","enabled":true}]`)
	req := skillsReq(t, `{"enabledIds":["a"],"unofferedIds":["h"],"threadSkillIds":null,"defaultSkillSelection":"auto"}`)
	got, why := NativeSkills(sorted, req, []string{"a"}, "", nil, nil)
	if why != "" {
		t.Fatal(why)
	}
	want := `{"list":[{"id":"a","name":"A","path":"/a","enabled":true},{"id":"b","name":"B","path":"/b","enabled":false},{"id":"h","name":"H","path":"/h","enabled":true}],"available":["A"]}`
	if b, _ := json.Marshal(got); string(b) != want {
		s := string(b)
		t.Fatalf("got  %s\nwant %s", s, want)
	}
	// A chat that chose its skills (or chose them off) allows the turn's own.
	for _, c := range []struct{ req, allow string }{
		{`{"enabledIds":["a"],"unofferedIds":["h"],"threadSkillIds":["a"],"defaultSkillSelection":"auto"}`, `["a"]`},
		{`{"enabledIds":["a"],"unofferedIds":["h"],"threadSkillIds":[],"defaultSkillSelection":"auto"}`, `["a"]`},
		{`{"enabledIds":["a"],"unofferedIds":["h"],"threadSkillIds":null,"defaultSkillSelection":"none"}`, `["a"]`},
		{`{"enabledIds":["a"],"unofferedIds":["h"],"threadSkillIds":"a","defaultSkillSelection":"none"}`, ``},
	} {
		got, _ := NativeSkills(sorted, skillsReq(t, c.req), []string{"a"}, "", nil, nil)
		a := ""
		if got.Allow != nil {
			b, _ := json.Marshal(*got.Allow)
			a = string(b)
		}
		if a != c.allow {
			t.Fatalf("%s: allow %q want %q", c.req, a, c.allow)
		}
	}
	got, _ = NativeSkills(sorted, req, nil, "Proj", []string{"A"}, nil)
	if got.Boundary == nil || got.Boundary.WorkspaceName != "Proj" || got.Boundary.Skills[0] != "A" {
		t.Fatalf("boundary %+v", got.Boundary)
	}
	// Go's enabled skills must be Node's.
	if _, why := NativeSkills(sorted, skillsReq(t, `{"enabledIds":["a"],"unofferedIds":[]}`), nil, "", nil, nil); why == "" {
		t.Fatal("a skill Node does not have enabled")
	}
	if _, why := NativeSkills(sorted, skillsReq(t, `{"enabledIds":["a","h","z"],"unofferedIds":[]}`), nil, "", nil, nil); why == "" {
		t.Fatal("a skill Go does not have")
	}
	if _, why := NativeSkills(sorted, nil, nil, "", nil, nil); why == "" {
		t.Fatal("no section")
	}
}

// A manual-only skill (disable-model-invocation) is Skill's only when the
// user's message names it: goNativeSkillsConfig's manualOnly is true for the
// others (the turn's message does not name them).
func TestNativeSkillsManualOnly(t *testing.T) {
	sorted := skillsObjs(t, `[{"id":"m","name":"M","path":"/m","enabled":true,"manualOnly":true},{"id":"n","name":"N","path":"/n","enabled":true}]`)
	req := skillsReq(t, `{"enabledIds":["n"],"unofferedIds":["m"],"threadSkillIds":null,"defaultSkillSelection":"auto"}`)
	manualOnly := func(named map[string]bool) bool {
		t.Helper()
		got, why := NativeSkills(sorted, req, nil, "", nil, named)
		if why != "" {
			t.Fatal(why)
		}
		for _, s := range got.List {
			if s.Name == "M" {
				return s.ManualOnly
			}
			if s.ManualOnly {
				t.Fatalf("%s is not manual-only", s.Name)
			}
		}
		t.Fatal("M not in the list")
		return false
	}
	if !manualOnly(nil) {
		t.Fatal("unnamed manual-only skill is not manualOnly")
	}
	if manualOnly(map[string]bool{"M": true}) {
		t.Fatal("a named manual-only skill is manualOnly")
	}
}

func TestBuildNativeSkills(t *testing.T) {
	mine := &nodebridge.TurnNativeSkills{List: []nodebridge.TurnNativeSkill{}, Available: []string{}}
	node := &nodebridge.TurnNativeSkills{Available: []string{"node"}}
	in := NativeInputs{Getenv: envOf(nil), GOOS: "darwin", Allowed: true, Skills: mine}
	for _, root := range []string{"", "/w"} {
		in.Root = root
		if cfg, b := BuildNative(in, &nodebridge.TurnNativeTools{Skills: node}); cfg.Skills != mine || contains(b, "skills") {
			t.Fatalf("root %q: %+v %v", root, cfg.Skills, b)
		}
	}
	in.Root, in.HostID = "/w", "host"
	if cfg, _ := BuildNative(in, nil); cfg.Skills != nil {
		t.Fatal("a remote workspace has no skills block")
	}
	in.HostID = ""
	t.Setenv("ALMA_NODE_GEN_NATIVE_SKILLS", "1")
	if cfg, b := BuildNative(in, &nodebridge.TurnNativeTools{Skills: node}); cfg.Skills != node || !contains(b, "skills") {
		t.Fatal("kill switch")
	}
	t.Setenv("ALMA_NODE_GEN_NATIVE_SKILLS", "")
	in.Skills = nil
	if cfg, _ := BuildNative(in, &nodebridge.TurnNativeTools{Skills: node}); cfg.Skills != node {
		t.Fatal("no Go skills")
	}
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
