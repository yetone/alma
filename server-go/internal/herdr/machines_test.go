package herdr

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

// farBox stands in for another computer: its lines run in a shell here
// with home as its home.
func farBox(t *testing.T, home string) MachineExec {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("another computer's lines are for its sh")
	}
	return func(_, line string, _ int) (MachineResult, error) {
		cmd := exec.Command("/bin/sh", "-c", line)
		cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "SHELL=/bin/sh"}
		out, err := cmd.Output()
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return MachineResult{Code: ee.ExitCode(), Stdout: out}, nil
		}
		return MachineResult{Stdout: out}, err
	}
}

// farHome is a home folder with a few folders in it, by its real path (pwd
// answers that one).
func farHome(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"proj/it's here", "proj/web", ".hidden"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "proj", "file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return home
}

// machinesHC is a core with a computer called box, and the machine.* calls
// it got.
type machinesHC struct {
	*parentHC
	asked  []string
	refuse map[string]error
}

func (h *machinesHC) Call(method string, params any, timeout time.Duration) (any, error) {
	if strings.HasPrefix(method, "machine.") && method != "machine.list" {
		h.asked = append(h.asked, method+" "+jsonx.MarshalString(params))
		if err := h.refuse[method]; err != nil {
			return nil, err
		}
		if method == "machine.add" {
			return obj("name", "box", "target", paramMap(params)["target"], "host", "box.local", "id", "m1", "version", "0.1.23", "temporary", false), nil
		}
		return obj(), nil
	}
	return h.parentHC.Call(method, params, timeout)
}

func newMachinesSource(t *testing.T, home string) (*machinesHC, *CoreSource) {
	h := &machinesHC{refuse: map[string]error{}, parentHC: &parentHC{ccallHC: &ccallHC{
		doc:       obj("value", obj("spaces", []any{}), "version", 1.0),
		terminals: []any{},
		machines: []any{
			obj("name", "box", "target", "can@box", "host", "box.local", "state", "connected", "version", "0.1.23", "id", "m1"),
			obj("name", "Ubuntu", "target", "wsl.exe -d Ubuntu", "state", "connected"),
		},
	}}}
	n := 0
	src := NewCoreSource(h, CoreSourceOptions{
		Home:        t.TempDir(),
		AppRunning:  func() bool { return true },
		Now:         func() float64 { return 1_000 },
		Hex:         func() string { n++; return "010" + string(rune('0'+n)) },
		MachineExec: farBox(t, home),
	})
	return h, src
}

// spacesOf are the workspaces in the core's layout.
func labelledSpaces(h *machinesHC) []any {
	return asList(ccGet(h.doc.Val("value"), "spaces"))
}

// A workspace opened in a folder of another computer (X: @databottle):
// its shell runs there, in the folder as that computer names it, and the
// next tab opens there too.
func TestWorkspaceOnMachine(t *testing.T) {
	home := farHome(t)
	h, src := newMachinesSource(t, home)
	r := &CallRouter{Core: src}
	res, err := r.CallDirect("workspace.create", obj("label", "proj", "cwd", "~/proj", "focus", false, "extra_dirs", []any{}, MachineParam, "box"), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	run := h.runs[0]
	if run["on"] != "box" || run["cwd"] != home+"/proj" || run["keep"] != true {
		t.Fatalf("terminal.run = %v", run)
	}
	spaces := labelledSpaces(h)
	if len(spaces) != 1 || ccGet(spaces[0], "folder") != home+"/proj" || ccGet(spaces[0], "name") != "proj" {
		t.Fatalf("layout = %s", jsonx.MarshalString(spaces))
	}
	id := ccStr(ccGet(ccGet(res, "workspace"), "workspace_id"))
	if pane := ccStr(ccGet(ccGet(res, "root_pane"), "pane_id")); !isCoreID(id) || !strings.Contains(pane, "box/") {
		t.Fatalf("answer = %s", jsonx.MarshalString(res))
	}
	// Tabs there: its home, a folder under it, one by its path.
	for in, want := range map[string]any{"~": nil, "~/proj/it's here": home + "/proj/it's here", "/srv/x": "/srv/x"} {
		if _, err := r.CallDirect("tab.create", obj("workspace_id", id, "cwd", in), 5*time.Second); err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if run := h.runs[len(h.runs)-1]; run["on"] != "box" || run["cwd"] != want {
			t.Fatalf("a tab in %s ran %v, want cwd %v", in, run, want)
		}
	}
	var e *RPCError
	if _, err := r.CallDirect("tab.create", obj("workspace_id", id, "cwd", "~/nope"), 5*time.Second); !errors.As(err, &e) || e.Code != "no_such_folder" {
		t.Fatalf("a tab in a folder that isn't there: %v", err)
	}

	// No folder: its home.
	if _, err := r.CallDirect("workspace.create", obj("label", "", MachineParam, "box"), 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if run := h.runs[len(h.runs)-1]; run["cwd"] != home {
		t.Fatalf("no folder ran %v", run)
	}
}

// Nothing is left in the list when the workspace can't be opened there.
func TestWorkspaceOnMachineFails(t *testing.T) {
	home := farHome(t)
	h, src := newMachinesSource(t, home)
	r := &CallRouter{Core: src}
	code := func(p *jsonx.Object) string {
		t.Helper()
		_, err := r.CallDirect("workspace.create", p, 5*time.Second)
		var e *RPCError
		if !errors.As(err, &e) {
			t.Fatalf("%s: %v", jsonx.MarshalString(p), err)
		}
		if n := len(labelledSpaces(h)); n != 0 {
			t.Fatalf("%s left %d workspaces", jsonx.MarshalString(p), n)
		}
		return e.Code
	}
	for _, dir := range []string{"~/nope", "/nope/there", "proj", "~/proj/file"} {
		if c := code(obj("cwd", dir, MachineParam, "box")); c != "no_such_folder" {
			t.Fatalf("%s: %s", dir, c)
		}
	}
	h.step = obj("failRun", []any{"box"})
	if c := code(obj("cwd", "~", MachineParam, "box")); c != "spawn_failed" {
		t.Fatal(c)
	}
	h.step = nil
	if c := code(obj("cwd", "~", "worktree", true, MachineParam, "box")); c != "invalid_params" {
		t.Fatal(c)
	}
	if c := code(obj("cwd", "~", "extra_dirs", []any{"/x"}, MachineParam, "box")); c != "invalid_params" {
		t.Fatal(c)
	}
	r.Core = nil
	if c := code(obj("cwd", "~", MachineParam, "box")); c != "herdr_unavailable" {
		t.Fatal(c)
	}
}

// machineService is the routes with the core h.
func machineService(t *testing.T, home string) (*machinesHC, *Runtime, *router.Registry) {
	h, src := newMachinesSource(t, home)
	dir := t.TempDir()
	rt, _ := routeRuntime(t, dir, t.TempDir(), jobj(t, `{"workspaces":[],"tabs":[],"panes":[]}`), func(int) {})
	rt.CoreSource, rt.Router.Core = src, src
	reg := router.New("")
	(&Service{DataDir: dir, Hub: newHub().hub, Runtime: rt}).Register(reg)
	return h, rt, reg
}

func TestMachineRoutes(t *testing.T) {
	h, rt, reg := machineService(t, farHome(t))
	last := func() string { return h.asked[len(h.asked)-1] }

	// This computer's own WSL distros are not computers of the list.
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/machines", "", 200),
		`{"available":true,"machines":[{"name":"box","target":"can@box","host":"box.local","state":"connected","version":"0.1.23"}]}`)

	wantJSON(t, routetest.Obj(t, reg, "POST", "/api/herdr/machines", `{"target":" ssh can@box:2222 "}`, 200),
		`{"machine":{"name":"box","target":"can@box:2222","host":"box.local","version":"0.1.23"}}`)
	if last() != `machine.add {"target":"can@box:2222"}` {
		t.Fatal(last())
	}
	routetest.Obj(t, reg, "POST", "/api/herdr/machines", `{"target":"box","name":" My box "}`, 200)
	if last() != `machine.add {"target":"box","name":"my-box"}` {
		t.Fatal(last())
	}
	// An option of ssh's is no host, nor is a line of words.
	asked := len(h.asked)
	for _, b := range []string{`{}`, `{"target":"-oProxyCommand=x"}`, `{"target":"ssh -p 22 box"}`, `{"target":"box ls"}`, `{"target":"box","name":"-"}`, `{"target":"-oProxyCommand=x","install":true}`} {
		routetest.Obj(t, reg, "POST", "/api/herdr/machines", b, 400)
	}
	if len(h.asked) != asked {
		t.Fatalf("asked %v", h.asked[asked:])
	}
	// Herdr Core's own words come back, with what it says to do.
	h.refuse["machine.add"] = &RPCError{Code: "hc_missing", Message: "hc is not installed on box", Hint: "add --install"}
	wantJSON(t, routetest.Obj(t, reg, "POST", "/api/herdr/machines", `{"target":"box"}`, 422),
		`{"error":{"code":"hc_missing","message":"hc is not installed on box","hint":"add --install"}}`)

	routetest.Obj(t, reg, "POST", "/api/herdr/machines/rename", `{"name":"box","to":" Den "}`, 200)
	if last() != `machine.rename {"machine":"box","new_name":"den"}` {
		t.Fatal(last())
	}
	routetest.Obj(t, reg, "POST", "/api/herdr/machines/rename", `{"name":"box","to":" "}`, 400)
	routetest.Obj(t, reg, "POST", "/api/herdr/machines/rename", `{"name":"box","to":"办公室"}`, 400)
	routetest.Obj(t, reg, "POST", "/api/herdr/machines/remove", `{"name":"box"}`, 200)
	if last() != `machine.rm {"machine":"box"}` {
		t.Fatal(last())
	}
	routetest.Obj(t, reg, "POST", "/api/herdr/machines/remove", `{}`, 400)

	// Without Herdr Core none can be added.
	rt.CoreSource, rt.Router.Core = nil, nil
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/machines", "", 200), `{"available":false,"machines":[]}`)
	routetest.Obj(t, reg, "POST", "/api/herdr/machines", `{"target":"box"}`, 503)
	routetest.Obj(t, reg, "GET", "/api/herdr/machine/dirs?machine=box", "", 503)
}

// Herdr Core is copied to the computer by its command: what it printed is
// the computer added, or why not.
func TestMachineInstall(t *testing.T) {
	h, rt, reg := machineService(t, farHome(t))
	run := runMachineCLI
	defer func() { runMachineCLI = run }()
	var args, env []string
	var stdout, stderr string
	var fail error
	runMachineCLI = func(_ context.Context, bin string, a, e []string) ([]byte, []byte, error) {
		args, env = append([]string{bin}, a...), e
		return []byte(stdout), []byte(stderr), fail
	}
	rt.coreCLI = func() (string, []string) { return "/bin/herdr-core", []string{"HC_SOCKET=/tmp/x.sock"} }
	stdout = "box now has hc 0.1.23\n" + `{"name":"box","target":"box","state":"connected","version":"0.1.23"}` + "\n"
	wantJSON(t, routetest.Obj(t, reg, "POST", "/api/herdr/machines", `{"target":"box","name":"den","install":true}`, 200),
		`{"machine":{"name":"box","target":"box","state":"connected","version":"0.1.23"}}`)
	if !slices.Equal(args, []string{"/bin/herdr-core", "machine", "add", "--json", "--install", "--name", "den", "box"}) || !slices.Contains(env, "HC_SOCKET=/tmp/x.sock") {
		t.Fatalf("ran %v with %v", args, env)
	}
	if len(h.asked) != 0 {
		t.Fatalf("asked %v too", h.asked)
	}
	stdout, fail = "", errors.New("exit status 1")
	stderr = "copying\n" + `{"error":{"hint":"try keys","kind":"unreachable","message":"cannot reach box"}}` + "\n"
	wantJSON(t, routetest.Obj(t, reg, "POST", "/api/herdr/machines", `{"target":"box","install":true}`, 422),
		`{"error":{"code":"unreachable","message":"cannot reach box","hint":"try keys"}}`)
	stderr = "one\nno space left on device\n"
	wantJSON(t, routetest.Obj(t, reg, "POST", "/api/herdr/machines", `{"target":"box","install":true}`, 422),
		`{"error":{"code":"install_failed","message":"no space left on device"}}`)
	rt.coreCLI = func() (string, []string) { return "", nil }
	routetest.Obj(t, reg, "POST", "/api/herdr/machines", `{"target":"box","install":true}`, 503)
}

// Another computer's folders are listed and made the way this one's are.
func TestMachineDirs(t *testing.T) {
	home := farHome(t)
	_, _, reg := machineService(t, home)
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/machine/dirs?machine=box&path=", "", 200),
		`{"path":"`+home+`","parent":"`+filepath.Dir(home)+`","home":"`+home+`","dirs":["proj"]}`)
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/machine/dirs?machine=box&path=~/proj", "", 200),
		`{"path":"`+home+`/proj","parent":"`+home+`","home":"`+home+`","dirs":["it's here","web"]}`)
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/machine/dirs?machine=box&path=~/proj/web", "", 200),
		`{"path":"`+home+`/proj/web","parent":"`+home+`/proj","home":"`+home+`","dirs":[]}`)
	routetest.Obj(t, reg, "GET", "/api/herdr/machine/dirs?machine=box&path=~/nope", "", 404)
	routetest.Obj(t, reg, "GET", "/api/herdr/machine/dirs?machine=box&path=proj", "", 400)
	routetest.Obj(t, reg, "GET", "/api/herdr/machine/dirs?path=~", "", 400)
	if top := routetest.Obj(t, reg, "GET", "/api/herdr/machine/dirs?machine=box&path=/", "", 200); top.Val("path") != "/" || top.Val("parent") != nil {
		t.Fatal(js(top))
	}

	wantJSON(t, routetest.Obj(t, reg, "POST", "/api/herdr/machine/dirs", `{"machine":"box","path":"~/proj","name":" new one "}`, 200),
		`{"path":"`+home+`/proj/new one"}`)
	if st, err := os.Stat(filepath.Join(home, "proj", "new one")); err != nil || !st.IsDir() {
		t.Fatal(err)
	}
	routetest.Obj(t, reg, "POST", "/api/herdr/machine/dirs", `{"machine":"box","path":"~/proj","name":"new one"}`, 409)
	routetest.Obj(t, reg, "POST", "/api/herdr/machine/dirs", `{"machine":"box","path":"~/nope","name":"x"}`, 404)
	routetest.Obj(t, reg, "POST", "/api/herdr/machine/dirs", `{"machine":"box","path":"~","name":"a/b"}`, 400)
}

// "~/app" typed for a workspace on another computer is that computer's.
func TestFolderElsewhere(t *testing.T) {
	r := &Runtime{Router: &CallRouter{}}
	if !r.folderElsewhere("workspace.create", obj("cwd", "~/app", MachineParam, "box")) {
		t.Fatal("a folder on box was read here")
	}
	if r.folderElsewhere("workspace.create", obj("cwd", "~/app")) || r.folderElsewhere("tab.create", obj("cwd", "~/app")) || r.folderElsewhere("tab.create", nil) {
		t.Fatal("a folder here was left alone")
	}
}

// TestAgentsOnMachine: a tab on another computer is offered the agents that
// computer's own login shell finds: one lying off that shell's PATH can't be
// started there. A shell that can't say leaves the usual folders.
func TestAgentsOnMachine(t *testing.T) {
	home := farHome(t)
	put := func(p, body string, mode os.FileMode) {
		t.Helper()
		p = filepath.Join(home, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	put(".local/bin/pi", "#!/bin/sh\n", 0o755)
	put("tools/codex", "#!/bin/sh\n", 0o755)
	put(".profile", "PATH=\"$PATH:$HOME/tools\"\n", 0o644)
	calls := 0
	box := farBox(t, home)
	exec := func(machine, line string, secs int) (MachineResult, error) {
		calls++
		if machine != "box" {
			return MachineResult{}, errors.New("no such machine")
		}
		return box(machine, line, secs)
	}
	ia := NewInstalledAgents(InstalledAgentsOptions{Home: t.TempDir()})
	for range 2 {
		got := ia.OnMachine(exec, "box")
		if slices.Contains(got, "pi") || !slices.Contains(got, "codex") || slices.Contains(got, "devin") {
			t.Fatalf("on box: %v", got)
		}
	}
	if calls != 1 {
		t.Errorf("looked %d times within a minute", calls)
	}
	put("tools/odd", "#!/bin/sh\necho no such syntax\nexit 127\n", 0o755)
	odd := func(machine, line string, secs int) (MachineResult, error) {
		return box(machine, "SHELL="+home+"/tools/odd\n"+line, secs)
	}
	if got := ia.OnMachine(odd, "odd"); !slices.Contains(got, "pi") || slices.Contains(got, "codex") {
		t.Errorf("behind a shell that can't say: %v", got)
	}
	if got := ia.OnMachine(exec, "gone"); got != nil {
		t.Errorf("a machine that doesn't answer: %v", got)
	}
	if got := ia.OnMachine(nil, "box"); got != nil {
		t.Errorf("no Core: %v", got)
	}
	snap := obj("workspaces", []any{obj("workspace_id", "w1"), obj("workspace_id", "w2", "machine", "box")})
	if m := machineOfWorkspace(snap, "w2"); m != "box" {
		t.Errorf("w2 is on %q", m)
	}
	if m := machineOfWorkspace(snap, "w1"); m != "" {
		t.Errorf("w1 is on %q", m)
	}
}

// A name as people type one becomes one Herdr Core takes.
func TestMachineName(t *testing.T) {
	for in, want := range map[string]string{"": "", "  ": "", "Office Mac": "office-mac", "vps_2.eu": "vps_2.eu", "-x-": "x", "Büro": "bro",
		"studio mac (upstairs, behind the plants)": "studio-mac-upstairs-behind-the-p"} {
		if got, ok := machineName(in); got != want || !ok {
			t.Errorf("machineName(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	if got, ok := machineName("办公室"); ok {
		t.Errorf("a name with no letter kept: %q", got)
	}
}

// The other computers whose logins are read: a distro goes by its own name,
// and one that isn't connected is told as such.
func TestComputers(t *testing.T) {
	h, src := newMachinesSource(t, farHome(t))
	h.machines = append(h.machines.([]any), obj("name", "wsl-debian", "target", "wsl.exe -d Debian -e sh -c", "state", "connected"), obj("name", "den", "target", "me@den", "state", "offline"))
	dir := t.TempDir()
	rt, _ := routeRuntime(t, dir, t.TempDir(), jobj(t, `{"workspaces":[],"tabs":[],"panes":[]}`), func(int) {})
	rt.CoreSource, rt.Router.Core = src, src
	s := &Service{DataDir: dir, Hub: newHub().hub, Runtime: rt}
	got, ok := s.Computers()
	want := []Computer{{"box", "box", true}, {"Ubuntu", "Ubuntu", true}, {"wsl-debian", "Debian", true}, {"den", "den", false}}
	if !ok || !slices.Equal(got, want) {
		t.Errorf("%v %v, want %v", ok, got, want)
	}
	out, err := s.ExecOn("box", "echo there", 5)
	if err != nil || string(out) != "there\n" {
		t.Errorf("%q %v", out, err)
	}
	if _, err := (&Service{}).ExecOn("box", "echo there", 5); err == nil {
		t.Error("ran without a core")
	}
}

func TestFarFolderWindowsPaths(t *testing.T) {
	t.Run("drive path and empty home via cmd.exe stdout", func(t *testing.T) {
		var lines []string
		src := &CoreSource{exec: func(machine, line string, _ int) (MachineResult, error) {
			lines = append(lines, line)
			if machine != "server-2022" {
				t.Fatalf("machine = %q", machine)
			}
			switch {
			case strings.Contains(line, `cd /d "C:\Users\Administrator\Desktop\RackCloudSaleKVM-8\control-service-kvm"`):
				return MachineResult{Code: 0, Stdout: []byte("C:\\Users\\Administrator\\Desktop\\RackCloudSaleKVM-8\\control-service-kvm\r\n")}, nil
			case strings.Contains(line, `cd /d "C:\Users\Administrator\proj"`):
				return MachineResult{Code: 0, Stdout: []byte("C:/Users/Administrator/proj\n")}, nil
			case strings.Contains(line, `cd /d "C:\"`):
				return MachineResult{Code: 0, Stdout: []byte("C:\\\r\n")}, nil
			case strings.Contains(line, `cd /d "%USERPROFILE%"`):
				return MachineResult{Code: 0, Stdout: []byte("C:\\Users\\Administrator\r\n")}, nil
			case strings.Contains(line, `cd /d "%USERPROFILE%\Desktop\app"`):
				return MachineResult{Code: 0, Stdout: []byte("C:\\Users\\Administrator\\Desktop\\app\r\n")}, nil
			case strings.Contains(line, `if exist "\\wsl.localhost\Ubuntu\home\me\"`):
				return MachineResult{Code: 0, Stdout: []byte("OK\r\n")}, nil
			default:
				// Simulate cmd.exe rejecting POSIX sh syntax.
				return MachineResult{Code: 1}, nil
			}
		}}
		cases := map[string]string{
			`C:\Users\Administrator\Desktop\RackCloudSaleKVM-8\control-service-kvm`: `C:\Users\Administrator\Desktop\RackCloudSaleKVM-8\control-service-kvm`,
			"C:/Users/Administrator/proj":                                           `C:\Users\Administrator\proj`,
			`C:\`:                                                                   `C:\`,
			"C:/":                                                                   `C:\`,
			"":                                                                      `C:\Users\Administrator`,
			"~":                                                                     `C:\Users\Administrator`,
			"~/Desktop/app":                                                         `C:\Users\Administrator\Desktop\app`,
			`~\Desktop\app`:                                                         `C:\Users\Administrator\Desktop\app`,
			`\\wsl.localhost\Ubuntu\home\me`:                                        `\\wsl.localhost\Ubuntu\home\me`,
		}
		for in, want := range cases {
			got, err := src.farFolder("server-2022", in)
			if err != nil {
				t.Errorf("farFolder(%q): unexpected err: %v", in, err)
				continue
			}
			if got != want {
				t.Errorf("farFolder(%q) = %q, want %q", in, got, want)
			}
		}
		if len(lines) == 0 {
			t.Fatal("expected remote exec calls")
		}
	})

	t.Run("forward-slash Windows pwd and MSYS path normalized", func(t *testing.T) {
		src := &CoreSource{exec: func(_, _ string, _ int) (MachineResult, error) {
			return MachineResult{Code: 0, Stdout: []byte("C:/Users/Administrator\n")}, nil
		}}
		for _, in := range []string{`C:\Users\Administrator`, ""} {
			got, err := src.farFolder("server-2022", in)
			if err != nil {
				t.Fatalf("farFolder(%q): %v", in, err)
			}
			if got != `C:\Users\Administrator` {
				t.Fatalf("farFolder(%q) = %q, want C:\\Users\\Administrator", in, got)
			}
		}

		msys := &CoreSource{exec: func(_, _ string, _ int) (MachineResult, error) {
			return MachineResult{Code: 0, Stdout: []byte("/c/Users/Administrator/app\n")}, nil
		}}
		got, err := msys.farFolder("server-2022", `C:\Users\Administrator\app`)
		if err != nil {
			t.Fatalf("farFolder MSYS: %v", err)
		}
		if got != `C:\Users\Administrator\app` {
			t.Fatalf("farFolder MSYS = %q, want C:\\Users\\Administrator\\app", got)
		}
	})

	t.Run("rejects unsafe cmd chars and nonexistent or relative paths", func(t *testing.T) {
		calls := 0
		src := &CoreSource{exec: func(_, _ string, _ int) (MachineResult, error) {
			calls++
			return MachineResult{Code: 1}, nil
		}}
		for _, in := range []string{
			`C:\bad"path`,
			`C:\%COMSPEC%`,
			"C:\\bad\npath",
			`\\srv\share\bad"dir`,
			`C:relative`,
			"proj",
			`C:\Users\Administrator\missing`,
			`\\wsl.localhost\Ubuntu\missing`,
		} {
			_, err := src.farFolder("server-2022", in)
			var e *RPCError
			if !errors.As(err, &e) || e.Code != "no_such_folder" {
				t.Errorf("farFolder(%q): err = %v, want no_such_folder", in, err)
			}
		}
		if calls != 2 {
			t.Errorf("exec called %d times, want 2 (only the missing drive and UNC paths)", calls)
		}
	})

	t.Run("POSIX fallback leaves no nul file", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX sh test")
		}
		tmp := t.TempDir()
		src := &CoreSource{exec: func(_, line string, _ int) (MachineResult, error) {
			cmd := exec.Command("/bin/sh", "-c", line)
			cmd.Dir = tmp
			cmd.Env = []string{"HOME=" + tmp, "PATH=/usr/bin:/bin", "SHELL=/bin/sh"}
			out, err := cmd.Output()
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				return MachineResult{Code: ee.ExitCode(), Stdout: out}, nil
			}
			return MachineResult{Stdout: out}, err
		}}
		_, err := src.farFolder("box", "~/nope")
		var e *RPCError
		if !errors.As(err, &e) || e.Code != "no_such_folder" {
			t.Fatalf("err = %v, want no_such_folder", err)
		}
		if _, err := os.Stat(filepath.Join(tmp, "nul")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("fallback created nul file in remote cwd: %v", err)
		}
	})

	t.Run("workspace.create on remote Windows machine", func(t *testing.T) {
		h := &machinesHC{refuse: map[string]error{}, parentHC: &parentHC{ccallHC: &ccallHC{
			doc:       obj("value", obj("spaces", []any{}), "version", 1.0),
			terminals: []any{},
			machines: []any{
				obj("name", "server-2022", "target", "Administrator@server-2022", "state", "connected", "version", "0.1.23", "id", "w1"),
			},
		}}}
		n := 0
		src := NewCoreSource(h, CoreSourceOptions{
			Home:       t.TempDir(),
			AppRunning: func() bool { return true },
			Now:        func() float64 { return 1_000 },
			Hex:        func() string { n++; return "020" + string(rune('0'+n)) },
			MachineExec: func(_, line string, _ int) (MachineResult, error) {
				switch {
				case strings.Contains(line, `cd /d "C:\Users\Administrator\app"`):
					return MachineResult{Code: 0, Stdout: []byte("C:\\Users\\Administrator\\app\r\n")}, nil
				case strings.Contains(line, `cd /d "%USERPROFILE%"`):
					return MachineResult{Code: 0, Stdout: []byte("C:\\Users\\Administrator\r\n")}, nil
				default:
					return MachineResult{Code: 1}, nil
				}
			},
		})
		r := &CallRouter{Core: src}
		for _, tc := range []struct {
			cwd  string
			want string
		}{
			{`C:\Users\Administrator\app`, `C:\Users\Administrator\app`},
			{"", `C:\Users\Administrator`},
		} {
			if _, err := r.CallDirect("workspace.create", obj("label", "win", "cwd", tc.cwd, MachineParam, "server-2022"), 5*time.Second); err != nil {
				t.Fatalf("workspace.create cwd=%q: %v", tc.cwd, err)
			}
			run := h.runs[len(h.runs)-1]
			if run["on"] != "server-2022" || run["cwd"] != tc.want {
				t.Fatalf("workspace.create cwd=%q ran %v, want cwd %q", tc.cwd, run, tc.want)
			}
			spaces := labelledSpaces(h)
			if got := ccGet(spaces[len(spaces)-1], "folder"); got != tc.want {
				t.Fatalf("workspace.create cwd=%q layout folder = %v, want %q", tc.cwd, got, tc.want)
			}
		}
	})
}

func winDirsMachineService(t *testing.T, execFn MachineExec) *router.Registry {
	t.Helper()
	h := &machinesHC{refuse: map[string]error{}, parentHC: &parentHC{ccallHC: &ccallHC{
		doc:       obj("value", obj("spaces", []any{}), "version", 1.0),
		terminals: []any{},
		machines: []any{
			obj("name", "server-2022", "target", "Administrator@server-2022", "state", "connected", "version", "0.1.23", "id", "w1"),
		},
	}}}
	src := NewCoreSource(h, CoreSourceOptions{
		Home:        t.TempDir(),
		AppRunning:  func() bool { return true },
		Now:         func() float64 { return 1_000 },
		Hex:         func() string { return "0301" },
		MachineExec: execFn,
	})
	dir := t.TempDir()
	rt, _ := routeRuntime(t, dir, t.TempDir(), jobj(t, `{"workspaces":[],"tabs":[],"panes":[]}`), func(int) {})
	rt.CoreSource, rt.Router.Core = src, src
	reg := router.New("")
	(&Service{DataDir: dir, Hub: newHub().hub, Runtime: rt}).Register(reg)
	return reg
}

func TestMachineDirsWindows(t *testing.T) {
	winOut := func(home, path, drives string, dirs []string) MachineResult {
		var b strings.Builder
		b.WriteString("__ALMA_HOME__\r\n")
		b.WriteString(home + "\r\n")
		b.WriteString("__ALMA_PATH__\r\n")
		b.WriteString(path + "\r\n")
		b.WriteString("__ALMA_DRIVES__\r\n")
		if drives != "" {
			b.WriteString(drives + "\r\n")
		}
		b.WriteString("__ALMA_DIRS__\r\n")
		for _, d := range dirs {
			b.WriteString(d + "\r\n")
		}
		return MachineResult{Code: 0, Stdout: []byte(b.String())}
	}

	t.Run("initial empty path returns home and drives via cmd.exe fallback", func(t *testing.T) {
		var lines []string
		reg := winDirsMachineService(t, func(machine, line string, _ int) (MachineResult, error) {
			if machine != "server-2022" {
				t.Fatalf("machine = %q", machine)
			}
			lines = append(lines, line)
			if strings.Contains(line, `cd /d "%USERPROFILE%"`) && strings.Contains(line, "__ALMA_DIRS__") {
				return winOut(
					`C:\Users\Administrator`,
					`C:\Users\Administrator`,
					"\r\nDrives: C:\\ D:\\ E:\\ \r\n",
					[]string{"Desktop", "My Projects", "中文项目", ".hidden", "a10", "a9"},
				), nil
			}
			// Simulate cmd.exe rejecting POSIX bash script.
			return MachineResult{Code: 1}, nil
		})
		got := routetest.Obj(t, reg, "GET", "/api/herdr/machine/dirs?machine=server-2022&path=", "", 200)
		wantJSON(t, got, `{"path":"C:\\Users\\Administrator","parent":"C:\\Users","home":"C:\\Users\\Administrator","dirs":["a9","a10","Desktop","My Projects","中文项目"],"drives":["C:\\","D:\\","E:\\"]}`)
		if len(lines) != 2 {
			t.Fatalf("expected POSIX probe then Windows fallback, got %d calls: %v", len(lines), lines)
		}
	})

	t.Run("drive paths, forward slash, spaces, non-ASCII, and empty dir", func(t *testing.T) {
		const target = `C:\Users\Administrator\Desktop\RackCloudSaleKVM-8\control-service-kvm`
		var calls int
		reg := winDirsMachineService(t, func(_, line string, _ int) (MachineResult, error) {
			calls++
			switch {
			case strings.Contains(line, `cd /d "`+target+`"`):
				if strings.Contains(line, "printf") {
					t.Fatalf("sent POSIX script for Windows drive path: %s", line)
				}
				return winOut(
					`C:\Users\Administrator`,
					target,
					"驱动器: C:\\ D:\\ ",
					[]string{"src", "build output", "部署脚本", "$Recycle.Bin", "System Volume Information", "Config.Msi"},
				), nil
			case strings.Contains(line, `cd /d "C:\Users\Administrator\empty"`):
				// Empty folder where dir /b /a:d-s-h exits 1 with no stdout lines.
				res := winOut(`C:\Users\Administrator`, `C:\Users\Administrator\empty`, "Drives: C:\\ ", nil)
				res.Code = 1
				return res, nil
			case strings.Contains(line, `cd /d "D:\"`):
				return winOut(`C:\Users\Administrator`, `D:\`, "Drives: C:\\ D:\\ ", []string{"work"}), nil
			case strings.Contains(line, `cd /d "%USERPROFILE%\Desktop\app"`):
				return winOut(`C:\Users\Administrator`, `C:\Users\Administrator\Desktop\app`, "Drives: C:\\ D:\\ ", []string{"pkg"}), nil
			default:
				return MachineResult{Code: 3}, nil
			}
		})

		got := routetest.Obj(t, reg, "GET", "/api/herdr/machine/dirs?machine=server-2022&path="+`C:%5CUsers%5CAdministrator%5CDesktop%5CRackCloudSaleKVM-8%5Ccontrol-service-kvm`, "", 200)
		wantJSON(t, got, `{"path":"C:\\Users\\Administrator\\Desktop\\RackCloudSaleKVM-8\\control-service-kvm","parent":"C:\\Users\\Administrator\\Desktop\\RackCloudSaleKVM-8","home":"C:\\Users\\Administrator","dirs":["build output","src","部署脚本"],"drives":["C:\\","D:\\"]}`)

		// Forward-slash Windows path and bare drive letter both work without POSIX probe.
		empty := routetest.Obj(t, reg, "GET", "/api/herdr/machine/dirs?machine=server-2022&path=C:/Users/Administrator/empty", "", 200)
		wantJSON(t, empty, `{"path":"C:\\Users\\Administrator\\empty","parent":"C:\\Users\\Administrator","home":"C:\\Users\\Administrator","dirs":[],"drives":["C:\\"]}`)

		for _, q := range []string{`D:%5C`, `d:`} {
			root := routetest.Obj(t, reg, "GET", "/api/herdr/machine/dirs?machine=server-2022&path="+q, "", 200)
			wantJSON(t, root, `{"path":"D:\\","parent":null,"home":"C:\\Users\\Administrator","dirs":["work"],"drives":["C:\\","D:\\"]}`)
		}

		// ~\ subpath goes directly to Windows script.
		tilde := routetest.Obj(t, reg, "GET", "/api/herdr/machine/dirs?machine=server-2022&path=~%5CDesktop%5Capp", "", 200)
		wantJSON(t, tilde, `{"path":"C:\\Users\\Administrator\\Desktop\\app","parent":"C:\\Users\\Administrator\\Desktop","home":"C:\\Users\\Administrator","dirs":["pkg"],"drives":["C:\\","D:\\"]}`)
		if calls != 5 {
			t.Fatalf("expected 5 direct Windows calls (no POSIX probe), got %d", calls)
		}
	})

	t.Run("UNC paths list without cd and compute share root parent", func(t *testing.T) {
		reg := winDirsMachineService(t, func(_, line string, _ int) (MachineResult, error) {
			if strings.Contains(line, "cd /d") {
				t.Fatalf("UNC listing must not use cd /d: %s", line)
			}
			if strings.Contains(line, "echo OK ") {
				t.Fatalf("cmd.exe echo must not leave trailing space before &: %s", line)
			}
			switch {
			case strings.Contains(line, `dir /b /a:d-s-h "\\wsl.localhost\Ubuntu\"`):
				return winOut(`C:\Users\Administrator`, "OK", "Drives: C:\\ ", []string{"etc", "home"}), nil
			case strings.Contains(line, `dir /b /a:d-s-h "\\wsl.localhost\Ubuntu\home"`):
				return winOut(`C:\Users\Administrator`, "OK", "Drives: C:\\ ", []string{"me"}), nil
			default:
				return MachineResult{Code: 3}, nil
			}
		})
		root := routetest.Obj(t, reg, "GET", "/api/herdr/machine/dirs?machine=server-2022&path=%5C%5Cwsl.localhost%5CUbuntu%5C", "", 200)
		wantJSON(t, root, `{"path":"\\\\wsl.localhost\\Ubuntu\\","parent":null,"home":"C:\\Users\\Administrator","dirs":["etc","home"],"drives":["C:\\"]}`)
		sub := routetest.Obj(t, reg, "GET", "/api/herdr/machine/dirs?machine=server-2022&path=%5C%5Cwsl.localhost%5CUbuntu%5Chome", "", 200)
		wantJSON(t, sub, `{"path":"\\\\wsl.localhost\\Ubuntu\\home","parent":"\\\\wsl.localhost\\Ubuntu\\","home":"C:\\Users\\Administrator","dirs":["me"],"drives":["C:\\"]}`)
	})

	t.Run("missing Windows path returns ENOENT naming that path and unsafe path returns 400", func(t *testing.T) {
		calls := 0
		reg := winDirsMachineService(t, func(_, _ string, _ int) (MachineResult, error) {
			calls++
			return MachineResult{Code: 3}, nil
		})
		missing := routetest.Obj(t, reg, "GET", "/api/herdr/machine/dirs?machine=server-2022&path=C:%5CUsers%5CAdministrator%5Cmissing", "", 404)
		wantJSON(t, missing, `{"error":"ENOENT: no such file or directory, scandir 'C:\\Users\\Administrator\\missing'","code":"ENOENT"}`)
		routetest.Obj(t, reg, "GET", "/api/herdr/machine/dirs?machine=server-2022&path=C:%5Cbad%22path", "", 400)
		routetest.Obj(t, reg, "GET", "/api/herdr/machine/dirs?machine=server-2022&path=C:%5C%25COMSPEC%25", "", 400)
		routetest.Obj(t, reg, "GET", "/api/herdr/machine/dirs?machine=server-2022&path=relative", "", 400)
		if calls != 1 {
			t.Fatalf("exec called %d times, want 1", calls)
		}
	})

	t.Run("POSIX fallback for missing folder leaves no nul file", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX sh test")
		}
		tmp := t.TempDir()
		reg := winDirsMachineService(t, func(_, line string, _ int) (MachineResult, error) {
			cmd := exec.Command("/bin/sh", "-c", line)
			cmd.Dir = tmp
			cmd.Env = []string{"HOME=" + tmp, "PATH=/usr/bin:/bin", "SHELL=/bin/sh"}
			out, err := cmd.Output()
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				return MachineResult{Code: ee.ExitCode(), Stdout: out}, nil
			}
			return MachineResult{Stdout: out}, err
		})
		routetest.Obj(t, reg, "GET", "/api/herdr/machine/dirs?machine=server-2022&path=~/nope", "", 404)
		if _, err := os.Stat(filepath.Join(tmp, "nul")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("fallback created nul file in remote cwd: %v", err)
		}
	})

	t.Run("parseWinDrives handles localized and NUL-separated output", func(t *testing.T) {
		got := parseWinDrives("Drives:\x00c:\\\x00D:\\\x00E:/\x00C:\\Users\x00")
		want := []string{`C:\`, `D:\`, `E:\`}
		if !slices.Equal(got, want) {
			t.Fatalf("parseWinDrives = %v, want %v", got, want)
		}
		if empty := parseWinDrives("fsutil is unavailable"); len(empty) != 0 {
			t.Fatalf("parseWinDrives(error) = %v, want empty", empty)
		}
	})
}
