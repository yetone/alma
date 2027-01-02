package herdr

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The installers start this program as their curl; here that is the test's.
func init() {
	if StandInCurl() {
		os.Exit(0)
	}
}

func bareEnv(string) string { return "" }

// What the installers Alma runs ask of curl (Herdr Core, Claude Code, Codex,
// OpenCode, Amp, Antigravity, Cursor), word for word.
func TestStandInCurl(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/file", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.UserAgent(), "curl/") {
			t.Errorf("asked as %q", r.UserAgent())
		}
		w.Write([]byte("the file"))
	})
	mux.HandleFunc("/moved", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/file", http.StatusFound) })
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})
	mux.HandleFunc("/cut", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.Write([]byte("half"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	closed := httptest.NewServer(mux)
	closed.Close()
	dir := t.TempDir()
	out := filepath.Join(dir, "out")

	for _, c := range []struct {
		name     string
		args     []string
		code     int
		stdout   string
		file     string // what out holds after it; "-" none
		inStderr string
	}{
		{"to stdout", []string{"-fsSL", srv.URL + "/file"}, 0, "the file", "-", ""},
		{"past a redirect", []string{"-fsSL", srv.URL + "/moved"}, 0, "the file", "-", ""},
		{"not past one without -L", []string{"-fsS", "-o", "/dev/null", "-w", "%{http_code}", srv.URL + "/moved"}, 0, "302", "-", ""},
		{"to a file, named after", []string{"-fsSL", srv.URL + "/file", "-o", out}, 0, "", "the file", ""},
		{"to a file, named before", []string{"-fSL", "--connect-timeout", "10", "-o", out, srv.URL + "/file"}, 0, "", "the file", ""},
		{"letters with the file", []string{"-fsSLo", out, srv.URL + "/file"}, 0, "", "the file", ""},
		{"the code alone", []string{"-sL", "-o", "/dev/null", "-w", "%{http_code}", srv.URL + "/none"}, 0, "404", "-", ""},
		{"with its headers", []string{"-fsL", "--connect-timeout", "10", "-D", "/dev/stderr", srv.URL + "/file"}, 0, "the file", "-", "Content-Length: 8"},
		{"with a bar", []string{"-f", "-#", "-L", "--connect-timeout", "10", srv.URL + "/file"}, 0, "the file", "-", ""},
		{"curl's own long names", []string{"--proto", "=https", "--tlsv1.2", "--retry", "3", "--fail", "--silent", "--show-error", "--location", "--output", out, srv.URL + "/file"}, 0, "", "the file", ""},
		{"nothing there", []string{"-fsSL", srv.URL + "/none", "-o", out}, 22, "", "-", "curl: (22) The requested URL returned error: 404"},
		{"nobody there", []string{"-fsSL", closed.URL + "/file"}, 7, "", "-", "curl: (7) Failed to connect"},
		{"no such name", []string{"-fsSL", "http://nowhere.invalid/file"}, 6, "", "-", "curl: (6) Could not resolve host: nowhere.invalid"},
		{"quiet about it", []string{"-fsL", closed.URL + "/file"}, 7, "", "-", ""},
		{"too slow", []string{"-fsSL", "--max-time", "0.2", srv.URL + "/slow"}, 28, "", "-", "curl: (28)"},
		{"half of it", []string{"-fsSL", "-o", out, srv.URL + "/cut"}, 56, "", "half", "curl: (56)"},
		{"nowhere to put it", []string{"-fsSL", "-o", filepath.Join(dir, "no", "such"), srv.URL + "/file"}, 23, "", "-", "curl: (23)"},
		{"what it can't do", []string{"-X", "POST", srv.URL + "/file"}, 2, "", "-", "curl: option -X: is unknown"},
		{"no address", []string{"-fsSL"}, 2, "", "-", "no URL"},
	} {
		t.Run(c.name, func(t *testing.T) {
			os.Remove(out)
			var so, se bytes.Buffer
			if code := standInCurl(c.args, &so, &se, bareEnv); code != c.code {
				t.Errorf("exit %d, want %d (%s)", code, c.code, se.String())
			}
			if so.String() != c.stdout {
				t.Errorf("stdout = %q, want %q", so.String(), c.stdout)
			}
			if !strings.Contains(se.String(), c.inStderr) || c.inStderr == "" && se.Len() > 0 {
				t.Errorf("stderr = %q, want %q", se.String(), c.inStderr)
			}
			if b, err := os.ReadFile(out); err != nil && c.file != "-" || err == nil && string(b) != c.file {
				t.Errorf("file = %q (%v), want %q", b, err, c.file)
			}
		})
	}
}

// It goes through the proxy the installer's run was given.
func TestStandInCurlThroughProxy(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("by proxy to " + r.URL.Host))
	}))
	defer proxy.Close()
	for _, c := range []struct{ key, off, want string }{
		{"http_proxy", "", "by proxy to far.invalid"},
		{"ALL_PROXY", "", "by proxy to far.invalid"},
		{"http_proxy", "far.invalid", ""},
	} {
		env := func(k string) string {
			switch k {
			case c.key:
				return proxy.URL
			case "no_proxy":
				return c.off
			}
			return ""
		}
		var so, se bytes.Buffer
		standInCurl([]string{"-fsSL", "http://far.invalid/x"}, &so, &se, env)
		if so.String() != c.want {
			t.Errorf("%s, not for %q: %q, want %q (%s)", c.key, c.off, so.String(), c.want, se.String())
		}
	}
}

// noCurlEnv: installEnv where the PATH has what a script needs but no curl.
func noCurlEnv(t *testing.T) []string {
	t.Helper()
	bin := t.TempDir()
	for _, n := range []string{"sh", "mktemp", "head", "cat", "rm", "uname", "tar", "mkdir", "sleep"} {
		p, err := exec.LookPath(n)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(p, filepath.Join(bin, n)); err != nil {
			t.Fatal(err)
		}
	}
	return envWith(installEnv(t), "PATH", bin)
}

// A computer with no curl, as a fresh Ubuntu desktop is, installs too
// (GitHub: alma-releases#1173).
func TestRunInstallerWithoutCurl(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX scripts")
	}
	s := newInstallServer(t)
	s.scripts["/payload"] = "the program"
	s.scripts["/need.sh"] = "set -eu\n" +
		"command -v curl >/dev/null 2>&1 || { echo 'hc: needs curl' >&2; exit 1; }\n" +
		"t=$(mktemp -d)\ncurl -fsSL " + s.srv.URL + "/payload -o \"$t/p\"\necho \"got $(cat \"$t/p\")\"\n"
	s.scripts["/gone.sh"] = "curl -fsSL " + s.srv.URL + "/nothing\n"
	run := func(t *testing.T, name string, env []string) (string, error) {
		return RunInstaller(context.Background(), InstallerSpec{
			Name: "Test", Script: s.srv.URL + name, Shell: "sh", Env: env, Dir: t.TempDir(),
		}, func(InstallerProgress) {})
	}

	t.Run("none", func(t *testing.T) {
		out, err := run(t, "/need.sh", noCurlEnv(t))
		if err != nil || !strings.Contains(out, "got the program") || !strings.Contains(out, "Alma stands in") {
			t.Errorf("%v\n%s", err, out)
		}
	})
	t.Run("one from the snap store", func(t *testing.T) {
		env := noCurlEnv(t)
		snap := filepath.Join(t.TempDir(), "snap", "bin")
		if err := os.MkdirAll(snap, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(snap, "curl"), []byte("#!/bin/sh\nexit 23\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		out, err := run(t, "/need.sh", envWith(env, "PATH", snap+":"+lookup(env, "PATH")))
		if err != nil || !strings.Contains(out, "got the program") {
			t.Errorf("%v\n%s", err, out)
		}
	})
	t.Run("its failure is the installer's", func(t *testing.T) {
		_, err := run(t, "/gone.sh", noCurlEnv(t))
		if ie := installErr(t, err); ie.Code != "network" || !strings.Contains(ie.Message, "404") {
			t.Errorf("err = %+v", ie)
		}
	})
	t.Run("its own curl is left alone", func(t *testing.T) {
		env := noCurlEnv(t)
		own := filepath.Join(lookup(env, "PATH"), "curl")
		if err := os.WriteFile(own, []byte("#!/bin/sh\necho its own\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		out, err := run(t, "/gone.sh", env)
		if err != nil || !strings.Contains(out, "its own") || strings.Contains(out, "stands in") {
			t.Errorf("%v\n%s", err, out)
		}
	})
}

// What went wrong is read from what the installer said, not from the lines
// Alma opens its log with: behind a proxy a missing curl was "network".
func TestInstallFailureKind(t *testing.T) {
	s := newInstallServer(t)
	s.scripts["/tar.sh"] = "echo 'hc: needs tar' >&2\nexit 1\n"
	if runtime.GOOS != "windows" {
		host, port, _ := net.SplitHostPort(strings.TrimPrefix(s.srv.URL, "http://"))
		_, err := RunInstaller(context.Background(), InstallerSpec{
			Name: "Test", Script: s.srv.URL + "/tar.sh", Shell: "sh", Dir: t.TempDir(),
			Env: append(installEnv(t), "https_proxy=http://"+net.JoinHostPort(host, port)),
		}, func(InstallerProgress) {})
		if ie := installErr(t, err); ie.Code != "needs" || ie.Message != "needs tar" {
			t.Errorf("behind a proxy = %+v", ie)
		}
	}
	for _, c := range []struct{ message, log, want string }{
		{"needs curl", "$ curl -fsSL https://x | sh\n# proxy http://127.0.0.1:7890\nhc: needs curl", "needs"},
		{"It ended with code 1", "$ curl -fsSL https://x | sh\ncurl: (6) Could not resolve host: x\nIt ended with code 1", "network"},
		{"It ended with code 1", "$ curl -fsSL https://x | sh\n# proxy http://127.0.0.1:7890\nIt ended with code 1", "failed"},
	} {
		if got := runFailure(c.message, c.log); got != c.want {
			t.Errorf("runFailure(%q, %q) = %q, want %q", c.message, c.log, got, c.want)
		}
	}
}

// Where Claude isn't offered, claude.ai sends its page about that in place of
// the script, with 200: it read as a broken network (GitHub:
// alma-releases#1188).
func TestInstallRegionPage(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/install.sh", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/app-unavailable-in-region?utm_source=country", http.StatusTemporaryRedirect)
	})
	mux.HandleFunc("/app-unavailable-in-region", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<!DOCTYPE html><html><title>Claude</title></html>"))
	})
	mux.HandleFunc("/said.sh", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<!DOCTYPE html><html><p>Unfortunately, Claude is not available in your region.</p></html>"))
	})
	mux.HandleFunc("/hotel.sh", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<!DOCTYPE html><html><p>Sign in to the hotel's Wi-Fi</p></html>"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	for path, want := range map[string]string{"/install.sh": "region", "/said.sh": "region", "/hotel.sh": "network"} {
		_, err := RunInstaller(context.Background(), InstallerSpec{
			Name: "Claude Code", Script: srv.URL + path, Shell: "sh", Env: installEnv(t), Dir: t.TempDir(),
		}, func(InstallerProgress) {})
		if ie := installErr(t, err); ie.Code != want {
			t.Errorf("%s = %+v, want %s", path, ie, want)
		}
	}
}
