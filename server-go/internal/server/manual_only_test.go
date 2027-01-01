package server

import (
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/skills"
)

// pickedSkillsOf reads the message's metadata.slashSelectedSkills, the
// composer's /skills: picks: the manual-only skills it names.
func TestPickedSkillsOf(t *testing.T) {
	msg := func(raw string) *jsonx.Object {
		t.Helper()
		v, err := jsonx.Parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		o, _ := jsonx.AsObject(v)
		return o
	}
	got := pickedSkillsOf(msg(`{"metadata":{"slashSelectedSkills":[{"id":"a","name":"deploy"},{"id":"b"},{"name":"only"},{"id":"","name":""},"x",null]}}`))
	want := []skills.NamedSkill{{ID: "a", Name: "deploy"}, {ID: "b"}, {Name: "only"}}
	if len(got) != len(want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %+v want %+v", got, want)
		}
	}
	if p := pickedSkillsOf(msg(`{"metadata":{}}`)); p != nil {
		t.Fatalf("no picks: %+v", p)
	}
	if p := pickedSkillsOf(msg(`{}`)); p != nil {
		t.Fatalf("no metadata: %+v", p)
	}
}

// lastUserMessage is the last message whose role is user.
func TestLastUserMessage(t *testing.T) {
	msg := func(raw string) *jsonx.Object {
		t.Helper()
		v, err := jsonx.Parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		o, _ := jsonx.AsObject(v)
		return o
	}
	msgs := []*jsonx.Object{msg(`{"role":"user","id":"u1"}`), msg(`{"role":"assistant"}`), msg(`{"role":"user","id":"u2"}`)}
	if m := lastUserMessage(msgs); m == nil || m.Val("id") != "u2" {
		t.Fatalf("last user message: %v", m)
	}
	if m := lastUserMessage([]*jsonx.Object{msg(`{"role":"assistant"}`)}); m != nil {
		t.Fatalf("no user message: %v", m)
	}
	if m := lastUserMessage(nil); m != nil {
		t.Fatalf("no messages: %v", m)
	}
}
