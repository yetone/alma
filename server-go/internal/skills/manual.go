package skills

// A manual-only skill (disable-model-invocation, scan.go's manualOnly) is the
// user's to run: offered to the model only when the turn's user message names
// it. manualSkills.ts's messageNamesSkill, in Go.

import (
	"regexp"
	"strings"
)

// NamedSkill is one skill picked in the composer's /skills: list
// (metadata.slashSelectedSkills).
type NamedSkill struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// MessageNamesSkill is manualSkills.ts's messageNamesSkill: whether the user's
// message names the skill — picked in the composer's /skills: list
// (slashSelectedSkills, and its <name> token) or typed as Claude Code's /name
// (or /skills:name).
func MessageNamesSkill(text string, picked []NamedSkill, id, name string) bool {
	for _, p := range picked {
		if p.ID == id || p.Name == name {
			return true
		}
	}
	lname := strings.ToLower(name)
	lower := strings.ToLower(text)
	if strings.Contains(lower, "<"+lname+">") {
		return true
	}
	// (^|\s)/(skills:)?<name>(?=\s|$): the trailing \s is part of the match
	// here, where JS's lookahead would leave it for the next match.
	re, err := regexp.Compile(`(^|\s)/(skills:)?` + regexp.QuoteMeta(lname) + `(\s|$)`)
	if err != nil {
		return false
	}
	return re.MatchString(lower)
}
