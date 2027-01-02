package herdr

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/routetest"
)

const (
	dimTestOwn     = "78d400dd-f7ce-475c-8ea3-36a20b441f59"
	dimTestSession = "11111111-2222-4333-8444-555555555555"
)

// dimTestHome is a Dim with a list of models and a session on gpt-5.2.
func dimTestHome(t *testing.T) (home, db string) {
	t.Helper()
	home = t.TempDir()
	db = filepath.Join(home, ".dimcode-alpha", "rust", "dimcode.sqlite")
	if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
		t.Fatal(err)
	}
	c, err := sql.Open("sqlite3", "file:"+db+"?_journal_mode=WAL")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	entry := func(name, reasoning string) string {
		return `{"displayName":"` + name + `","capabilities":{"contextWindow":1000,"maxOutputTokens":100},"metadata":{"reasoning":` + reasoning + `}}`
	}
	for _, q := range [][]any{
		{"CREATE TABLE providers (provider_id TEXT, revision INTEGER, record TEXT)"},
		{"CREATE TABLE provider_models (provider_id TEXT, source TEXT, model_id TEXT, position INTEGER, entry TEXT)"},
		{"CREATE TABLE provider_model_state (provider_id TEXT, field TEXT, position INTEGER, value TEXT)"},
		{"CREATE TABLE provider_selections (scope TEXT, provider_id TEXT, model_id TEXT, revision INTEGER)"},
		{"CREATE TABLE timeline_events (session_id TEXT, branch_id TEXT, sequence INTEGER, last_sequence INTEGER, kind TEXT, body TEXT)"},
		{"INSERT INTO providers VALUES ('openai', 1, '{\"displayName\":\"OpenAI\"}'), (?, 1, '{\"displayName\":\"relay\"}')", dimTestOwn},
		{"INSERT INTO provider_models VALUES ('openai', 'default', 'gpt-5.2', 0, ?)", entry("GPT-5.2", `{"supported":true,"effortOptions":["low","high"],"defaultEnabled":true,"effort":"high"}`)},
		{"INSERT INTO provider_models VALUES ('openai', 'default', 'gpt-mini', 1, ?)", entry("", `{"supported":false}`)},
		{"INSERT INTO provider_models VALUES (?, 'user', 'team/think', 0, ?)", dimTestOwn, entry("Think", `{"supported":true,"effortOptions":["max","low"]}`)},
		{"INSERT INTO provider_models VALUES (?, 'user', 'gpt-5.2', 1, ?)", dimTestOwn, entry("", `{}`)},
		{"INSERT INTO provider_selections VALUES ('global', 'openai', 'gpt-5.2', 1)"},
		{"INSERT INTO timeline_events VALUES (?, 'main', 1, 1, 'context/configured', ?)", dimTestSession,
			`{"record":{"event":{"data":{"settings":{"providerId":"openai","modelId":"gpt-5.2","config":{"reasoning":{"effort":"low"}}}}}}}`},
	} {
		if _, err := c.Exec(q[0].(string), q[1:]...); err != nil {
			t.Fatal(q[0], err)
		}
	}
	return home, db
}

func TestDimModelList(t *testing.T) {
	home, _ := dimTestHome(t)
	s := &Service{}
	roots := AgentConfigRoots{Home: home, Env: map[string]string{}}
	list, loading := s.agentModels("dim", roots, false, false)
	if loading || len(list) != 4 {
		t.Fatalf("%v %+v", loading, list)
	}
	var got []string
	for _, m := range list {
		got = append(got, m.ID+"|"+m.Group+"|"+m.Label+"|"+strings.Join(m.Efforts, ",")+"|"+m.DefaultEffort)
	}
	want := "relay/gpt-5.2|relay|gpt-5.2|| relay/team/think|relay|Think|low,max| openai/gpt-5.2|OpenAI|GPT-5.2|low,high|high openai/gpt-mini|OpenAI|gpt-mini||"
	if have := strings.Join(got, " "); sortedWords(have) != sortedWords(want) {
		t.Errorf("list\n%s\nwant\n%s", have, want)
	}
	if c := AgentCurrentWithModels("dim", roots, list); c.Model != "openai/gpt-5.2" || c.Effort != "high" {
		t.Errorf("starts on %+v", c)
	}
	roots.Wsl = "Ubuntu"
	if list, _ := s.agentModels("dim", roots, false, false); len(list) != 0 {
		t.Errorf("the list of another Dim: %+v", list)
	}
}

func sortedWords(s string) string {
	w := strings.Fields(s)
	for i := range w {
		for j := i + 1; j < len(w); j++ {
			if w[j] < w[i] {
				w[i], w[j] = w[j], w[i]
			}
		}
	}
	return strings.Join(w, " ")
}

func refusedWith(err error, words string) bool {
	var e *RPCError
	return errors.As(err, &e) && e.Code == "dim_model" && strings.Contains(e.Message, words)
}

func TestDimStart(t *testing.T) {
	_, db := dimTestHome(t)
	r := &CallRouter{Dim: &DimChats{Db: func() string { return db }}}
	for _, c := range []struct{ kind, args, want, refused string }{
		{"dim", "--model openai/gpt-5.2 --effort low --permission ask", "--provider openai --model gpt-5.2 --effort low --permission ask", ""},
		{"dim", "--model relay/team/think", "--provider " + dimTestOwn + " --model team/think", ""},
		{"dim", "--model=" + dimTestOwn + "/team/think --effort=max", "--provider " + dimTestOwn + " --model team/think --effort max", ""},
		{"dim", "--model GPT-mini", "--provider openai --model gpt-mini", ""},           // only one provider has it
		{"dim", "--effort high", "--provider openai --model gpt-5.2 --effort high", ""}, // on the one it starts on
		{"dim", "--model gpt-5.2", "", "no model gpt-5.2"},                              // two have it
		{"dim", "--model openai/gpt-9", "", "no model openai/gpt-9"},
		{"dim", "--model openai/gpt-5.2 --effort max", "", "are low, high, not max"},
		{"dim", "--model openai/gpt-mini --effort low", "", "no thinking levels"},
		{"dim", "--provider openai --model gpt-9", "", ""}, // Dim's own words are left alone
		{"dim", "--permission ask", "", ""},
		{"codex", "--model openai/gpt-5.2", "", ""},
	} {
		args, changed, err := r.dimStart(obj("kind", c.kind, "args", strs(strings.Fields(c.args))))
		if c.refused != "" {
			if !refusedWith(err, c.refused) {
				t.Errorf("%s: %v %v", c.args, args, err)
			}
			continue
		}
		if err != nil || changed != (c.want != "") || strings.Join(args, " ") != c.want {
			t.Errorf("%s: %q %v %v", c.args, strings.Join(args, " "), changed, err)
		}
	}
	// A provider a person added is another one on another computer.
	if args, ok, err := dimStartOn("box", nil, "openai/gpt-5.2", "low", []string{"-x"}); err != nil || !ok || strings.Join(args, " ") != "--provider openai --model gpt-5.2 --effort low -x" {
		t.Errorf("there: %v %v %v", args, ok, err)
	}
	if _, _, err := dimStartOn("box", nil, dimTestOwn+"/x", "", nil); !refusedWith(err, "this computer's Dim") {
		t.Errorf("there: %v", err)
	}
}

func TestDimPrompt(t *testing.T) {
	_, db := dimTestHome(t)
	status, session, agent, title := "idle", dimTestSession, "dim", "DIM | Fix the tests"
	var reopened []string
	r := &CallRouter{
		Snapshot: func() *jsonx.Object {
			pane := obj("pane_id", "p1", "agent", agent, "agent_status", status, "terminal_title", title)
			if session != "" {
				pane.Set("agent_session", obj("agent", "dim", "kind", "id", "value", session))
			}
			return obj("panes", []any{pane})
		},
		Dim: &DimChats{Db: func() string { return db }, Reopen: func(pane, session string, flags []string) error {
			reopened = append(reopened, pane+" "+session+" "+strings.Join(flags, " "))
			return nil
		}},
	}
	say := func(text, want, refused string) {
		t.Helper()
		reopened = nil
		done, err := r.dimPrompt(obj("target", "p1", "text", text))
		if refused != "" {
			if !done || !refusedWith(err, refused) || reopened != nil {
				t.Errorf("%s: %v %v %v", text, done, err, reopened)
			}
			return
		}
		if want != "" {
			want = "p1 " + dimTestSession + " " + want
		}
		if !done || err != nil || strings.Join(reopened, "; ") != want {
			t.Errorf("%s: %v %v %q", text, done, err, reopened)
		}
	}
	say("/model relay/team/think", "--provider "+dimTestOwn+" --model team/think --effort low", "") // it has the level too
	say("/model openai/gpt-mini", "--provider openai --model gpt-mini", "")
	say("/model openai/gpt-5.2", "", "") // it is on it
	say("/model nope", "", "no model nope")
	say("/effort high", "--provider openai --model gpt-5.2 --effort high", "")
	say("/effort default", "--provider openai --model gpt-5.2", "")
	say("/effort low", "", "")
	say("/effort max", "", "are low, high, not max")
	status = "working"
	say("/model openai/gpt-mini", "", "at work")
	status, title = "idle", ""
	say("/model openai/gpt-mini", "", "starting")
	session, title = "", "DIM"
	say("/model openai/gpt-mini", "", "a message first")
	session = dimTestSession
	for _, text := range []string{"/model", "/models", "/effort", "/compact", "hello /model x"} {
		if done, err := r.dimPrompt(obj("target", "p1", "text", text)); done || err != nil {
			t.Errorf("%s is Dim's own: %v %v", text, done, err)
		}
	}
	agent = "claude"
	if done, _ := r.dimPrompt(obj("target", "p1", "text", "/model openai/gpt-mini")); done {
		t.Error("a Claude Code's model")
	}
}

// Switching opens the same session again with the new model's flags, the
// person's own kept, and brings the chat back when Dim won't start on them.
func TestDimReopen(t *testing.T) {
	for _, refuses := range []bool{false, true} {
		f := newHub()
		gets, procs := 0, 0
		f.calls["pane.get"] = func(*jsonx.Object) (any, *jsonx.Object) {
			gets++
			if gets == 2 {
				return map[string]any{"pane": map[string]any{"agent": nil, "foreground_cwd": "/w/plain"}}, nil
			}
			return map[string]any{"pane": map[string]any{"agent": "dim", "foreground_cwd": "/w/plain"}}, nil
		}
		f.calls["pane.process_info"] = func(*jsonx.Object) (any, *jsonx.Object) {
			procs++
			if procs == 1 {
				return map[string]any{"process_info": map[string]any{"shell_pid": 50.0, "foreground_process_group_id": 100.0,
					"foreground_processes": []any{map[string]any{"pid": 100.0, "argv": []any{"dima", "--permission", "ask", "--provider", "openai", "--model", "gpt-5.2"}, "cwd": "/w/plain"}}}}, nil
			}
			return map[string]any{"process_info": map[string]any{"shell_pid": 50.0, "foreground_process_group_id": 50.0, "foreground_processes": []any{}}}, nil
		}
		f.calls["pane.send_keys"] = func(*jsonx.Object) (any, *jsonx.Object) { return nil, nil }
		f.calls["pane.send_text"] = f.calls["pane.send_keys"]
		var starts []string
		f.calls["agent.start"] = func(p *jsonx.Object) (any, *jsonx.Object) {
			starts = append(starts, js(p.Val("args")))
			if refuses && len(starts) == 1 {
				return nil, obj("code", "agent_exited", "message", "Dim ended")
			}
			return map[string]any{}, nil
		}
		list := newHubRig(t, snapsClient(mustParseObj(t, `{"panes":[{"pane_id":"p1","agent":"dim","agent_session":{"agent":"dim","kind":"id","value":"`+dimTestSession+`"}}]}`)), nil)
		list.hub.Start()
		list.clock.Advance(0)
		reg, s := hubReg(f)
		s.Runtime = &Runtime{Hub: list.hub}
		err := s.DimChats().Reopen("p1", dimTestSession, []string{"--provider", "openai", "--model", "gpt-mini"})
		onNew := `["--permission","ask","--resume","` + dimTestSession + `","--provider","openai","--model","gpt-mini"]`
		asItWas := `["--permission","ask","--resume","` + dimTestSession + `"]`
		want := onNew
		if refuses {
			want += " " + asItWas
		}
		if (err != nil) != refuses || strings.Join(starts, " ") != want {
			t.Errorf("refuses %v: %v\n%s\nwant\n%s", refuses, err, strings.Join(starts, "\n"), want)
		}
		if refuses {
			continue
		}
		// The next restart has nothing of it: the session knows its model.
		gets, procs, starts = 0, 0, nil
		routetest.Obj(t, reg, "POST", "/api/herdr/restart-agent", `{"pane_id":"p1"}`, 200)
		if strings.Join(starts, " ") != asItWas {
			t.Errorf("later: %v", starts)
		}
	}
}

// A window where nothing was said yet has no session: the folder's newest is
// an earlier conversation, and a switch of the model opened that one.
func TestDimNothingSaidYet(t *testing.T) {
	sessions := []herdrtranscript.OpencodeSessionCandidate{{ID: "old", Title: "Fix the tests", TimeUpdated: 900}}
	s := NewPaneSources(PaneSourcesOptions{
		Home:   t.TempDir(),
		Getenv: func(string) string { return "" },
		RawSnapshot: func() *jsonx.Object {
			return obj("panes", []any{obj("pane_id", "p1", "agent", "dim", "cwd", "/w")})
		},
	})
	s.dim.in = func(string) []herdrtranscript.OpencodeSessionCandidate { return sessions }
	s.dim.named = func(string) []herdrtranscript.OpencodeSessionCandidate { return nil }
	look := func(title, want string) {
		t.Helper()
		if got := s.resolveTitled(s.dim, "p1", "/w", title, 0); got != want {
			t.Errorf("%q: %q, want %q", title, got, want)
		}
	}
	look("DIM", "")
	sessions = append([]herdrtranscript.OpencodeSessionCandidate{{ID: "new", Title: "hello", TimeUpdated: 950}}, sessions...)
	look("DIM | hello", "new")
	sessions[0].Title = "A greeting" // named between two looks
	look("DIM | hello", "new")
	look("DIM | A greeting", "new")
	look("DIM", "") // after /new
	look("DIM | Fix the tests", "old")
}
