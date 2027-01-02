package sidecar

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// The `alma` command (origin main.ts installCliWrapper, cli-wrapper.ts):
// on every start the packaged app writes a wrapper that runs the bundled
// bun with resources/cli/alma, ~/.local/bin/alma on macOS and Linux,
// %LOCALAPPDATA%\Alma\bin\alma.cmd (and that folder on the user's PATH) on
// Windows, with alma.exe beside it (fa6InstallExe), which shells take first.
// After the switch from Electron it is rewritten to point at the
// native bundle; Electron's pointed into the removed app.

// Fa6InstallCLI writes the wrapper when it differs; a development build
// (no bundled CLI) writes none. Errors are logged, as origin's.
func Fa6InstallCLI() {
	if os.Getenv("ALMA_FA6_NO_CLI") == "1" { // test scripts on a real account
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	home, _ := os.UserHomeDir()
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		local = filepath.Join(home, "AppData", "Local")
	}
	path, content, ok := fa6CLIWrapper(BundleDir(exe), home, local, runtime.GOOS, os.Getenv("APPIMAGE"))
	if !ok {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		log.Printf("cli: %v", err)
		return
	}
	if runtime.GOOS == "windows" {
		fa6EnsureUserPath(filepath.Dir(path))
		if err := fa6InstallExe(BundleDir(exe), filepath.Dir(path)); err != nil {
			log.Printf("cli: alma.exe: %v", err)
		}
	}
	if b, err := os.ReadFile(path); err == nil && string(b) == content {
		return
	}
	// Writing follows a symlink, which may lead to the CLI inside the signed
	// bundle or to nothing: replace the link, not what it points to.
	if st, err := os.Lstat(path); err == nil && st.Mode()&os.ModeSymlink != 0 {
		if err := os.Remove(path); err != nil {
			if !os.IsPermission(err) {
				log.Printf("cli: %v", err)
			}
			return
		}
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		if !os.IsPermission(err) {
			log.Printf("cli: %v", err)
		}
		return
	}
	_ = os.Chmod(path, 0o755) // an existing file keeps its mode on write
	log.Printf("cli: installed the alma command at %s", path)
}

// fa6CLIWrapper is the wrapper's path and content for the bundle at
// bundle, or ok false when the bundle has no CLI.
func fa6CLIWrapper(bundle, home, localAppData, goos, appImage string) (path, content string, ok bool) {
	res := filepath.Join(bundle, "resources")
	cli := filepath.Join(res, "cli", "alma")
	if st, err := os.Stat(cli); err != nil || st.IsDir() {
		return "", "", false
	}
	if goos == "windows" {
		bun := filepath.Join(res, "bun", "bun.exe")
		return filepath.Join(localAppData, "Alma", "bin", "alma.cmd"), "@echo off\r\n\"" + bun + "\" \"" + cli + "\" %*\r\n", true
	}
	bun := filepath.Join(res, "bun", "bun")
	return filepath.Join(home, ".local", "bin", "alma"), fa6PosixWrapper(bun, cli, appImage), true
}

// fa6InstallExe puts the bundle's alma.exe (cmd/almaexe) into dir, with
// alma.target naming what it runs. A batch file loses a message's second
// line and splits it at an & (GitHub: alma-releases#1171), and cmd.exe reads
// its text in the system's code page, so a bundle under C:\Users\张三 was not
// found either. A bundle without alma.exe leaves alma.cmd alone there.
func fa6InstallExe(bundle, dir string) error {
	res := filepath.Join(bundle, "resources")
	exe, err := os.ReadFile(filepath.Join(res, "cli", "bin", "alma.exe"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	target := filepath.Join(res, "bun", "bun.exe") + "\r\n" + filepath.Join(res, "cli", "alma") + "\r\n"
	if err := fa6Replace(filepath.Join(dir, "alma.target"), []byte(target)); err != nil {
		return err
	}
	return fa6Replace(filepath.Join(dir, "alma.exe"), exe)
}

// fa6Replace writes data to path unless it is there already. Windows lets
// no one write over a running alma.exe, but it can be renamed: it moves
// aside, and a later start deletes it.
func fa6Replace(path string, data []byte) error {
	_ = os.Remove(path + ".old")
	if b, err := os.ReadFile(path); err == nil && bytes.Equal(b, data) {
		return nil
	}
	if err := os.WriteFile(path+".new", data, 0o755); err != nil {
		return err
	}
	if os.Rename(path+".new", path) == nil {
		return nil
	}
	_ = os.Rename(path, path+".old")
	err := os.Rename(path+".new", path)
	if err != nil {
		_ = os.Remove(path + ".new")
	}
	return err
}

// fa6PosixWrapper is cli-wrapper.ts posixCliWrapperContent: an AppImage
// mounts itself afresh on every launch, so its wrapper says to start the
// app when the mount is gone.
func fa6PosixWrapper(bun, cli, appImage string) string {
	run := "exec \"" + fa6ShellQuote(bun) + "\" \"" + fa6ShellQuote(cli) + "\" \"$@\"\n"
	if appImage == "" {
		return "#!/bin/bash\n" + run
	}
	img := fa6ShellQuote(appImage)
	return strings.Join([]string{
		"#!/bin/bash",
		"if [ ! -x \"" + fa6ShellQuote(bun) + "\" ]; then",
		"    echo \"alma: Alma is not running. Start it first: \\\"" + img + "\\\"\" >&2",
		"    echo \"      App flags go to the AppImage itself, e.g. \\\"" + img + "\\\" --ozone-platform=x11\" >&2",
		"    exit 1",
		"fi",
		run,
	}, "\n")
}

// fa6ShellQuote escapes s for a double-quoted bash string.
func fa6ShellQuote(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`, "`", "\\`").Replace(s)
}

// fa6PathHas reports whether the PATH value list has dir.
func fa6PathHas(list, dir string) bool {
	want := strings.TrimRight(strings.ToLower(dir), `\/`)
	for _, p := range strings.Split(list, ";") {
		if strings.TrimRight(strings.ToLower(strings.TrimSpace(p)), `\/`) == want {
			return true
		}
	}
	return false
}
