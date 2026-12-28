package acpsession

import (
	"reflect"
	"testing"

	"github.com/yetone/alma/server-go/ai/jsjson"
)

func decode(t *testing.T, s string) any {
	t.Helper()
	v, err := jsjson.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestParseElicitationTwoQuestions(t *testing.T) {
	req := decode(t, `{"mode":"form","message":"Answer these","requestedSchema":{"type":"object","properties":{
		"question_1":{"type":"string","title":"Lang","description":"Which language?","oneOf":[
			{"const":"Go","title":"Go — fast builds"},
			{"const":"Rust","title":"Rust","_meta":{"_claude/askUserQuestionOption":{"description":"safe","preview":"fn main(){}"}}}]},
		"question_1_custom":{"type":"string","title":"Other"},
		"question_0":{"type":"array","title":"Tools","description":"Which tools?","items":{"anyOf":[{"const":"vim"},{"const":"emacs","title":"emacs — an OS"}]}}}}}`)
	p := ParseElicitation(req)
	if p == nil {
		t.Fatal("nil")
	}
	if !reflect.DeepEqual(p.FieldKeys, []string{"question_1", "question_0"}) || *p.CustomFieldKeys[0] != "question_1_custom" || p.CustomFieldKeys[1] != nil {
		t.Fatalf("%v %v", p.FieldKeys, p.CustomFieldKeys)
	}
	q0, q1 := p.Questions[0], p.Questions[1]
	if q0.Question != "Which language?" || q0.Header != "Lang" || q0.MultiSelect || !q0.AllowCustomAnswer {
		t.Fatalf("%+v", q0)
	}
	if !reflect.DeepEqual(q0.Options, []QuestionOption{{Label: "Go", Description: "fast builds"}, {Label: "Rust", Description: "safe", Preview: "fn main(){}"}}) {
		t.Fatalf("%+v", q0.Options)
	}
	if !q1.MultiSelect || !q1.AllowCustomAnswer || q1.Options[1].Description != "an OS" {
		t.Fatalf("%+v", q1)
	}
	content := ElicitationResponseContent(p, []QuestionAnswer{{Selected: []string{"Go"}, Custom: "  Zig "}, {Selected: []string{"vim", "", "emacs"}}})
	if got := jsjson.MarshalString(content); got != `{"question_1_custom":"Zig","question_0":["vim","emacs"]}` {
		t.Fatal(got)
	}
	content = ElicitationResponseContent(p, []QuestionAnswer{{Selected: []string{"Rust", "Go"}}})
	if got := jsjson.MarshalString(content); got != `{"question_1":"Rust"}` {
		t.Fatal(got)
	}
}

func TestParseElicitationSingleAndRejects(t *testing.T) {
	p := ParseElicitation(decode(t, `{"mode":"form","message":"Pick one","requestedSchema":{"properties":{"q":{"title":"H","description":"D","enum":["a","b"]}}}}`))
	if p == nil || p.Questions[0].Question != "Pick one" || p.Questions[0].AllowCustomAnswer || len(p.Questions[0].Options) != 2 {
		t.Fatalf("%+v", p)
	}
	for _, s := range []string{
		`{"mode":"url","url":"https://x"}`,
		`{"mode":"form","requestedSchema":{"properties":{"name":{"type":"string"}}}}`,
		`{"mode":"form"}`,
		`"x"`,
	} {
		if ParseElicitation(decode(t, s)) != nil {
			t.Fatal(s)
		}
	}
}

// MiniMax Code's ask_user, as `mcode acp` sends it (yetone/alma#334).
const minimaxQuestionParams = `{"sessionId":"mvs_0764a420a2294f4e93ba97189c361974","toolCall":{"toolCallId":"ask_4fbd4cf4a1dd3732c320ebff","title":"你更喜欢哪种水果？","kind":"other","status":"pending"},"options":[
	{"optionId":"questionnaire:ask_4fbd4cf4a1dd3732c320ebff:q1_d14a4421_opt1","name":"苹果","kind":"allow_once"},
	{"optionId":"questionnaire:ask_4fbd4cf4a1dd3732c320ebff:q1_d14a4421_opt2","name":"香蕉","kind":"allow_once"},
	{"optionId":"questionnaire:ask_4fbd4cf4a1dd3732c320ebff:cancel","name":"Reply in chat instead","kind":"reject_once"}]}`

func TestParsePermissionOptions(t *testing.T) {
	params := toPlain(jobj(t, minimaxQuestionParams))
	tc, _ := params["toolCall"].(map[string]any)
	options, _ := params["options"].([]any)
	q := ParsePermissionOptions(tc, options)
	if q == nil {
		t.Fatal("questionnaire not detected")
	}
	if q.Question.Question != "你更喜欢哪种水果？" || q.Question.MultiSelect || q.Question.AllowCustomAnswer {
		t.Fatalf("question %+v", q.Question)
	}
	if !reflect.DeepEqual(q.Question.Options, []QuestionOption{{Label: "苹果"}, {Label: "香蕉"}}) {
		t.Fatalf("options %+v", q.Question.Options)
	}
	if q.OptionIDs["苹果"] != "questionnaire:ask_4fbd4cf4a1dd3732c320ebff:q1_d14a4421_opt1" ||
		q.OptionIDs["香蕉"] != "questionnaire:ask_4fbd4cf4a1dd3732c320ebff:q1_d14a4421_opt2" {
		t.Fatalf("option ids %v", q.OptionIDs)
	}
	if q.RejectID != "questionnaire:ask_4fbd4cf4a1dd3732c320ebff:cancel" {
		t.Fatalf("reject id %q", q.RejectID)
	}

	// The heuristic without the questionnaire: prefix: kind "other" with two
	// distinct allow_once choices.
	heuristic := ParsePermissionOptions(map[string]any{"kind": "other", "title": "Pick one"}, []any{
		map[string]any{"optionId": "a", "name": "Alpha", "kind": "allow_once"},
		map[string]any{"optionId": "b", "name": "Beta", "kind": "allow_once"},
		map[string]any{"optionId": "r", "name": "No", "kind": "reject_once"},
	})
	if heuristic == nil || len(heuristic.Question.Options) != 2 || heuristic.OptionIDs["Beta"] != "b" || heuristic.RejectID != "r" {
		t.Fatalf("heuristic %+v", heuristic)
	}

	// The questionnaire: prefix alone identifies the request, even with one choice.
	prefixed := ParsePermissionOptions(map[string]any{"kind": "execute", "title": "Q"}, []any{
		map[string]any{"optionId": "questionnaire:x:1", "name": "Only", "kind": "allow_once"},
	})
	if prefixed == nil || len(prefixed.Question.Options) != 1 {
		t.Fatalf("prefixed %+v", prefixed)
	}

	for name, c := range map[string]struct {
		tc      map[string]any
		options []any
	}{
		"ordinary bash approval": {
			map[string]any{"kind": "execute", "title": "Bash"},
			[]any{
				map[string]any{"optionId": "o-once", "name": "Allow", "kind": "allow_once"},
				map[string]any{"optionId": "o-always", "name": "Always", "kind": "allow_always"},
				map[string]any{"optionId": "o-rej", "name": "Deny", "kind": "reject_once"},
			},
		},
		"other with one allow_once": {
			map[string]any{"kind": "other", "title": "Q"},
			[]any{
				map[string]any{"optionId": "a", "name": "Alpha", "kind": "allow_once"},
				map[string]any{"optionId": "r", "name": "No", "kind": "reject_once"},
			},
		},
		"other with duplicate allow_once names": {
			map[string]any{"kind": "other", "title": "Q"},
			[]any{
				map[string]any{"optionId": "a", "name": "Same", "kind": "allow_once"},
				map[string]any{"optionId": "b", "name": "Same", "kind": "allow_once"},
			},
		},
		"other without a title": {
			map[string]any{"kind": "other"},
			[]any{
				map[string]any{"optionId": "a", "name": "Alpha", "kind": "allow_once"},
				map[string]any{"optionId": "b", "name": "Beta", "kind": "allow_once"},
			},
		},
		"questionnaire prefix with only a reject": {
			map[string]any{"kind": "other", "title": "Q"},
			[]any{map[string]any{"optionId": "questionnaire:x:cancel", "name": "Reply in chat instead", "kind": "reject_once"}},
		},
	} {
		if got := ParsePermissionOptions(c.tc, c.options); got != nil {
			t.Errorf("%s: detected %+v", name, got)
		}
	}
}

func TestParsePermissionMetaClaude(t *testing.T) {
	p := ParsePermissionMeta(decode(t, `{"claudeCode":{"askUserQuestion":{"allowCustomAnswer":true,"questions":[
		{"question":"Q1?","header":"Same","multiSelect":true,"options":[{"label":"a","description":"A"}]},
		{"question":"Q1?","header":"Same","options":[{"label":"b"}]},
		{"question":"Q3?","header":"H3","options":[]}]}}}`))
	if p == nil || p.Source != "claude" || p.Kind != "permission" {
		t.Fatalf("%+v", p)
	}
	if !reflect.DeepEqual(p.AnswerKeys, []string{"0", "1", "Q3?"}) || !p.Questions[0].MultiSelect || !p.Questions[1].AllowCustomAnswer {
		t.Fatalf("%+v", p)
	}
	meta := PermissionOutcomeMeta(p, []QuestionAnswer{{Selected: []string{"a"}}, {}, {Custom: "mine"}})
	if got := jsjson.MarshalString(meta); got != `{"claudeCode":{"askUserQuestion":{"answers":{"0":["a"],"Q3?":"mine"}}}}` {
		t.Fatal(got)
	}
	if ParsePermissionMeta(decode(t, `{"claudeCode":{"askUserQuestion":{"questions":[{"question":"q","header":"h","options":[{"label":5}]}]}}}`)) != nil {
		t.Fatal("bad option accepted")
	}
}

func TestParsePermissionMetaCodex(t *testing.T) {
	p := ParsePermissionMeta(decode(t, `{"codex":{"requestUserInput":{"questions":[
		{"id":"tok","question":"Token?","header":"Auth","is_secret":true,"isOther":true},
		{"id":"env","question":"Env?","header":"Env","options":[{"label":"prod"},{"label":"dev"}]}]}}}`))
	if p == nil || p.Source != "codex" || !*p.Questions[0].IsSecret || !p.Questions[0].AllowCustomAnswer || p.Questions[1].MultiSelect {
		t.Fatalf("%+v", p)
	}
	if !reflect.DeepEqual(p.AnswerKeys, []string{"tok", "env"}) {
		t.Fatal(p.AnswerKeys)
	}
	meta := PermissionOutcomeMeta(p, []QuestionAnswer{{Custom: "s3cret"}, {Selected: []string{"dev"}}})
	if got := jsjson.MarshalString(meta); got != `{"codex":{"requestUserInput":{"answers":{"tok":{"answers":["s3cret"]},"env":{"answers":["dev"]}}}}}` {
		t.Fatal(got)
	}
	if ParsePermissionMeta(decode(t, `{"codex":{"requestUserInput":{"questions":[{"id":"x","question":"q","header":"h","options":null}]}}}`)) != nil {
		t.Fatal("null options accepted")
	}
	if ParsePermissionMeta(decode(t, `{"other":{}}`)) != nil || ParsePermissionMeta(nil) != nil {
		t.Fatal("non-question meta")
	}
}
