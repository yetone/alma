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
		r.a.bots.roles.Roles = roleFixtures()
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

// Which repository a pasted link is for, and what isn't a link at all.
func TestBotRoleLink(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/me/team":                            "me/team",
		"  github.com/me/team/tree/main/design ":                "me/team",
		"https://www.github.com/me/team.git?tab=readme":         "me/team",
		"https://raw.githubusercontent.com/me/team/main/a/b.md": "me/team",
		"https://github.com/me":                                 "",
		"https://gitlab.com/me/team":                            "",
		"me/team":                                               "",
		"github":                                                "",
		"":                                                      "",
	} {
		if got := botRoleLink(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// A GitHub link pasted into the search brings its role files in; the same
// link again updates them or takes them off.
func TestBotRoleImportFromALink(t *testing.T) {
	for _, dark := range []bool{false, true} {
		tail := "-light"
		if dark {
			tail = "-dark"
		}
		r := newRoomCreateRig(t, dark)
		r.a.bots.roles.Collections = []api.BotRoleCollection{}
		r.a.botRoomCreateOpen("rm1")
		r.until(t, "the button with no role files yet", func() bool { return r.tt.HasText("Role file") })
		r.tt.Click("Role file")
		r.until(t, "the hint", func() bool { return r.tt.HasText("Paste a GitHub link to import role files") })
		r.frames(10)
		artThumbShot(t, r.tt, "role-import-empty"+tail)
		r.tt.Type("https://github.com/me/none")
		r.until(t, "the offer", func() bool { return r.tt.HasText("Import me/none") })
		r.mu.Lock()
		r.roles = `404 {"error":"no"}`
		r.mu.Unlock()
		r.tt.Click("Import me/none")
		r.until(t, "the reason", func() bool { return r.tt.HasText("GitHub has no public repository or branch at this link") })
		r.frames(10)
		artThumbShot(t, r.tt, "role-import-failed"+tail)

		p := &r.a.bots.roomCreate.role
		p.pk.search = "https://github.com/me/team"
		r.mu.Lock()
		r.roles = `200 {"roles":[{"name":"Backend Architect","description":"Designs APIs"}],"collections":[{"from":"me/team","count":1}]}`
		r.mu.Unlock()
		r.until(t, "the other offer", func() bool {
			return r.tt.HasText("Import me/team") && !r.tt.HasText("GitHub has no public repository or branch at this link")
		})
		r.tt.Click("Import me/team")
		r.until(t, "the role", func() bool { return r.tt.HasText("Backend Architect") && p.pk.search == "" && p.busy == "" })
		if s := r.sent("POST /api/bots/roles/import"); len(s) != 2 || !strings.Contains(s[1], `"url":"https://github.com/me/team"`) {
			t.Error("sent", s)
		}
		p.role = "Backend Architect"
		p.pk.search = "github.com/ME/team/"
		r.until(t, "both rows", func() bool { return r.tt.HasText("Update ME/team") && r.tt.HasText("Remove ME/team") })
		r.frames(10)
		artThumbShot(t, r.tt, "role-import-again"+tail)
		r.mu.Lock()
		r.roles = `200 {"roles":[],"collections":[]}`
		r.mu.Unlock()
		r.tt.Click("Remove ME/team")
		r.until(t, "none left", func() bool { return len(r.a.bots.roles.Roles) == 0 && p.busy == "" })
		if s := r.sent("POST /api/bots/roles/remove"); len(s) != 1 || !strings.Contains(s[0], `"from":"ME/team"`) {
			t.Error("sent", s)
		}
		if p.role != "" {
			t.Error("a role that is gone is still picked:", p.role)
		}
	}
}
