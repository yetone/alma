package herdr

import (
	"bytes"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// farSwarmBox is box: an Alma with a swarm of three chats, reached by
// running what hc would run there in this computer's own sh.
type farSwarmBox struct {
	t     *testing.T
	f     *FarSwarms
	at    time.Time
	panes []any
	home  string
	env   []string
	// swarm is the Alma's own answer; asked, what it was sent. curl is
	// between its handler and the test, so mu orders them.
	mu    sync.Mutex
	swarm string
	asked []string
	down  bool // hc can't reach box
	execs int
}

const farSwarmAnswerFixture = `{"etag":"3 é:working","me":"lead","swarm":{"id":"sw_1","title":"Ship \"docs\" — 文档","workspaceId":"hc:w1","done":null},` +
	`"members":[{"name":"lead","pane":"hc:t1","tab":"hc:tab1"},{"name":"api","pane":"hc:t2","tab":"hc:tab2"},{"name":"away","pane":"hc:other/t9"},{"name":"old","pane":""}],"posts":[],"total":0}`

func newFarSwarmBox(t *testing.T) *farSwarmBox {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("a computer whose hc has no sh isn't asked")
	}
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl")
	}
	b := &farSwarmBox{t: t, at: time.Unix(1_800_000_000, 0), home: t.TempDir(), swarm: farSwarmAnswerFixture}
	alma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/health" {
			_, _ = w.Write([]byte(`{"status":"ok"}`))
			return
		}
		said := r.Method + " " + r.URL.Path
		if r.Method == http.MethodGet {
			q := r.URL.Query()
			said += " pane=" + q.Get("pane") + " id=" + q.Get("id") + " etag=" + q.Get("etag")
		} else {
			body := make([]byte, r.ContentLength)
			_, _ = r.Body.Read(body)
			said += " " + r.Header.Get("Content-Type") + " " + string(body)
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		b.asked = append(b.asked, said)
		if strings.HasSuffix(r.URL.Path, "/kill") {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"no member ghost"}}`))
			return
		}
		_, _ = w.Write([]byte(b.swarm))
	}))
	t.Cleanup(alma.Close)
	b.env = []string{"ALMA_API_URL=" + alma.URL + "/"}
	now := func() time.Time { return b.at }
	b.f = &FarSwarms{
		alma: newFarAlma(func() coreCallFn { return b.call }, now),
		elsewhere: func(paneID string) string {
			a := strings.TrimPrefix(paneID, CorePrefix)
			if a == paneID || MachineOf(a) == "" {
				return ""
			}
			return a
		},
		panes: func() []any { return b.panes },
		now:   now,
	}
	return b
}

func (b *farSwarmBox) call(method string, params any, _ time.Duration) (any, error) {
	b.t.Helper()
	p := paramMap(params)
	if method != "machine.exec" || p["on"] != "box" {
		b.t.Fatal("called", method, jsonx.MarshalString(params))
	}
	b.execs++
	if b.down {
		return nil, errors.New("box is away")
	}
	return farExec(b.t, p, append([]string{"HOME=" + b.home, "PATH=" + os.Getenv("PATH")}, b.env...)), nil
}

// farExec runs a machine.exec's line in this computer's own sh, which says
// something first, as a shell with a noisy profile does.
func farExec(t *testing.T, p map[string]any, env []string) any {
	t.Helper()
	line, _ := p["line"].(string)
	cmd := exec.Command("/bin/sh", "-c", line)
	cmd.Env = env
	if in, _ := p["input"].(string); in != "" {
		raw, err := base64.StdEncoding.DecodeString(in)
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stdin = bytes.NewReader(raw)
	}
	out, err := cmd.Output()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	if !strings.HasPrefix(line, "tail ") {
		out = append([]byte("Welcome to box\n"), out...)
	}
	return obj("code", float64(cmd.ProcessState.ExitCode()), "stdout", base64.StdEncoding.EncodeToString(out), "stderr", "")
}

// answers sets the Alma's own answer.
func (b *farSwarmBox) answers(swarm string) {
	b.mu.Lock()
	b.swarm = swarm
	b.mu.Unlock()
}

// was is what the Alma was sent.
func (b *farSwarmBox) was() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.asked
}

func (b *farSwarmBox) get(kv ...any) (int, *jsonx.Object, bool) {
	return b.f.Ask(http.MethodGet, "/api/herdr/swarm", obj(kv...))
}

// The composer of a swarm's chat on another computer showed no swarm
// (yetone): its Alma is asked, and answers with the ids the chats have here.
func TestFarSwarmIsAskedOfItsComputer(t *testing.T) {
	b := newFarSwarmBox(t)
	if _, _, far := b.get("pane", "hc:t1"); far || b.execs != 0 {
		t.Fatal("a chat of this computer's was asked elsewhere")
	}
	status, v, far := b.get("pane", "hc:box/t1", "etag", "3 é:'x' & done")
	if !far || status != 200 {
		t.Fatal(status, v, far)
	}
	if got := strings.Join(b.was(), "\n"); got != "GET /api/herdr/swarm pane=hc:t1 id= etag=3 é:'x' & done" {
		t.Fatal(got)
	}
	want := `{"etag":"3 é:working","me":"lead","swarm":{"id":"hc:box/sw_1","title":"Ship \"docs\" — 文档","done":null},` +
		`"members":[{"name":"lead","pane":"hc:box/t1"},{"name":"api","pane":"hc:box/t2"},{"name":"away","pane":""},{"name":"old","pane":""}],"posts":[],"total":0}`
	if got := jsonx.MarshalString(v); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	// An unchanged one passes as it is.
	b.answers(`{"unchanged":true,"etag":"3"}`)
	if status, v, _ = b.get("pane", "hc:box/t1", "etag", "3"); status != 200 || jsonx.MarshalString(v) != b.swarm {
		t.Fatal(status, v)
	}
}

// What the person does in the panel goes to that computer by the id the
// snapshot gave, and what it answers comes back.
func TestFarSwarmActions(t *testing.T) {
	b := newFarSwarmBox(t)
	b.answers(`{"ok":true}`)
	text := "it's $(HOME) `x` %BODY% \\n \"q\" 好\nsecond line"
	status, v, far := b.f.Ask(http.MethodPost, "/api/herdr/swarm/post", obj("id", "hc:box/sw_1", "as", "you", "text", text))
	if !far || status != 200 || jsonx.MarshalString(v) != b.swarm {
		t.Fatal(status, v, far)
	}
	want := "POST /api/herdr/swarm/post application/json " + jsonx.MarshalString(obj("id", "sw_1", "as", "you", "text", text))
	if len(b.was()) != 1 || b.was()[0] != want {
		t.Fatalf("got  %q\nwant %q", b.was(), want)
	}
	status, v, _ = b.f.Ask(http.MethodPost, "/api/herdr/swarm/kill", obj("id", "hc:box/sw_1", "as", "you", "name", "ghost"))
	if status != 404 || !strings.Contains(jsonx.MarshalString(v), "no member ghost") {
		t.Fatal(status, v)
	}
	if _, _, far = b.f.Ask(http.MethodPost, "/api/herdr/swarm/end", obj("id", "sw_1", "as", "you")); far {
		t.Fatal("a swarm of this computer's was ended elsewhere")
	}
}

// An app that found its port taken listens on another, which its pid file
// names.
func TestFarSwarmFindsTheAppsPort(t *testing.T) {
	b := newFarSwarmBox(t)
	u, _ := url.Parse(strings.TrimPrefix(b.env[0], "ALMA_API_URL="))
	dir := filepath.Join(b.home, "Library", "Application Support", "alma")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, port := range []string{"1", u.Port()} { // 1: an app that is gone
		if err := os.WriteFile(filepath.Join(dir, "native-server-"+port+".pid"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b.env = []string{"ALMA_PORT=1"}
	if status, v, _ := b.get("pane", "hc:box/t1"); status != 200 || objOf(v.Val("swarm")) == nil {
		t.Fatal(status, v)
	}
}

// A computer that can't be asked is an error, not "in no swarm": the panel
// keeps what it shows. It is left alone for longer each time.
func TestFarSwarmAway(t *testing.T) {
	b := newFarSwarmBox(t)
	b.down = true
	status, v, far := b.get("pane", "hc:box/t1")
	if !far || status != 502 || v.Has("swarm") || !strings.Contains(jsonx.MarshalString(v), "box is away") {
		t.Fatal(status, v, far)
	}
	for _, wait := range []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 30 * time.Second, 30 * time.Second} {
		n := b.execs
		b.at = b.at.Add(wait - time.Second)
		if status, _, _ = b.get("pane", "hc:box/t2"); status != 502 || b.execs != n {
			t.Fatal("asked again before", wait, status)
		}
		b.at = b.at.Add(time.Second)
		if status, _, _ = b.get("pane", "hc:box/t1"); status != 502 || b.execs != n+1 {
			t.Fatal("not asked after", wait, status)
		}
	}
	// hc is back, Alma isn't.
	b.down, b.env, b.at = false, []string{"ALMA_PORT=1"}, b.at.Add(farSwarmIdle)
	if status, v, _ = b.get("pane", "hc:box/t1"); status != 502 || !strings.Contains(jsonx.MarshalString(v), "Alma isn't running on box") {
		t.Fatal(status, v)
	}
}

// Most chats are in no swarm. One is asked about every half minute, and
// each time while its relations to other chats are new: a swarm's first
// worker is filed under it.
func TestFarSwarmNoneIsHeld(t *testing.T) {
	b := newFarSwarmBox(t)
	b.answers(`{"swarm":null}`)
	ask := func() bool {
		t.Helper()
		n := b.execs
		status, v, far := b.get("pane", "hc:box/t1")
		if !far || status != 200 || !v.Has("swarm") {
			t.Fatal(status, v, far)
		}
		return b.execs > n
	}
	if !ask() {
		t.Fatal("not asked")
	}
	b.at = b.at.Add(farSwarmWatch - time.Second)
	if !ask() {
		t.Fatal("not asked while new")
	}
	b.at = b.at.Add(5 * time.Second)
	if ask() {
		t.Fatal("asked again at once")
	}
	b.at = b.at.Add(farSwarmIdle)
	if !ask() {
		t.Fatal("not asked after half a minute")
	}
	b.at = b.at.Add(5 * time.Second)
	b.panes = []any{obj("pane_id", "hc:box/t2", "parent_pane_id", "hc:box/t1"), obj("pane_id", "hc:box/t1")}
	b.answers(farSwarmAnswerFixture)
	if !ask() {
		t.Fatal("not asked when a chat came under it")
	}
	// A chat in a swarm is asked about each time.
	b.at = b.at.Add(10 * time.Minute)
	if !ask() || !ask() {
		t.Fatal("a swarm was held")
	}
}

func TestFarSwarmNoCore(t *testing.T) {
	f := (&Runtime{}).FarSwarms()
	if _, _, far := f.Ask(http.MethodGet, "/api/herdr/swarm", obj("pane", "hc:box/t1")); far {
		t.Fatal("asked with no router")
	}
	f.elsewhere = func(string) string { return "box/t1" }
	if status, _, far := f.Ask(http.MethodGet, "/api/herdr/swarm", obj("pane", "hc:box/t1")); !far || status != 503 {
		t.Fatal(status, far)
	}
}
