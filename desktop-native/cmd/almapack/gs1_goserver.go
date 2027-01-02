package main

import (
	"flag"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// The Go server (server-go's cmd/alma-server) is packaged as
// alma-server/go/alma-server[.exe]. The app starts it in front of the
// bundled Node, which it runs as its child (internal/sidecar
// resolveBundle; ALMA_GO_SERVER=0 at run time starts Node alone). It is
// pure Go (SQLite through a WebAssembly build), so it cross-compiles with
// CGO_ENABLED=0 for every target (macOS: linked for macMinimumSystemVersion,
// m12). macOS signs it with the other code among
// the resources (mygo signNestedCode); Windows signs it as the bundled Node.

// gs1Opts are the gs1 flags.
type gs1Opts struct {
	goServer bool
}

// gs1Flags registers the gs1 flags (before flag.Parse).
func (p *packer) gs1Flags() {
	flag.BoolVar(&p.gs1.goServer, "go-server", os.Getenv("ALMA_PACK_GO_SERVER") != "0", "package server-go's alma-server in front of the bundled Node (default on; ALMA_PACK_GO_SERVER=0 turns it off)")
}

// gs1Rel is the Go server of a target, relative to the resources.
func gs1Rel(goos string) string {
	if goos == "windows" {
		return "alma-server/go/alma-server.exe"
	}
	return "alma-server/go/alma-server"
}

// gs1Ldflags returns the linker flags for server-go's alma-server binary:
// stripped symbols, the stamped release version in main.buildVersion (so
// /api/health and desktop sidecar can detect a stale binary left behind by a
// partial update), and macMinimumSystemVersion on macOS.
func gs1Ldflags(goos, version string) string {
	ldflags := "-s -w"
	if v := strings.TrimSpace(version); v != "" && !strings.ContainsAny(v, " \t\r\n'\"") {
		ldflags += " -X main.buildVersion=" + v
	}
	if goos == "darwin" {
		// The app starts it, so it runs where the app does (m12): Go's
		// linker otherwise writes its own floor (13.0), newer than
		// LSMinimumSystemVersion, as mygo does for the app's executable.
		ldflags += " -macos=" + macMinimumSystemVersion
	}
	return ldflags
}

// gs1Stage builds the Go server for the target into res (the target's
// resources directory) and signs it on Windows.
func (p *packer) gs1Stage(res string) error {
	if !p.gs1.goServer {
		return nil
	}
	src := filepath.Join(p.repo, "server-go")
	out := filepath.Join(res, filepath.FromSlash(gs1Rel(p.goos)))
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	logf("Building the Go server for %s/%s", p.goos, p.goarch)
	// The toolchain that built almapack (desktop-native's), not
	// server-go's older go line: the -macos link flag is Go 1.27's.
	env := []string{"GOOS=" + p.goos, "GOARCH=" + p.goarch, "CGO_ENABLED=0", "GOTOOLCHAIN=" + runtime.Version()}
	ldflags := gs1Ldflags(p.goos, p.version)
	if err := command(src, env, "go", "build", "-trimpath", "-ldflags="+ldflags, "-o", out, "./cmd/alma-server"); err != nil {
		return err
	}
	return p.fa6SignServer(out) // fa6_win.go: as the bundled Node
}

// almaExeRel is the `alma` command of Windows (cmd/almaexe), relative to
// alma-server's resources.
const almaExeRel = "cli/bin/alma.exe"

// almaExeStage builds it into rs and signs it. It has a folder to itself,
// which the server puts on its shells' PATH as it is (bashCliDir); the app
// copies it to the user's (internal/sidecar fa6InstallExe). No revision is
// stamped in: the copy is written again only when the program changed.
func (p *packer) almaExeStage(rs string) error {
	if p.goos != "windows" {
		return nil
	}
	out := filepath.Join(rs, filepath.FromSlash(almaExeRel))
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	logf("Building alma.exe for %s/%s", p.goos, p.goarch)
	if err := command(p.wt, []string{"GOOS=windows", "GOARCH=" + p.goarch, "CGO_ENABLED=0"}, "go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w", "-o", out, "./cmd/almaexe"); err != nil {
		return err
	}
	return p.fa6SignServer(out)
}
