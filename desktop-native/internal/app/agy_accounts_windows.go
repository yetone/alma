package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

func init() { agyLogin = agyWindowsLogin }

// Match the server's agy resolution order. Never execute a command from a
// provider record or let a project supply an agy.exe in the current directory.
func agyWindowsCLI(ctx context.Context, local string) (string, error) {
	bin := os.Getenv("AGY_BIN")
	if bin == "" {
		bin = filepath.Join(local, "agy", "bin", "agy.exe")
		if _, err := os.Stat(bin); err != nil {
			bin, _ = exec.LookPath("agy.exe")
		}
	}
	if !filepath.IsAbs(bin) || !strings.EqualFold(filepath.Ext(bin), ".exe") {
		return "", errAgyInstall
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--version")
	cmd.Env = append(os.Environ(), "AGY_CLI_DISABLE_AUTO_UPDATE=true")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := cmd.Output()
	var major, minor, patch int
	// 1.6.4 is the first version verified here with file storage isolated
	// from the default Windows keyring.
	if n, _ := fmt.Sscanf(string(out), "%d.%d.%d", &major, &minor, &patch); err != nil || n != 3 ||
		major < 1 || major == 1 && (minor < 6 || minor == 6 && patch < 4) {
		return "", errAgyInstall
	}
	return bin, nil
}

func agyWindowsLogin(ctx context.Context) (string, error) {
	local, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	bin, err := agyWindowsCLI(ctx, local)
	if err != nil {
		return "", err
	}
	root := filepath.Join(local, "Alma", "Antigravity")
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	home, err := os.MkdirTemp(root, "profile-")
	if err != nil {
		return "", err
	}
	args, env := agyProfile(home)
	if err := os.Mkdir(env["GEMINI_HOME"], 0700); err != nil {
		_ = os.Remove(home) // only if still empty
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err := agyConsole(ctx, bin, append(args, "--login"), env, home); err != nil {
		// Do not recursively remove a profile: sign-in might have completed
		// just as its console was closed.
		_ = os.Remove(env["GEMINI_HOME"])
		_ = os.Remove(home)
		return "", err
	}
	return home, nil
}

// Give agy its own console and standard handles. No shell, redirects, or
// pipes through Alma: an authorization code goes straight to Google's CLI.
func agyConsole(ctx context.Context, bin string, args []string, extra map[string]string, home string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if _, set := extra[strings.ToUpper(k)]; !set {
			env = append(env, kv)
		}
	}
	for k, v := range extra {
		env = append(env, k+"="+v)
	}
	sort.Slice(env, func(i, j int) bool { return strings.ToUpper(env[i]) < strings.ToUpper(env[j]) })
	block := utf16.Encode([]rune(strings.Join(env, "\x00") + "\x00\x00"))
	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Title = windows.StringToUTF16Ptr("Alma · Antigravity")
	var pi windows.ProcessInformation
	line := windows.ComposeCommandLine(append([]string{bin}, args...))
	if err := windows.CreateProcess(windows.StringToUTF16Ptr(bin), windows.StringToUTF16Ptr(line),
		nil, nil, false, windows.CREATE_NEW_CONSOLE|windows.CREATE_UNICODE_ENVIRONMENT,
		&block[0], windows.StringToUTF16Ptr(home), &si, &pi); err != nil {
		return err
	}
	windows.CloseHandle(pi.Thread)
	defer windows.CloseHandle(pi.Process)
	for {
		event, err := windows.WaitForSingleObject(pi.Process, 200)
		if err != nil {
			return err
		}
		if event == windows.WAIT_OBJECT_0 {
			var exit uint32
			if err := windows.GetExitCodeProcess(pi.Process, &exit); err != nil || exit != 0 {
				return errors.New("agy login did not finish")
			}
			return ctx.Err()
		}
		if err := ctx.Err(); err != nil {
			_ = windows.TerminateProcess(pi.Process, 1)
			return err
		}
	}
}
