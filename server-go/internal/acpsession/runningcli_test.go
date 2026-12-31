package acpsession

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai/acp"
)

func TestPrependPathDirWindowsCaseInsensitive(t *testing.T) {
	cliDir := t.TempDir()
	globalDir := filepath.Join(t.TempDir(), "Alma", "bin")
	h := Host{
		GOOS: "windows",
		Home: t.TempDir(),
		Getenv: func(k string) string {
			if strings.EqualFold(k, "path") {
				return globalDir + `;C:\Windows\System32`
			}
			return ""
		},
		Environ: func() []string {
			return []string{"Path=" + globalDir + `;C:\Windows\System32`}
		},
	}

	env := map[string]string{
		"PATH":  globalDir + `;C:\Windows\System32`,
		"OTHER": "1",
	}
	h.PrependPathDir(env, cliDir)
	var pathKeys []string
	for k := range env {
		if strings.EqualFold(k, "path") {
			pathKeys = append(pathKeys, k)
		}
	}
	if !reflect.DeepEqual(pathKeys, []string{"Path"}) {
		t.Fatalf("path keys = %v, want [Path]", pathKeys)
	}
	if want := cliDir + ";" + globalDir + `;C:\Windows\System32`; env["Path"] != want {
		t.Fatalf("Path = %q, want %q", env["Path"], want)
	}
	if env["OTHER"] != "1" {
		t.Fatalf("OTHER mutated: %q", env["OTHER"])
	}

	// Duplicate keys collapse into the single canonical key (Path), dropping PATH.
	env2 := map[string]string{
		"PATH": `C:\old`,
		"Path": `C:\Windows;` + strings.ToUpper(cliDir) + `\;` + globalDir + `;`,
	}
	h.PrependPathDir(env2, cliDir)
	pathKeys = nil
	for k := range env2 {
		if strings.EqualFold(k, "path") {
			pathKeys = append(pathKeys, k)
		}
	}
	if !reflect.DeepEqual(pathKeys, []string{"Path"}) {
		t.Fatalf("path keys after collapse = %v, want [Path]", pathKeys)
	}
	want2 := cliDir + `;C:\Windows;` + globalDir
	if env2["Path"] != want2 {
		t.Fatalf("Path after collapse = %q, want %q", env2["Path"], want2)
	}
}

func TestPrependPathDirPosixAndMissingSafeDegrade(t *testing.T) {
	cliDir := t.TempDir()
	h := Host{
		GOOS: "darwin",
		Home: t.TempDir(),
		Getenv: func(k string) string {
			if k == "PATH" {
				return "/usr/local/bin:/usr/bin"
			}
			return ""
		},
	}
	if runtime.GOOS != "windows" {
		env := map[string]string{"PATH": "/usr/local/bin:" + cliDir + "/:/usr/bin"}
		h.PrependPathDir(env, cliDir)
		if want := cliDir + ":/usr/local/bin:/usr/bin"; env["PATH"] != want {
			t.Fatalf("PATH = %q, want %q", env["PATH"], want)
		}
	} else if got := normalizePathEntry("/tmp/alma/cli-10/", false); got != "/tmp/alma/cli-10" {
		t.Fatalf("normalizePathEntry POSIX = %q", got)
	}

	missing := filepath.Join(t.TempDir(), "missing")
	file := filepath.Join(t.TempDir(), "alma")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	orig := map[string]string{"PATH": "/usr/bin"}
	for _, bad := range []string{"", missing, file} {
		h.PrependPathDir(orig, bad)
	}
	if !reflect.DeepEqual(orig, map[string]string{"PATH": "/usr/bin"}) {
		t.Fatalf("missing/file dir mutated env: %v", orig)
	}
	h.PrependPathDir(nil, cliDir)
}

func TestManagerPrependsRunningCliDir(t *testing.T) {
	cliDir := t.TempDir()
	globalDir := t.TempDir()
	r := newRig(t)
	r.m.d.RunningCliDir = func() string { return cliDir }
	r.m.d.SecretEnv = func() map[string]string {
		return map[string]string{"PATH": globalDir, "GH_TOKEN": "tok"}
	}
	apiPath := globalDir
	r.session("cli-t1", SessionConfig{
		Command:        "codex-acp",
		Cwd:            "/w",
		APIProviderEnv: map[string]*string{"PATH": &apiPath},
	})
	if len(r.spawns) != 1 {
		t.Fatalf("spawns = %d", len(r.spawns))
	}
	env := r.spawns[0].Env
	var pathKeys []string
	for k := range env {
		if (runtime.GOOS == "windows" && strings.EqualFold(k, "path")) || (runtime.GOOS != "windows" && k == "PATH") {
			pathKeys = append(pathKeys, k)
		}
	}
	if len(pathKeys) != 1 {
		t.Fatalf("expected single path key, got %v", pathKeys)
	}
	parts := strings.Split(env[pathKeys[0]], r.m.d.Host.delim())
	if parts[0] != cliDir {
		t.Fatalf("first PATH entry = %q, want %q (full=%q)", parts[0], cliDir, env[pathKeys[0]])
	}
	if env["GH_TOKEN"] != "tok" {
		t.Fatalf("GH_TOKEN = %q, want tok", env["GH_TOKEN"])
	}

	merged := acp.MergeEnv([]string{pathKeys[0] + "=" + globalDir}, env)
	var mergedPathCount int
	var mergedPathVal string
	for _, kv := range merged {
		k, v, _ := strings.Cut(kv, "=")
		if (runtime.GOOS == "windows" && strings.EqualFold(k, "path")) || (runtime.GOOS != "windows" && k == "PATH") {
			mergedPathCount++
			mergedPathVal = v
		}
	}
	if mergedPathCount != 1 || !strings.HasPrefix(mergedPathVal, cliDir+r.m.d.Host.delim()) {
		t.Fatalf("merged PATH count=%d val=%q", mergedPathCount, mergedPathVal)
	}

	// Missing directory degrades safely.
	missing := filepath.Join(t.TempDir(), "gone")
	r.m.d.RunningCliDir = func() string { return missing }
	r.session("cli-t2", SessionConfig{Command: "codex-acp", Cwd: "/w"})
	if len(r.spawns) != 2 {
		t.Fatalf("spawns = %d", len(r.spawns))
	}
	for k, v := range r.spawns[1].Env {
		if strings.EqualFold(k, "path") && strings.Contains(v, missing) {
			t.Fatalf("missing dir leaked into %s=%q", k, v)
		}
	}
}
