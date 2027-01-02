package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestRuntimePackagesHaveTransformers: local memory embeddings import
// @huggingface/transformers from the sidecar's lib/node_modules; a package
// without it fails every local embedding with "Cannot find package".
func TestRuntimePackagesHaveTransformers(t *testing.T) {
	if !slices.Contains(defaultRuntimePackages, "@huggingface/transformers") {
		t.Errorf("defaultRuntimePackages lacks @huggingface/transformers: %v", defaultRuntimePackages)
	}
	repo, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repo, "scripts", "build-server-package.ts")); err != nil {
		t.Skip("not in the Alma repo")
	}
	pkgs := (&packer{repo: repo}).runtimePackages()
	for _, want := range []string{"@huggingface/transformers", "better-sqlite3", "sqlite-vec"} {
		if !slices.Contains(pkgs, want) {
			t.Errorf("runtime packages read from build-server-package.ts lack %s: %v", want, pkgs)
		}
	}
}

// TestPruneNodeModulesOnnxruntime keeps only the target's onnxruntime-node
// binaries and drops onnxruntime-web.
func TestPruneNodeModulesOnnxruntime(t *testing.T) {
	nm := t.TempDir()
	var all []string
	for _, pl := range []string{"darwin", "linux", "win32"} {
		for _, a := range []string{"arm64", "x64"} {
			all = append(all, filepath.Join("onnxruntime-node", "bin", "napi-v3", pl, a, "onnxruntime_binding.node"))
		}
	}
	tf := filepath.Join("@huggingface", "transformers", "dist")
	all = append(all, filepath.Join("onnxruntime-web", "dist", "ort.wasm"), filepath.Join("onnxruntime-node", "dist", "index.js"),
		filepath.Join(tf, "transformers.node.mjs"), filepath.Join(tf, "transformers.node.cjs"), filepath.Join(tf, "transformers.node.mjs.map"),
		filepath.Join(tf, "transformers.web.js"), filepath.Join(tf, "transformers.min.js"), filepath.Join(tf, "ort-wasm-simd-threaded.jsep.wasm"))
	for _, rel := range all {
		f := filepath.Join(nm, rel)
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pruneNodeModules(nm, "darwin", "arm64")
	keep := map[string]bool{
		filepath.Join("onnxruntime-node", "bin", "napi-v3", "darwin", "arm64", "onnxruntime_binding.node"): true,
		filepath.Join("onnxruntime-node", "dist", "index.js"):                                              true,
		filepath.Join(tf, "transformers.node.mjs"):                                                         true,
		filepath.Join(tf, "transformers.node.cjs"):                                                         true,
	}
	for _, rel := range all {
		_, err := os.Stat(filepath.Join(nm, rel))
		if kept := err == nil; kept != keep[rel] {
			t.Errorf("%s: kept %v, want %v", rel, kept, keep[rel])
		}
	}
}

// TestPruneNodeModulesNativeExtras drops node-pty's prebuilds for other
// architectures, debug symbols and better-sqlite3's sources, and keeps
// what node-pty and better-sqlite3 load.
func TestPruneNodeModulesNativeExtras(t *testing.T) {
	cases := []struct {
		goos, goarch string
		keep         []string
	}{
		{"windows", "amd64", []string{
			"node-pty/prebuilds/win32-x64/pty.node",
			"node-pty/prebuilds/win32-x64/conpty.node",
			"node-pty/prebuilds/win32-x64/winpty-agent.exe",
		}},
		{"windows", "arm64", []string{
			"node-pty/prebuilds/win32-arm64/pty.node",
		}},
		{"darwin", "amd64", []string{
			"node-pty/prebuilds/darwin-x64/pty.node",
			"other/prebuilds/darwin-x64+arm64/node.napi.node",
		}},
		{"darwin", "arm64", []string{
			"node-pty/prebuilds/darwin-arm64/pty.node",
			"other/prebuilds/darwin-x64+arm64/node.napi.node",
		}},
	}
	all := []string{
		"node-pty/lib/index.js",
		"node-pty/prebuilds/win32-x64/pty.node",
		"node-pty/prebuilds/win32-x64/pty.pdb",
		"node-pty/prebuilds/win32-x64/conpty.node",
		"node-pty/prebuilds/win32-x64/conpty.PDB",
		"node-pty/prebuilds/win32-x64/winpty-agent.exe",
		"node-pty/prebuilds/win32-x64/winpty-agent.pdb",
		"node-pty/prebuilds/win32-arm64/pty.node",
		"node-pty/prebuilds/win32-arm64/pty.pdb",
		"node-pty/prebuilds/darwin-x64/pty.node",
		"node-pty/prebuilds/darwin-arm64/pty.node",
		"other/prebuilds/darwin-x64+arm64/node.napi.node",
		"better-sqlite3/lib/index.js",
		"better-sqlite3/build/Release/better_sqlite3.node",
		"better-sqlite3/build/Release/obj/gen/sqlite3/sqlite3.c",
		"better-sqlite3/build/Release/test_extension.node",
		"better-sqlite3/deps/sqlite3/sqlite3.c",
		"better-sqlite3/deps/sqlite3/sqlite3.h",
		"better-sqlite3/src/better_sqlite3.cpp",
	}
	always := []string{"node-pty/lib/index.js", "better-sqlite3/lib/index.js", "better-sqlite3/build/Release/better_sqlite3.node"}
	for _, tc := range cases {
		nm := t.TempDir()
		for _, rel := range all {
			f := filepath.Join(nm, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		pruneNodeModules(nm, tc.goos, tc.goarch)
		keep := map[string]bool{}
		for _, k := range append(append([]string{}, always...), tc.keep...) {
			keep[k] = true
		}
		for _, rel := range all {
			_, err := os.Stat(filepath.Join(nm, filepath.FromSlash(rel)))
			if kept := err == nil; kept != keep[rel] {
				t.Errorf("%s/%s: %s kept %v, want %v", tc.goos, tc.goarch, rel, kept, keep[rel])
			}
		}
	}
}

func TestPrebuildIsOther(t *testing.T) {
	other := []string{"darwin", "linux"}
	for name, want := range map[string]bool{
		"win32-x64":         false,
		"win32-arm64":       true,
		"win32-ia32":        true,
		"win32-x64+arm64":   false,
		"darwin-arm64":      true,
		"linux-x64":         true,
		"win32-weird":       false,
		"android-arm64":     false,
		"win32-arm64+riscv": false,
	} {
		if got := prebuildIsOther(name, "win32", "x64", other); got != want {
			t.Errorf("prebuildIsOther(%q) = %v, want %v", name, got, want)
		}
	}
}

// TestRuntimePackagesHaveResolvedFiles: a package the server reaches with
// require.resolve is left out of server.mjs by esbuild and must be in the
// sidecar's lib/node_modules. @mozilla/readability was not, so alma browser
// read answered 500 in every package (Discord: lantian_x).
func TestRuntimePackagesHaveResolvedFiles(t *testing.T) {
	repo, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repo, "scripts", "build-server-package.ts")); err != nil {
		t.Skip("not in the Alma repo")
	}
	pkgs := (&packer{repo: repo}).runtimePackages()
	// Installed on demand, not shipped.
	optional := []string{"playwright-core"}
	re := regexp.MustCompile(`require\.resolve\(['"]([^'"./][^'"]*)['"]`)
	filepath.WalkDir(filepath.Join(repo, "electron"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".ts") || strings.HasSuffix(path, ".test.ts") {
			return nil
		}
		b, _ := os.ReadFile(path)
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			parts := strings.Split(m[1], "/")
			pkg := parts[0]
			if strings.HasPrefix(pkg, "@") && len(parts) > 1 {
				pkg += "/" + parts[1]
			}
			if !slices.Contains(pkgs, pkg) && !slices.Contains(optional, pkg) {
				t.Errorf("%s resolves %s at runtime, but it is not in RUNTIME_PACKAGES", filepath.Base(path), pkg)
			}
			if !slices.Contains(defaultRuntimePackages, pkg) && !slices.Contains(optional, pkg) {
				t.Errorf("defaultRuntimePackages lacks %s", pkg)
			}
		}
		return nil
	})
}

// TestPruneNodeModulesSecondCopies: onnxruntime's Linux library and
// jieba-wasm are kept once.
func TestPruneNodeModulesSecondCopies(t *testing.T) {
	const ort = "onnxruntime-node/bin/napi-v3/linux/x64/"
	files := map[string]bool{
		ort + "libonnxruntime.so.1":                 true,
		ort + "libonnxruntime.so.1.21.0":            false,
		ort + "libonnxruntime_providers_shared.so":  true,
		ort + "onnxruntime_binding.node":            true,
		"jieba-wasm/pkg/nodejs/jieba_rs_wasm.js":    true,
		"jieba-wasm/pkg/web/jieba_rs_wasm.js":       false,
		"jieba-wasm/pkg/bundler/jieba_rs_wasm.js":   false,
		"jieba-wasm/pkg/deno/jieba_rs_wasm_bg.wasm": false,
	}
	nm := t.TempDir()
	for rel := range files {
		f := filepath.Join(nm, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pruneNodeModules(nm, "linux", "amd64")
	for rel, keep := range files {
		if _, err := os.Stat(filepath.Join(nm, filepath.FromSlash(rel))); (err == nil) != keep {
			t.Errorf("%s: kept %v, want %v", rel, err == nil, keep)
		}
	}
}
