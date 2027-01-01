package turntools

// active.go holds electron/tools/activeToolSet.ts's tables and
// turn-tool-gate.ts gateChosenTools (turnkeys and turnprep both read them).
//
// gateChosenTools: turn-tool-gate.ts gateChosenTools: a chat that picked its
// tools by hand gets those tools and nothing more — the picked tools, the
// always-on display tools, the turn's skills' tools and, in artifact mode,
// the artifact tools (each with its companions), never ToolSearch.

// Always-on tools (electron/tools/activeToolSet.ts).
var (
	AlwaysActive         = []string{"ToolSearch", "AskUserQuestion", "widgetReadme", "widgetRenderer", "pieChart", "barChart"}
	HeadlessAlwaysActive = []string{"ToolSearch"}
	// Task/TaskOutput are no longer always-on: they are ~14k chars of schema
	// and most threads never delegate. They stay in the catalog and load on
	// demand (auto-select, ToolSearch, or the model calling them).
	PTCActive = []string{"run_script"}
	// Companions is TOOL_COMPANIONS, in its order.
	Companions = []struct {
		Parent string
		With   []string
	}{{"Bash", []string{"BashOutput", "KillShell"}}, {"Task", []string{"TaskOutput"}}}
)

// artifactTools is turn-tool-gate.ts ARTIFACT_TOOLS.
var artifactTools = []string{"Write", "Edit", "Read", "Glob", "Bash", "Skill"}

// GateChosenTools is gateChosenTools over the catalog's names (in order):
// the gated catalog and the active list Node hands the model.
func GateChosenTools(catalog, active, toolKeys, skillRequired []string, artifacts bool) (gated, activeOut []string) {
	want := newNameSet()
	for _, group := range [][]string{toolKeys, skillRequired, AlwaysActive} {
		for _, k := range group {
			want.add(k)
		}
	}
	if artifacts {
		for _, k := range artifactTools {
			want.add(k)
		}
	}
	available := map[string]bool{}
	for _, n := range catalog {
		available[n] = true
	}
	// want.delete('ToolSearch'), then expandActiveToolCompanions.
	allow := newNameSet()
	for _, k := range want.list {
		if k != "ToolSearch" {
			allow.add(k)
		}
	}
	for _, c := range Companions {
		if !allow.has[c.Parent] {
			continue
		}
		for _, k := range c.With {
			if available[k] {
				allow.add(k)
			}
		}
	}
	in := map[string]bool{}
	gated = []string{}
	for _, n := range catalog {
		if allow.has[n] && !in[n] {
			in[n] = true
			gated = append(gated, n)
		}
	}
	out := newNameSet()
	for _, n := range active {
		if in[n] {
			out.add(n)
		}
	}
	for _, n := range allow.list {
		if in[n] {
			out.add(n)
		}
	}
	return gated, append([]string{}, out.list...)
}

// nameSet is a JS Set of strings.
type nameSet struct {
	list []string
	has  map[string]bool
}

func newNameSet() *nameSet { return &nameSet{has: map[string]bool{}} }

func (o *nameSet) add(s string) {
	if !o.has[s] {
		o.has[s] = true
		o.list = append(o.list, s)
	}
}
