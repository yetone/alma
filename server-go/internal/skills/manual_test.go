package skills

import "testing"

// Discord (cgyy): the same cases as electron/skills/skillsManager.manualOnly
// .test.ts's messageNamesSkill test — the /skills: pick, its <name> token, or
// /name, and nothing else.
func TestMessageNamesSkill(t *testing.T) {
	sk := NamedSkill{ID: "id1", Name: "deploy-prod"}
	picked := []NamedSkill{{ID: "id1", Name: "deploy-prod"}}
	for _, c := range []struct {
		text   string
		picked []NamedSkill
		want   bool
	}{
		{"run it", picked, true},
		{"<deploy-prod> now", nil, true},
		{"/deploy-prod", nil, true},
		{"please /Deploy-Prod staging", nil, true},
		{"/skills:deploy-prod", nil, true},
		{"deploy to prod", nil, false},
		{"/deploy-production", nil, false},
		{"see a/deploy-prod", nil, false},
	} {
		if got := MessageNamesSkill(c.text, c.picked, sk.ID, sk.Name); got != c.want {
			t.Errorf("MessageNamesSkill(%q, %v) = %v, want %v", c.text, c.picked, got, c.want)
		}
	}
	// Picked by id or by name; another skill's pick names nothing.
	if !MessageNamesSkill("run it", []NamedSkill{{ID: "id1"}}, sk.ID, sk.Name) {
		t.Error("picked by id: not named")
	}
	if !MessageNamesSkill("run it", []NamedSkill{{Name: "deploy-prod"}}, sk.ID, sk.Name) {
		t.Error("picked by name: not named")
	}
	if MessageNamesSkill("run it", []NamedSkill{{ID: "other", Name: "other"}}, sk.ID, sk.Name) {
		t.Error("another skill's pick names it")
	}
}
