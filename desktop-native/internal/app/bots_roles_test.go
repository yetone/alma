package app

import (
	"strings"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func roleFixtures() []api.BotRole {
	return []api.BotRole{
		{Name: "Backend Architect", Description: "Designs APIs, databases and services that stay up"},
		{Name: "Frontend Developer", Description: "Builds interfaces, with accessibility in mind"},
		{Name: "studio:Reality Checker", Source: "plugin", Description: "Asks for proof before a launch"},
		{Name: "小红书运营", Description: "写笔记、选题和封面文案"},
	}
}

// The search looks at names first, then at what the files say.
func TestBotRoleRows(t *testing.T) {
	names := func(rows []api.BotRole) string {
		var out []string
		for _, r := range rows {
			out = append(out, r.Name)
		}
		return strings.Join(out, "|")
	}
	all := roleFixtures()
	if got := names(botRoleRows(all, "  ")); got != "Backend Architect|Frontend Developer|studio:Reality Checker|小红书运营" {
		t.Error("no search:", got)
	}
	if got := names(botRoleRows(all, "DEVELOPER")); got != "Frontend Developer" {
		t.Error("a name:", got)
	}
	if got := names(botRoleRows(all, "选题")); got != "小红书运营" {
		t.Error("a description:", got)
	}
	if got := names(botRoleRows(all, "zzz")); got != "" {
		t.Error("nothing:", got)
	}
}

// A role file fills in the name and the role, lets go of them when picked
// again, and keeps what a person typed over them.
func TestBotRolePickFillsTheForm(t *testing.T) {
	all := roleFixtures()
	var rp botRolePick
	name, desc := "Mine", ""
	rp.pick(all[2], &name, &desc)
	if name != "Reality Checker" || desc != all[2].Description || rp.role != all[2].Name {
		t.Fatalf("picked: %q %q %q", name, desc, rp.role)
	}
	body := map[string]any{}
	rp.into(body)
	if body["role"] != "studio:Reality Checker" {
		t.Error("the body doesn't name the file:", body)
	}
	desc = "My own words"
	rp.pick(all[2], &name, &desc)
	if name != "" || desc != "My own words" || rp.role != "" {
		t.Errorf("let go: %q %q %q", name, desc, rp.role)
	}
	body = map[string]any{}
	if rp.into(body); len(body) != 0 {
		t.Error("nothing picked, yet the body has", body)
	}
}

// The room's new-bot dialog: the button is there only with role files, and
// the bot is made from the one picked.
func TestBotFromRoleFileInTheRoom(t *testing.T) {
	for _, dark := range []bool{false, true} {
		tail := "-light"
		if dark {
			tail = "-dark"
		}
		r := newRoomCreateRig(t, dark)
		r.a.botRoomCreateOpen("rm1")
		r.until(t, "the dialog", func() bool { return r.tt.HasText("Designer") })
		if r.tt.HasText("Role file") {
			t.Fatal("a role file button with no role files")
		}
		r.a.bots.roles = roleFixtures()
		r.until(t, "the button", func() bool { return r.tt.HasText("Role file") })
		r.tt.Click("Role file")
		r.until(t, "the list", func() bool { return r.tt.HasText("Backend Architect") && r.tt.HasText("小红书运营") })
		r.frames(10)
		artThumbShot(t, r.tt, "role-list"+tail)
		r.tt.Type("front")
		r.until(t, "the search", func() bool { return !r.tt.HasText("Backend Architect") && r.tt.HasText("Frontend Developer") })
		r.tt.Click("Frontend Developer")
		r.until(t, "the name", func() bool { return r.a.bots.roomCreate.name == "Frontend Developer" })
		r.frames(12)
		artThumbShot(t, r.tt, "role-picked"+tail)
		r.create()
		r.until(t, "the bot", func() bool { return len(r.sent("POST /api/bots ")) == 1 })
		if got := r.sent("POST /api/bots ")[0]; !strings.Contains(got, `"role":"Frontend Developer"`) ||
			!strings.Contains(got, `"name":"Frontend Developer"`) {
			t.Error("sent", got)
		}
	}
}
