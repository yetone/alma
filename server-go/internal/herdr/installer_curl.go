package herdr

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/net/http/httpproxy"
)

// A curl for a computer without one. A fresh Ubuntu desktop has none (it has
// wget), and Herdr Core's and OpenCode's installers know nothing else: the
// first thing such a person saw of Alma was "needs curl" (GitHub:
// alma-releases#1173). Nor can a curl from the snap store write where the
// installers ask it to. This program is then the curl of that one run: it
// fetched the script over the same network a moment before.

const standInCurlEnv = "ALMA_STANDIN_CURL"

// standInProgram is this program.
var standInProgram = os.Executable

// StandInCurl acts as curl when an installer's run started this program as
// its curl, and says that it did. main calls it before anything else.
func StandInCurl() bool {
	if os.Getenv(standInCurlEnv) == "" {
		return false
	}
	if code := standInCurl(os.Args[1:], os.Stdout, os.Stderr, os.Getenv); code != 0 {
		os.Exit(code)
	}
	return true
}

// withCurl is env with a curl on its PATH: its own, or this program under
// that name in dir. stands says that it is this program.
func withCurl(env []string, dir string) (out []string, stands bool, err error) {
	path := lookup(env, "PATH")
	if hasCurl(path) {
		return env, false, nil
	}
	me, err := standInProgram()
	if err != nil {
		return env, false, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return env, false, err
	}
	quoted := "'" + strings.ReplaceAll(me, "'", `'\''`) + "'"
	script := "#!/bin/sh\n" + standInCurlEnv + "=1 exec " + quoted + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "curl"), []byte(script), 0o755); err != nil {
		return env, false, err
	}
	if path != "" {
		dir += ":" + path
	}
	return envWith(env, "PATH", dir), true, nil
}

// hasCurl: a curl that can write to a folder of ours is on path.
func hasCurl(path string) bool {
	for _, d := range filepath.SplitList(path) {
		if d == "" || strings.Contains(d+"/", "/snap/") {
			continue
		}
		if st, err := os.Stat(filepath.Join(d, "curl")); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return true
		}
	}
	return false
}

// curlAsk is what the installers ask of curl.
type curlAsk struct {
	url, out, headers, write string
	fail, follow, mute, show bool
	connect, whole           time.Duration
}

func parseCurl(args []string) (a curlAsk, err error) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		value := func() string {
			if i+1 < len(args) {
				i++
				return args[i]
			}
			err = fmt.Errorf("option %s: requires parameter", arg)
			return ""
		}
		seconds := func() time.Duration {
			s, perr := strconv.ParseFloat(value(), 64)
			if perr != nil && err == nil {
				err = fmt.Errorf("option %s: expected a proper numerical parameter", arg)
			}
			return time.Duration(s * float64(time.Second))
		}
		switch {
		case arg == "--fail":
			a.fail = true
		case arg == "--location":
			a.follow = true
		case arg == "--silent":
			a.mute = true
		case arg == "--show-error":
			a.show = true
		case arg == "--output":
			a.out = value()
		case arg == "--dump-header":
			a.headers = value()
		case arg == "--write-out":
			a.write = value()
		case arg == "--url":
			a.url = value()
		case arg == "--connect-timeout":
			a.connect = seconds()
		case arg == "--max-time":
			a.whole = seconds()
		case arg == "--progress-bar", arg == "--tlsv1.2", arg == "--compressed", arg == "--no-progress-meter":
		case arg == "--retry", arg == "--retry-delay", arg == "--retry-max-time", arg == "--proto", arg == "--proto-redir":
			value()
		case strings.HasPrefix(arg, "--"):
			err = fmt.Errorf("option %s: is unknown", arg)
		case len(arg) > 1 && arg[0] == '-':
		letters:
			for j, c := range arg[1:] {
				// -oFILE: the rest of the word is the value.
				with := func() string {
					if rest := arg[1:][j+1:]; rest != "" {
						return rest
					}
					return value()
				}
				switch c {
				case 'f':
					a.fail = true
				case 's':
					a.mute = true
				case 'S':
					a.show = true
				case 'L':
					a.follow = true
				case '#', '1', 'q':
				case 'o':
					a.out = with()
					break letters
				case 'D':
					a.headers = with()
					break letters
				case 'w':
					a.write = with()
					break letters
				case 'm':
					s, perr := strconv.ParseFloat(with(), 64)
					if perr != nil && err == nil {
						err = errors.New("option -m: expected a proper numerical parameter")
					}
					a.whole = time.Duration(s * float64(time.Second))
					break letters
				default:
					err = fmt.Errorf("option -%c: is unknown", c)
				}
			}
		default:
			a.url = arg
		}
		if err != nil {
			return a, err
		}
	}
	if a.url == "" {
		return a, errors.New("no URL specified")
	}
	return a, nil
}

// standInCurl does what args ask and returns curl's exit code.
func standInCurl(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	a, err := parseCurl(args)
	if err != nil {
		fmt.Fprintf(stderr, "curl: %v\n", err)
		return 2
	}
	say := func(code int, format string, v ...any) int {
		if !a.mute || a.show {
			fmt.Fprintf(stderr, "curl: (%d) %s\n", code, fmt.Sprintf(format, v...))
		}
		return code
	}
	// open is where a -o or -D goes.
	open := func(name string) (io.Writer, func() error, error) {
		switch name {
		case "", "-", "/dev/stdout":
			return stdout, func() error { return nil }, nil
		case "/dev/stderr":
			return stderr, func() error { return nil }, nil
		case "/dev/null":
			return io.Discard, func() error { return nil }, nil
		}
		f, err := os.Create(name)
		if err != nil {
			return nil, nil, err
		}
		return f, f.Close, nil
	}

	ctx := context.Background()
	if a.whole > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, a.whole)
		defer cancel()
	}
	target := a.url
	if !strings.Contains(target, "://") {
		target = "http://" + target
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil || req.URL.Host == "" || req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return say(3, "URL rejected: %s", a.url)
	}
	// Some servers answer a script by what asks for it.
	req.Header.Set("User-Agent", "curl/8.5.0")
	req.Header.Set("Accept", "*/*")
	connect := a.connect
	if connect <= 0 {
		connect = 60 * time.Second
	}
	client := &http.Client{Transport: &http.Transport{
		Proxy:                 curlProxy(getenv),
		DialContext:           (&net.Dialer{Timeout: connect}).DialContext,
		TLSHandshakeTimeout:   connect,
		ForceAttemptHTTP2:     true,
		DisableCompression:    true,
		ResponseHeaderTimeout: 2 * time.Minute,
	}}
	if !a.follow {
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	res, err := client.Do(req)
	if err != nil {
		code, why := curlTrouble(err, req.URL)
		return say(code, "%s", why)
	}
	defer res.Body.Close()

	if a.headers != "" {
		to, done, err := open(a.headers)
		if err != nil {
			return say(23, "Failure writing output to destination")
		}
		fmt.Fprintf(to, "%s %s\r\n", res.Proto, res.Status)
		if res.ContentLength >= 0 && res.Header.Get("Content-Length") == "" {
			fmt.Fprintf(to, "Content-Length: %d\r\n", res.ContentLength)
		}
		_ = res.Header.Write(to)
		fmt.Fprint(to, "\r\n")
		if done() != nil {
			return say(23, "Failure writing output to destination")
		}
	}
	code := 0
	if a.fail && res.StatusCode >= 400 {
		code = say(22, "The requested URL returned error: %d", res.StatusCode)
	} else {
		to, done, err := open(a.out)
		if err != nil {
			return say(23, "Failure writing output to destination: %v", err)
		}
		w := &markedWriter{w: to}
		_, err = io.Copy(w, res.Body)
		if cerr := done(); err == nil && cerr != nil {
			w.failed, err = true, cerr
		}
		switch {
		case w.failed:
			return say(23, "Failure writing output to destination: %v", err)
		case err != nil:
			code, why := curlTrouble(err, res.Request.URL)
			return say(code, "%s", why)
		}
	}
	if a.write != "" {
		fmt.Fprint(stdout, strings.NewReplacer(
			"%{http_code}", fmt.Sprintf("%03d", res.StatusCode), "%{response_code}", fmt.Sprintf("%03d", res.StatusCode),
			"%{url_effective}", res.Request.URL.String(), "%%", "%", `\n`, "\n", `\r`, "\r", `\t`, "\t",
		).Replace(a.write))
	}
	return code
}

// markedWriter remembers that it was the writing that failed, not the reading.
type markedWriter struct {
	w      io.Writer
	failed bool
}

func (m *markedWriter) Write(b []byte) (int, error) {
	n, err := m.w.Write(b)
	m.failed = m.failed || err != nil
	return n, err
}

// curlProxy is the proxy curl would use: the address's own, else ALL_PROXY.
func curlProxy(getenv func(string) string) func(*http.Request) (*url.URL, error) {
	first := func(keys ...string) string {
		for _, k := range keys {
			if v := getenv(k); v != "" {
				return v
			}
		}
		return ""
	}
	all := first("all_proxy", "ALL_PROXY")
	conf := &httpproxy.Config{
		// curl has no HTTP_PROXY in capitals: a web server sets one from a request.
		HTTPProxy:  first("http_proxy"),
		HTTPSProxy: first("https_proxy", "HTTPS_PROXY"),
		NoProxy:    first("no_proxy", "NO_PROXY"),
	}
	if conf.HTTPProxy == "" {
		conf.HTTPProxy = all
	}
	if conf.HTTPSProxy == "" {
		conf.HTTPSProxy = all
	}
	of := conf.ProxyFunc()
	return func(r *http.Request) (*url.URL, error) { return of(r.URL) }
}

// curlTrouble is err as curl has it: its exit code and its words.
func curlTrouble(err error, u *url.URL) (int, string) {
	var dns *net.DNSError
	var op *net.OpError
	var cert *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	var timeout interface{ Timeout() bool }
	switch {
	case errors.As(err, &dns):
		return 6, "Could not resolve host: " + u.Hostname()
	case errors.As(err, &cert):
		return 60, "SSL certificate problem: " + cert.Error()
	case errors.As(err, &record):
		return 35, "SSL connect error: " + record.Error()
	case errors.As(err, &timeout) && timeout.Timeout():
		return 28, "Operation timed out: " + u.Host
	case errors.Is(err, syscall.ECONNREFUSED), errors.As(err, &op) && op.Op == "dial", errors.As(err, &op) && op.Op == "proxyconnect":
		return 7, "Failed to connect to " + u.Host + ": " + netWhy(err)
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return 56, "Failure when receiving data from " + u.Host + " (network): " + err.Error()
}
