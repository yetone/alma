package server

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai/acp"
	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/acphost"
	"github.com/yetone/alma/server-go/internal/acpsession"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/modelcaps"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/providers"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

// G442: the discovery's launch is the test's plus the key pasted on the
// ACP provider in the agent's own env, the launcher and the npx purge.
func TestG442ACPLaunchKey(t *testing.T) {
	acpsession.ClearAcpProbeCaches()
	t.Cleanup(acpsession.ClearAcpProbeCaches)
	home, bin := t.TempDir(), t.TempDir()
	host := acpsession.Host{GOOS: runtime.GOOS, Home: home, Getenv: func(k string) string {
		if k == "PATH" || k == "Path" {
			return bin
		}
		return ""
	}}
	v, err := jsonx.Parse([]byte(`{"id":"p","type":"acp","acpCommand":"dsh","apiKey":" sk-test-d ","acpEnv":{"X_T":"1"}}`))
	if err != nil {
		t.Fatal(err)
	}
	row, _ := jsonx.AsObject(v)
	byID := func(context.Context, string) (*jsonx.Object, error) { return nil, nil }
	wd := func() (string, error) { return "/srv-cwd", nil }
	ctx := context.Background()

	l, ok := acpLaunch(ctx, row, byID, host, wd, true)
	if !ok || l.APIEnv["DEEPSEEK_API_KEY"] == nil || *l.APIEnv["DEEPSEEK_API_KEY"] != "sk-test-d" || l.APIEnv["X_T"] == nil || l.Purge == nil {
		t.Fatalf("discovery launch: %v %+v", ok, l)
	}
	l, ok = acpTestLaunch(ctx, row, byID, host, wd)
	if !ok || l.APIEnv["DEEPSEEK_API_KEY"] != nil || l.Purge != nil {
		t.Fatalf("test launch: %v %+v", ok, l)
	}
	row.Set("apiKey", 7)
	if _, ok := acpLaunch(ctx, row, byID, host, wd, true); ok {
		t.Error("a non-string key launched")
	}
}

// The version check remembers no agent's command: one installed after it is
// still found.
func TestG442ClaudeVersionRemembersNothing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake programs are shell scripts")
	}
	acpsession.ClearAcpProbeCaches()
	t.Cleanup(acpsession.ClearAcpProbeCaches)
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin") // the first folder Alma looks in
	later := t.TempDir()
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	old := acpPrepHost
	acpPrepHost = func() acpsession.Host {
		return acpsession.Host{GOOS: runtime.GOOS, Home: home, Getenv: func(k string) string {
			return map[string]string{"PATH": later}[k]
		}}
	}
	t.Cleanup(func() { acpPrepHost = old })
	install := func(dir, name, script string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	install(bin, "claude", `echo "$ALMA_TEST_CLAUDE (Claude Code)"`)
	ctx := context.Background()
	for _, c := range []struct{ command, program, version string }{
		{"gemini", "gemini", ""},
		{"claude-code-acp", "acp-extension-claude", "2.1.9"},
	} {
		v, err := jsonx.Parse([]byte(`{"id":"g","type":"acp","acpCommand":"` + c.command + `","acpEnv":{"ALMA_TEST_CLAUDE":"2.1.9"}}`))
		if err != nil {
			t.Fatal(err)
		}
		row, _ := jsonx.AsObject(v)
		if got := (&Server{}).acpClaudeVersionGo(ctx, row, nil).Version; got != c.version {
			t.Errorf("%s: version %q", c.command, got)
		}
		install(later, c.program, "")
		byID := func(context.Context, string) (*jsonx.Object, error) { return nil, nil }
		wd := func() (string, error) { return "/srv-cwd", nil }
		if l, ok := acpLaunch(ctx, row, byID, acpPrepHost(), wd, true); !ok || l.Launcher != "local" {
			t.Errorf("%s installed after the check: %v %+v", c.program, ok, l)
		}
	}
}

// A background discovery's agent gets the Claude Code whose version was read,
// and nothing asks for a version again. A Fetch chooses as a chat does.
func TestG442DiscoverRunsTheClaudeRead(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake programs are shell scripts")
	}
	acpsession.ClearAcpProbeCaches()
	acpsession.ClearClaudeVersionCache()
	t.Cleanup(acpsession.ClearAcpProbeCaches)
	t.Cleanup(acpsession.ClearClaudeVersionCache)
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin") // the first folder Alma looks in
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	cli, asked := filepath.Join(bin, "claude"), filepath.Join(home, "asked")
	for name, script := range map[string]string{
		"acp-extension-claude": "", "claude": "echo >> " + asked + "; . " + bin + "/current"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	prep := acpsession.Host{GOOS: runtime.GOOS, Home: home, Getenv: func(string) string { return "" }}
	old := acpPrepHost
	acpPrepHost = func() acpsession.Host { return prep }
	t.Cleanup(func() { acpPrepHost = old })
	var got string
	host := acphost.New(acphost.Deps{
		DB:      func() *sql.DB { return nil },
		Manager: acpsession.ManagerDeps{Host: prep, TurnDir: t.TempDir(), DisableAutoReaper: true},
		Spawn: func(_ string, _ []string, _ string, env []string, _ io.Writer) (*acp.AgentProcess, error) {
			for _, kv := range env {
				if v, ok := strings.CutPrefix(kv, "CLAUDE_CODE_EXECUTABLE="); ok {
					got = v
				}
			}
			return nil, errors.New("not started")
		},
	})
	t.Cleanup(host.CleanupAll)
	v, err := jsonx.Parse([]byte(`{"id":"c","type":"acp","acpCommand":"claude-code-acp","acpEnv":{"CLAUDE_CODE_EXECUTABLE":""}}`))
	if err != nil {
		t.Fatal(err)
	}
	row, _ := jsonx.AsObject(v)
	probe := (&Server{}).acpClaudeVersionGo(context.Background(), row, nil)
	if err := os.Remove(asked); err != nil || probe.Path != cli {
		t.Fatal(probe.Path, err)
	}
	for _, c := range []struct {
		now, background string
		starts          bool
		version         string
		asked           int
	}{
		{"9.9.9", "0.0.1", false, "", 0}, {"9.9.9", "9.9.9", true, "9.9.9", 0},
		{"0.0.1", "", true, "", 2},      // a Fetch, then the launch, which remembers it
		{"9.9.9", "", true, "9.9.9", 3}, // upgraded behind a shim: the launch would not see it
	} {
		got = ""
		if err := os.WriteFile(filepath.Join(bin, "current"), []byte("echo "+c.now), 0o644); err != nil {
			t.Fatal(err)
		}
		probe.Version = c.background
		run, version, ok := (&Server{ACP: host}).acpDiscoverGo(context.Background(), row, nil, probe)
		if ok {
			_, _ = run()
		}
		b, _ := os.ReadFile(asked)
		if ok != c.starts || version != c.version || (got == cli) != (version != "") || len(b) != c.asked {
			t.Errorf("%+v: started %v with %q as %q, asked %d times", c, ok, got, version, len(b))
		}
	}
}

type g442Caps struct{}

func (g442Caps) Run(_ context.Context, _ bool, ops []modelcaps.Op) ([]any, error) {
	out := make([]any, len(ops))
	for i := range out {
		out[i] = jsonx.NewObject()
	}
	return out, nil
}

func TestG442ClaudeRefresh(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake CLI is a shell script")
	}
	t.Setenv("ALMA_NODE_ACP_FETCH", "")
	for _, scenario := range []string{"local", "npx", "linked", "switch", "shim", "shim by npm cache"} {
		t.Run(scenario, func(t *testing.T) {
			acpsession.ClearAcpProbeCaches()
			t.Cleanup(acpsession.ClearAcpProbeCaches)
			// Alma looks for claude in a and a2 before this computer's folders.
			home, agents, b := t.TempDir(), t.TempDir(), t.TempDir()
			a, a2 := filepath.Join(home, ".local", "bin"), filepath.Join(home, "bin")
			for _, dir := range []string{a, a2} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("CLAUDE_CODE_EXECUTABLE", "")
			t.Setenv("npm_config_cache", "")
			install := func(dir, name, script string) string {
				file := filepath.Join(dir, name)
				if err := os.WriteFile(file, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
					t.Fatal(err)
				}
				return file
			}
			path := agents + ":" + b
			h := acpsession.Host{GOOS: runtime.GOOS, Home: home, Getenv: func(k string) string {
				return map[string]string{"PATH": path}[k]
			}}
			old := acpPrepHost
			acpPrepHost = func() acpsession.Host { return h }
			t.Cleanup(func() { acpPrepHost = old })
			db := routetest.DB(t, g279c2bSchema)
			if _, err := db.Exec(`INSERT INTO providers (id,name,type,models,available_models,
				api_key,acp_command,enabled,created_at,updated_at) VALUES
				('c','C','acp','[]','[{"id":"old"}]','','claude-code-acp',1,'x','x')`); err != nil {
				t.Fatal(err)
			}
			var launched []string
			model := "work"
			spawn := func(_ string, _ []string, _ string, env []string, _ io.Writer) (
				*acp.AgentProcess, error) {
				launched = env
				switch scenario {
				case "linked":
				case "shim", "shim by npm cache": // it lists what the Claude Code it runs says
					model = "bundled"
					for _, kv := range env {
						if cli, ok := strings.CutPrefix(kv, "CLAUDE_CODE_EXECUTABLE="); ok && cli != "" {
							c := exec.Command(cli, "--version")
							c.Env = env
							b, _ := c.Output()
							model = strings.TrimSpace(string(b))
						}
					}
				default:
					return nil, errors.New("unexpected agent")
				}
				in, stdin := io.Pipe()
				stdout, out := io.Pipe()
				m := jsjson.Obj("modelId", model, "name", "Model "+model)
				acp.NewConnection(in, out, func(_ context.Context, method string, _ any) (any, error) {
					if method == acp.MethodInitialize {
						return jsjson.Obj("protocolVersion", 1), nil
					}
					models := jsjson.Obj("availableModels", []any{m})
					return jsjson.Obj("sessionId", "s", "models", models), nil
				}, nil)
				return &acp.AgentProcess{Stdin: stdin, Stdout: stdout, Kill: func() error {
					in.Close()
					return out.Close()
				}}, nil
			}
			s := &Server{ACP: acphost.New(acphost.Deps{Spawn: spawn, DB: func() *sql.DB { return db },
				Manager: acpsession.ManagerDeps{Host: h, TurnDir: t.TempDir(), DisableAutoReaper: true},
			})}
			t.Cleanup(s.ACP.CleanupAll)
			svc := &providers.Service{DB: func() *sql.DB { return db }, Caps: g442Caps{},
				Bridge: &nodebridge.Client{}, ACPDiscover: s.acpDiscoverGo,
				ACPClaudeVersion: s.acpClaudeVersionGo}
			ctx := context.Background()
			refresh := &providers.ACPModels{Service: svc}
			const adapter = acpsession.ClaudeAdapterPackage
			if scenario != "npx" && scenario != "shim by npm cache" {
				install(agents, adapter, "")
			}
			if strings.HasPrefix(scenario, "shim") {
				acpsession.ClearClaudeVersionCache()
				t.Cleanup(acpsession.ClearClaudeVersionCache)
				install(a, "claude", `if [ -n "$npm_config_cache" ]; then . "$0.npx"; else . "$0.own"; fi`)
				install(a, "claude.npx", "echo 2.1.345")
				reg, now := router.New("all"), "claude.own"
				svc.Register(reg)
				steps := []struct{ script, model, version string }{
					{"echo 2.1.100", "bundled", ""}, {"echo 2.1.358", "2.1.358", "2.1.358"},
					{"exit 1", "bundled", ""}, {"echo 2.1.360", "2.1.360", "2.1.360"}}
				if scenario != "shim" {
					install(a, "claude.own", "echo 2.1.100")
					now, steps = "claude.npx", steps[1:2]
				}
				stored := func(model, version string) {
					t.Helper()
					var list string
					err := db.QueryRow(`SELECT available_models FROM providers WHERE id='c'`).Scan(&list)
					if err != nil || !strings.Contains(list, `"id":"`+model+`","name":"Model `+model+`"`) ||
						strings.Contains(list, "claudeCodeVersion") != (version != "") ||
						(version != "" && !strings.Contains(list, `"claudeCodeVersion":"`+version+`"`)) {
						t.Errorf("want %s at %q, stored %s (%v)", model, version, list, err)
					}
					launched = nil
					if refresh.Refresh(ctx); launched != nil {
						t.Errorf("%s at %q: listed again", model, version)
					}
				}
				for _, c := range steps {
					if c.script == "exit 1" {
						acpsession.ClearClaudeVersionCache() // the launch is to remember this one
					}
					install(a, now, c.script)
					routetest.Want(t, reg, "POST", "/api/providers/c/models/fetch", "", 200)
					stored(c.model, c.version)
				}
				install(a, now, "echo 2.1.362")
				refresh.Refresh(ctx)
				stored("2.1.362", "2.1.362")
				return
			}
			if scenario == "linked" {
				_, err := db.Exec(`INSERT INTO providers (id,name,type,models,available_models,
					api_key,base_url,enabled,created_at,updated_at) VALUES
					('api','A','azure','[]','[]','test','https://work.example',1,'x','x');
					UPDATE providers SET acp_api_provider_id='api' WHERE id='c'`)
				if err != nil {
					t.Fatal(err)
				}
				cli := install(a, "claude", `if [ "$ANTHROPIC_BASE_URL" = https://work.example ] &&
	[ "$ANTHROPIC_AUTH_TOKEN" = test ]; then . "$0.work"; else echo 2.1.345; fi`)
				reg := router.New("all")
				svc.Register(reg)
				for _, version := range []string{"2.1.358", "2.1.360"} {
					install(a, "claude.work", "echo "+version)
					launched = nil
					if version == "2.1.358" {
						routetest.Want(t, reg, "POST", "/api/providers/c/models/fetch", "", 200)
					} else {
						model = "upgraded"
						refresh.Refresh(ctx)
					}
					var list string
					err := db.QueryRow(`SELECT available_models FROM providers WHERE id='c'`).Scan(&list)
					if err != nil || !strings.Contains(list, `"id":"`+model+`","name":"Model `+model+`"`) ||
						!strings.Contains(list, `"claudeCodeVersion":"`+version+`"`) {
						t.Errorf("want %s at %s, stored %s (%v)", model, version, list, err)
					}
					if !slices.Contains(launched, "CLAUDE_CODE_EXECUTABLE="+cli) ||
						!slices.Contains(launched, "ANTHROPIC_BASE_URL=https://work.example") ||
						!slices.Contains(launched, "ANTHROPIC_AUTH_TOKEN=test") {
						t.Errorf("%s: missing CLI or linked environment", version)
					}
				}
				return
			}
			if scenario == "switch" {
				install(a, "claude", `echo 2.1.358; /bin/rm "$0"`)
				install(a2, "claude", "echo 2.1.100")
			} else {
				install(a, "claude", "echo 2.1.100")
			}
			refresh.Refresh(ctx)
			row, err := providers.ByID(ctx, db, "c")
			if err != nil || jsonx.MarshalString(row.Val("availableModels")) != `[{"id":"old"}]` {
				t.Fatalf("skipped discovery changed stored models: %v", err)
			}
			if launched != nil {
				t.Fatalf("unexpected launch, selected B: %v",
					slices.Contains(launched, "CLAUDE_CODE_EXECUTABLE="+filepath.Join(a2, "claude")))
			}
			if scenario == "switch" {
				if _, err := os.Stat(filepath.Join(a, "claude")); !os.IsNotExist(err) {
					t.Fatal("CLI A did not run and remove itself")
				}
				return
			}
			if scenario == "local" {
				if err := os.Remove(filepath.Join(agents, adapter)); err != nil {
					t.Fatal(err)
				}
			}
			want := install(b, adapter, "")
			fetch, ok := acpLaunch(ctx, row, nil, h, os.Getwd, true)
			test, tested := acpTestLaunch(ctx, row, nil, h, os.Getwd)
			chat := h.ResolveAcpSpawn("claude-code-acp", nil)
			if !ok || !tested || fetch.Command != want || test.Command != want || chat.Command != want {
				t.Errorf("want %s, got Fetch %s, test %s, chat %s",
					want, fetch.Command, test.Command, chat.Command)
			}
		})
	}
}
