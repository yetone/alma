package turnprep

import (
	"slices"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

// NativeSkills (G7 part 4) is goNativeSkillsConfig (server.ts) built in Go:
// sorted is Go's skills cache in getAllSkills order (the turn's skills
// section loaded it for the turn's workspace), req the turn_prompt skills
// section's body (Node's enabledIds/unofferedIds and the thread's
// selection), ids the turn's skills (Go's skills answer, effectiveSkillIds),
// boundary the project's restricted.skills with its label (nil: none), and
// named the manual-only skills the turn's user message names (skills.
// MessageNamesSkill) — goNativeSkillsConfig's manualOnly is true for the
// other manual-only ones. A why means Node's block is borrowed.
func NativeSkills(sorted []*jsonx.Object, req *jsonx.Object, ids []string, boundaryName string, boundary []string, named map[string]bool) (*nodebridge.TurnNativeSkills, string) {
	if req == nil {
		return nil, "no skills section"
	}
	enabled, ok1 := stringList(req.Val("enabledIds"))
	unoffered, ok2 := stringList(req.Val("unofferedIds"))
	if !ok1 || !ok2 {
		return nil, "no enabledIds/unofferedIds"
	}
	held := map[string]bool{}
	want := map[string]bool{}
	for _, id := range unoffered {
		held[id], want[id] = true, true
	}
	for _, id := range enabled {
		want[id] = true
	}
	out := &nodebridge.TurnNativeSkills{List: []nodebridge.TurnNativeSkill{}, Available: []string{}}
	n := 0
	for _, sk := range sorted {
		id, ok1 := sk.Val("id").(string)
		name, ok2 := sk.Val("name").(string)
		path, ok3 := sk.Val("path").(string)
		on, ok4 := sk.Val("enabled").(bool)
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return nil, "a skill whose id, name, path or enabled is not Node's type"
		}
		manual, _ := sk.Val("manualOnly").(bool)
		out.List = append(out.List, nodebridge.TurnNativeSkill{ID: id, Name: name, Path: path, Enabled: on, ManualOnly: manual && !named[name]})
		if !on {
			continue
		}
		if !want[id] {
			return nil, "Go's enabled skills are not Node's"
		}
		n++
		if !held[id] {
			out.Available = append(out.Available, name)
		}
	}
	if n != len(want) {
		return nil, "Go's enabled skills are not Node's"
	}
	if len(boundary) > 0 {
		out.Boundary = &nodebridge.TurnSkillBoundary{WorkspaceName: boundaryName, Skills: slices.Clone(boundary)}
	}
	// turnSkillAllow: a chat that chose its skills (a non-empty selection,
	// or skills chosen off) allows only the turn's own.
	sel := req.Val("threadSkillIds")
	def, _ := req.Val("defaultSkillSelection").(string)
	if _, isList := sel.([]any); isList || (sel == nil && def == "none") {
		allow := append([]string{}, ids...)
		out.Allow = &allow
	}
	return out, ""
}
