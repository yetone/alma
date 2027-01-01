package herdr

// The Almas of the other computers hc is connected to. A chat that runs on
// another computer is that computer's: its Alma keeps the chat's schedule,
// its sign-ins, its rewind points and its swarm, reads its folder and its
// agent's files, and writes the list it is archived to. Opened here through
// hc, all of that was missing or read off this computer's disk, while the
// same chat had everything once the app was switched to that computer
// (yetone). So this Alma asks that one, over the line hc already has to it:
// curl on that computer's own loopback, as `alma …` there asks. Nothing has
// to be set up or opened on either side, and nobody gets more than hc gives
// them now, which runs any command there.
//
// farroutes.go says which routes are asked for; farswarm.go is the swarms'.

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/textproto"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	// farAlmaRead and farAlmaWrite are how long that Alma has to answer:
	// a branch or a rewind restarts an agent there.
	farAlmaRead  = 25 * time.Second
	farAlmaWrite = 120 * time.Second
	// A computer whose Alma didn't answer what is asked over and over is
	// asked that again after farAlmaRetry, then twice that, up to
	// farAlmaRetryMost. What somebody does is always asked.
	farAlmaRetry     = 5 * time.Second
	farAlmaRetryMost = 30 * time.Second
	// farAlmaRuns is how many questions one computer is asked at a time: hc
	// runs 16 commands at once there, its own reads among them.
	farAlmaRuns = 8
	// farAlmaInline is the longest packed answer sent with the command's own
	// output, which hc cuts at 8 MiB, and the longest body sent with its
	// input. A longer one goes through a file there, a part at a time.
	farAlmaInline = 6 << 20
)

// farAlmaScript asks that computer's Alma and prints a line with %TAG%, then
// the packed head and body of its answer ("A"), or, for one that is too long,
// how long it is and the file it was left in ("L"). Where that Alma listens
// is found as bin/alma finds it (ALMA_API_URL, else port 23001), then in the
// pid files the app keeps, for an app that found its port taken. Each is
// asked for its health first: something else may have the port, and it
// shouldn't be sent the question. Nor should another user's Alma: its
// terminals have the same names (t1, t2, …) and are other ones. One that is
// starting would hold the question until it is ready. Its exits: 4 no Alma
// answers, 5 no curl, 6 the Alma was reached and the answer lost, 7 no folder
// to work in, 8 the Alma is from before the route (farKnows).
const farAlmaScript = `command -v curl >/dev/null 2>&1 || exit 5
umask 077
t="${TMPDIR:-/tmp}"; t=${t%/}
d=$(mktemp -d "$t/alma-far.XXXXXX") || exit 7
keep=; in=%IN%
trap '[ -n "$keep" ] || rm -rf "$d"; [ -z "$in" ] || rm -rf "${in%/*}"' EXIT
[ -n "$in" ] || cat >"$d/i"
ports=; me=$(id -u 2>/dev/null)
for a in "$ALMA_DATA_DIR" "$HOME/Library/Application Support/alma" "${XDG_CONFIG_HOME:-$HOME/.config}/alma" "${XDG_DATA_HOME:-$HOME/.local/share}/alma"; do
  for f in "$a"/native-server-*.pid; do
    p=${f##*/native-server-}; p=${p%.pid}
    case $p in *[!0-9]*|'') ;; *) ports="$ports http://127.0.0.1:$p" ;; esac
  done
done
for b in ${ALMA_API_URL:+"${ALMA_API_URL%/}"} "http://127.0.0.1:${ALMA_PORT:-23001}" $ports; do
  h=$(curl -q -s -m 3 --noproxy '*' "$b/api/health" 2>/dev/null)
  case $h in '{'*'"status":"ok"'*) ;; *) continue ;; esac
  case $h in *'"uid":'*) u=${h#*'"uid":'}; [ "${u%%[!0-9]*}" = "$me" ] || continue ;; esac
  %KNOWS%
  curl -q -s -m %MAX% --noproxy '*' -H 'Expect:' -D "$d/h" -o "$d/o" %SEND% "$b"%PATH% || exit 6
  [ -f "$d/o" ] || : >"$d/o"
  cat "$d/h" "$d/o" | gzip -c >"$d/z" || exit 6
  rm -f "$d/h" "$d/o" "$d/i"
  n=$(($(wc -c <"$d/z")))
  if [ "$n" -le %INLINE% ]; then printf '\n%TAG% A\n'; cat "$d/z"; else
    keep=1; printf '\n%TAG% L %s %s\n' "$n" "$d/z"
    # What a reader that went away left behind.
    find "$t" -maxdepth 1 -type d -name 'alma-far.*' -mmin +60 -exec rm -rf {} + 2>/dev/null
  fi
  exit 0
done
exit 4`

// farKnows leaves alone an Alma whose health (health.go) doesn't say "far",
// for what only one that says it has. An older one gives a route it hasn't got
// to its Node server, which may have to be started to say no: a chat would
// open that much later.
const farKnows = `case $h in *'"far":'*) ;; *) exit 8 ;; esac`

// farNew are the routes that came with it.
var farNew = []string{farStatePath, farSocketsPath, farProgressPath}

func farNeeds(path string) string {
	for _, p := range farNew {
		if strings.HasPrefix(path, p) {
			return farKnows
		}
	}
	return ":"
}

// FarAlma asks the other computers' Almas.
type FarAlma struct {
	// call is a herdr-core call; nil while it isn't running.
	call func() coreCallFn
	now  func() time.Time

	mu   sync.Mutex
	away map[string]*farAway
	runs map[string]chan struct{}
}

// farAway is a computer whose Alma didn't answer.
type farAway struct {
	fails int
	until time.Time
	err   FarError
}

// FarError is why a computer's Alma gave no answer.
type FarError struct {
	Status        int
	Code, Message string
	// Unasked: that Alma wasn't sent the question, so it did nothing and
	// something else may be tried.
	Unasked bool
}

func (e *FarError) Error() string { return e.Message }

// Object is {error: {code, message}}.
func (e *FarError) Object() *jsonx.Object {
	return obj("error", obj("code", e.Code, "message", e.Message))
}

// FarRequest is one question.
type FarRequest struct {
	Method string
	Path   string      // escaped, with its query
	Header http.Header // farAlmaSends are sent on
	Body   []byte
	// Polled: asked over and over by itself, so a computer that didn't
	// answer a moment ago is left alone.
	Polled bool
	// Timeout is how long that Alma has; 0 is its kind's.
	Timeout time.Duration
}

// FarAnswer is that Alma's answer, whatever its status. Body is to be closed.
type FarAnswer struct {
	Status int
	Header http.Header
	Body   io.ReadCloser
}

// JSON is the answer's object, nil when it isn't one; it closes the body.
func (a *FarAnswer) JSON() *jsonx.Object {
	defer a.Body.Close()
	b, err := io.ReadAll(io.LimitReader(a.Body, farAlmaJSONMax))
	if err != nil {
		return nil
	}
	v, err := jsonx.Parse(b)
	if err != nil {
		return nil
	}
	return objOf(v)
}

const farAlmaJSONMax = 64 << 20

// farAlmaSends are the request's headers that Alma is sent: what the answer
// is to be, never who asks. A page's Origin or a phone's proof was judged
// here, by the Alma it was sent to.
var farAlmaSends = []string{"Accept", "Accept-Language", "Content-Type", "Range", "If-None-Match", "If-Modified-Since", "If-Match", "If-Unmodified-Since", "If-Range", "Cache-Control"}

// farAlmaDrops are the answer's headers that aren't given on: they were about
// the way it came.
var farAlmaDrops = []string{"Connection", "Keep-Alive", "Transfer-Encoding", "Proxy-Authenticate", "Trailer", "Upgrade", "Set-Cookie", "Date"}

func newFarAlma(call func() coreCallFn, now func() time.Time) *FarAlma {
	if now == nil {
		now = time.Now
	}
	return &FarAlma{call: call, now: now, away: map[string]*farAway{}, runs: map[string]chan struct{}{}}
}

// held is why a computer isn't asked just now what is asked over and over.
func (f *FarAlma) held(machine string) *FarError {
	f.mu.Lock()
	defer f.mu.Unlock()
	if a := f.away[machine]; a != nil && f.now().Before(a.until) {
		e := a.err
		return &e
	}
	return nil
}

func (f *FarAlma) note(machine string, e *FarError) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e == nil || e.Code == "too_old" { // which is an answer, too
		delete(f.away, machine)
		return
	}
	a := f.away[machine]
	if a == nil {
		a = &farAway{}
		f.away[machine] = a
	}
	a.err = *e
	a.until = f.now().Add(min(farAlmaRetryMost, farAlmaRetry<<min(a.fails, 8)))
	a.fails++
}

// slot waits for the computer to have room for one more question.
func (f *FarAlma) slot(ctx context.Context, machine string) (free func(), err error) {
	f.mu.Lock()
	c := f.runs[machine]
	if c == nil {
		c = make(chan struct{}, farAlmaRuns)
		f.runs[machine] = c
	}
	f.mu.Unlock()
	select {
	case c <- struct{}{}:
		return func() { <-c }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Ask asks machine's Alma.
func (f *FarAlma) Ask(ctx context.Context, machine string, q FarRequest) (*FarAnswer, *FarError) {
	if q.Polled {
		if e := f.held(machine); e != nil {
			return nil, e
		}
	}
	free, err := f.slot(ctx, machine)
	if err != nil {
		return nil, &FarError{http.StatusServiceUnavailable, "unavailable", err.Error(), true}
	}
	defer free()
	a, e := f.ask(machine, q)
	f.note(machine, e)
	return a, e
}

func (f *FarAlma) ask(machine string, q FarRequest) (*FarAnswer, *FarError) {
	call := f.call()
	if call == nil {
		return nil, &FarError{http.StatusServiceUnavailable, "unavailable", "herdr-core is not running", true}
	}
	read := q.Method == http.MethodGet || q.Method == http.MethodHead
	timeout := q.Timeout
	if timeout <= 0 {
		timeout = farAlmaWrite
		if read {
			timeout = farAlmaRead
		}
	}
	tag := farTag()
	in, input := "", q.Body
	if len(q.Body) > farAlmaInline {
		// Not the path it answers: what a shell there says first is in it.
		in, input = "/tmp/alma-far."+tag+"/i", nil
		if _, err := writeRemoteMachineFile(call, machine, in, "700", "600", bytes.NewReader(q.Body)); err != nil {
			return nil, &FarError{http.StatusBadGateway, "unavailable", err.Error(), true}
		}
	}
	seconds := int(timeout / time.Second)
	line := strings.NewReplacer(
		"%IN%", machineShq(in),
		"%MAX%", strconv.Itoa(seconds),
		"%SEND%", farCurlSends(q, in != ""),
		"%KNOWS%", farNeeds(q.Path),
		"%PATH%", machineShq(q.Path),
		"%INLINE%", strconv.Itoa(farAlmaInline),
		"%TAG%", tag,
	).Replace(farAlmaScript)
	// The health checks before it come out of the few seconds more.
	res, err := runMachineExecInput(call, machine, line, input, seconds+10)
	if err != nil {
		if in != "" { // which the script removes, if it ran to its end
			_, _ = runMachineExecInput(call, machine, "rm -rf "+machineShq(strings.TrimSuffix(in, "/i")), nil, 15)
		}
		return nil, &FarError{Status: http.StatusBadGateway, Code: "unavailable", Message: err.Error()}
	}
	bad := func(code, msg string, unasked bool) (*FarAnswer, *FarError) {
		return nil, &FarError{http.StatusBadGateway, code, msg, unasked}
	}
	switch res.Code {
	case 0:
	case 4:
		return bad("no_alma", "Alma isn't running on "+machine, true)
	case 5:
		return bad("no_curl", machine+" has no curl", true)
	case 7:
		return bad("unavailable", machine+" has no room for temporary files", true)
	case 8:
		return bad("too_old", "Alma on "+machine+" is too old for this. Update it there.", true)
	default:
		return bad("unavailable", "Alma on "+machine+" didn't answer", false)
	}
	a, err := f.answer(call, machine, tag, res.Stdout)
	if err != nil {
		return bad("bad_answer", "Alma on "+machine+" gave no answer that can be read", false)
	}
	if q.Method == http.MethodHead {
		a.Body.Close() // curl gives the head again as the body
		a.Body = http.NoBody
	}
	return a, nil
}

func farTag() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// farCurlSends is curl's arguments for the request's method, headers and
// body, which the script has in a file.
func farCurlSends(q FarRequest, inFile bool) string {
	var args []string
	switch q.Method {
	case http.MethodGet:
	case http.MethodHead:
		args = append(args, "-I")
	default:
		args = append(args, "-X "+machineShq(q.Method))
	}
	args = append(args, "-H '"+farAsker+": 1'")
	typed := false
	for _, k := range farAlmaSends {
		if v := q.Header.Get(k); v != "" && !strings.ContainsAny(v, "\r\n\x00") {
			args = append(args, "-H "+machineShq(k+": "+v))
			typed = typed || k == "Content-Type"
		}
	}
	if len(q.Body) > 0 {
		if !typed {
			args = append(args, "-H 'Content-Type: application/json'")
		}
		if inFile {
			args = append(args, `--data-binary @"$in"`)
		} else {
			args = append(args, `--data-binary @"$d/i"`)
		}
	}
	return strings.Join(args, " ")
}

var errFarAnswer = errors.New("no answer that can be read")

// answer reads what the script printed. A shell may have said something
// before it.
func (f *FarAlma) answer(call coreCallFn, machine, tag string, stdout []byte) (*FarAnswer, error) {
	mark := []byte("\n" + tag + " ")
	at := bytes.Index(stdout, mark)
	if at < 0 {
		return nil, errFarAnswer
	}
	said, rest, ok := bytes.Cut(stdout[at+len(mark):], []byte("\n"))
	if !ok {
		return nil, errFarAnswer
	}
	var from io.ReadCloser
	if string(said) == "A" {
		from = io.NopCloser(bytes.NewReader(rest))
	} else {
		w := strings.SplitN(string(said), " ", 3)
		if len(w) != 3 || w[0] != "L" {
			return nil, errFarAnswer
		}
		n, err := strconv.ParseInt(w[1], 10, 64)
		if err != nil || !strings.HasSuffix(w[2], "/z") || !strings.Contains(w[2], "/alma-far.") {
			return nil, errFarAnswer
		}
		from = &farParts{call: call, machine: machine, file: w[2], size: n}
	}
	z, err := gzip.NewReader(from)
	if err != nil {
		from.Close()
		return nil, err
	}
	br := bufio.NewReader(z)
	status, head, err := farHead(br)
	if err != nil {
		from.Close()
		return nil, err
	}
	return &FarAnswer{Status: status, Header: head, Body: farBody{br, from}}, nil
}

type farBody struct {
	io.Reader
	from io.Closer
}

func (b farBody) Close() error { return b.from.Close() }

// farHead reads the answer's head, past any the server sent before it
// (100 Continue, 103 Early Hints).
func farHead(br *bufio.Reader) (int, http.Header, error) {
	tr := textproto.NewReader(br)
	for {
		line, err := tr.ReadLine()
		if err != nil {
			return 0, nil, err
		}
		w := strings.SplitN(line, " ", 3)
		if len(w) < 2 || !strings.HasPrefix(w[0], "HTTP/") {
			return 0, nil, errFarAnswer
		}
		status, err := strconv.Atoi(w[1])
		if err != nil || status < 100 || status > 599 {
			return 0, nil, errFarAnswer
		}
		m, err := tr.ReadMIMEHeader()
		if err != nil {
			return 0, nil, err
		}
		if status < 200 {
			continue
		}
		head := http.Header(m)
		for _, k := range farAlmaDrops {
			head.Del(k)
		}
		return status, head, nil
	}
}

// farParts reads a file there a part at a time and removes it when closed.
type farParts struct {
	call    coreCallFn
	machine string
	file    string
	size    int64
	at      int64
	part    []byte
	closed  bool
}

const farPart = 4 << 20

func (p *farParts) Read(b []byte) (int, error) {
	if len(p.part) == 0 {
		if p.closed || p.at >= p.size {
			return 0, io.EOF
		}
		line := "tail -c +" + strconv.FormatInt(p.at+1, 10) + " " + machineShq(p.file) + " | head -c " + strconv.Itoa(farPart)
		res, err := runMachineExecInput(p.call, p.machine, line, nil, 60)
		if err != nil {
			return 0, err
		}
		if len(res.Stdout) == 0 {
			return 0, io.ErrUnexpectedEOF
		}
		p.part = res.Stdout
		p.at += int64(len(res.Stdout))
	}
	n := copy(b, p.part)
	p.part = p.part[n:]
	return n, nil
}

func (p *farParts) Close() error {
	if !p.closed {
		p.closed = true
		_, _ = runMachineExecInput(p.call, p.machine, "rm -rf "+machineShq(strings.TrimSuffix(p.file, "/z")), nil, 15)
	}
	return nil
}

// farGive answers a request with that Alma's answer as it is.
func farGive(w http.ResponseWriter, r *http.Request, a *FarAnswer) {
	defer a.Body.Close()
	h := w.Header()
	keys := make([]string, 0, len(a.Header))
	for k := range a.Header {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		h[k] = a.Header[k]
	}
	if a.Header.Get("Content-Encoding") != "" {
		h.Del("Content-Length") // of the packed body, which curl was not asked for
	}
	w.WriteHeader(a.Status)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, a.Body)
	}
}

// farAlmas is the one there is.
func (rt *Runtime) farAlmas() *FarAlma {
	rt.farAlmaOnce.Do(func() {
		rt.farAlma = newFarAlma(func() coreCallFn {
			if rt.CoreSource == nil || rt.CoreSource.client == nil {
				return nil
			}
			return rt.CoreSource.client.Call
		}, nil)
	})
	return rt.farAlma
}
