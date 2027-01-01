package server

import (
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/herdr"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/swarm"
)

func TestG158SwarmGoRegister(t *testing.T) {
	data := t.TempDir()
	// No Go herdr: Node keeps swarms.
	off := &Server{cfg: Config{DataDir: data}}
	off.swarmGoRegister(router.New(""))
	if off.swarms != nil || off.swarmGoNodeEnv() != nil {
		t.Fatal("built without Go's herdr")
	}

	s := &Server{cfg: Config{DataDir: data}, herdrRT: &herdr.Runtime{}, herdrSvc: &herdr.Service{DataDir: data}}
	t.Setenv(swarmsNodeKey, "1")
	s.swarmGoRegister(router.New(""))
	if s.swarms != nil {
		t.Fatal("kill switch ignored")
	}
	os.Unsetenv(swarmsNodeKey)

	reg := router.New("")
	reg.Handle("GET", "/api/herdr/swarms", g22IdleGroup, false, nil) // G151's idle reader
	s.swarmGoRegister(reg)
	if s.swarms == nil || strings.Join(s.swarmGoNodeEnv(), " ") != "ALMA_GO_SWARMS=1" {
		t.Fatal("not built")
	}
	for _, p := range []string{"GET /api/herdr/swarms", "GET /api/herdr/swarm/wait", "POST /api/herdr/swarm/add", "POST /api/herdr/swarm/end"} {
		method, path, _ := strings.Cut(p, " ")
		rt := reg.Lookup(httptest.NewRequest(method, path, nil))
		if rt == nil || rt.Group != herdr.Group || rt.Handler == nil {
			t.Fatal("route", p, rt)
		}
	}
}

// A chat on another computer is asked of that computer's Alma: "in no
// swarm" from this one's files left its composer without the strip.
func TestG158SwarmElsewhere(t *testing.T) {
	data := t.TempDir()
	rt := &herdr.Runtime{Hub: herdr.NewHerdrHub(nil, nil, herdr.HerdrHubOptions{}), Router: &herdr.CallRouter{Core: &herdr.CoreSource{}}}
	s := &Server{cfg: Config{DataDir: data}, herdrRT: rt, herdrSvc: &herdr.Service{DataDir: data}}
	reg := router.New("")
	s.swarmGoRegister(reg)
	for pane, want := range map[string]string{
		"hc:t1":     `200 {"swarm":null}`,
		"hc:box/t1": `503 {"error":{"code":"unavailable","message":"herdr-core is not running"}}`,
	} {
		req := httptest.NewRequest("GET", "/api/herdr/swarm?pane="+pane, nil)
		w := httptest.NewRecorder()
		if err := reg.Lookup(req).Handler(w, req, nil, false); err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(strconv.Itoa(w.Code) + " " + w.Body.String()); got != want {
			t.Errorf("%s: got %s, want %s", pane, got, want)
		}
	}
}

// Go can serve Swarm while Legion is still on Node. A saved graph must
// keep its pane from starting workers even without a live Go Legion.
func TestG158SwarmStoredGraph(t *testing.T) {
	data := t.TempDir()
	t.Setenv("ALMA_USER_DATA_DIR", data)
	t.Setenv(swarmsNodeKey, "")
	rt := &herdr.Runtime{Hub: herdr.NewHerdrHub(nil, nil, herdr.HerdrHubOptions{})}
	s := &Server{cfg: Config{DataDir: data}, herdrRT: rt, herdrSvc: &herdr.Service{DataDir: data}}
	file := s.legionFile()
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	const saved = `{"ops":[{"state":"active","lead":"herdr:hc:t1","graph":{}}]}`
	if err := os.WriteFile(file, []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	reg := router.New("")
	s.swarmGoRegister(reg)
	const body = `{"pane":"hc:t1","name":"reviewer","brief":"Check the tests."}`
	req := httptest.NewRequest("POST", "/api/herdr/swarm/add", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	if err := reg.Lookup(req).Handler(w, req, []byte(body), false); err != nil {
		t.Fatal(err)
	}
	if w.Code != 403 || !strings.Contains(w.Body.String(), `"code":"swarm_not_allowed"`) {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestG158BoardErr(t *testing.T) {
	if boardErr(jsonx.NewObject()) != nil {
		t.Fatal("value taken for an error")
	}
	e := jsonx.NewObject()
	e.Set("rpc", true)
	e.Set("code", "herdr_unavailable")
	e.Set("message", "Alma's server could not reach herdr")
	res := jsonx.NewObject()
	res.Set("error", e)
	var re *swarm.RPCError
	if err := boardErr(res); !errors.As(err, &re) || re.Code != "herdr_unavailable" {
		t.Fatal(err)
	}
	e.Set("rpc", false)
	e.Set("message", "no pane")
	if err := boardErr(res); err == nil || errors.As(err, &re) || err.Error() != "no pane" {
		t.Fatal(err)
	}
}

func TestG158SwarmsNodeSource(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "electron", "server.ts"))
	if err != nil {
		t.Skip(err)
	}
	s := string(src)
	gate := strings.Index(s, "if (process.env.ALMA_GO_SWARMS !== '1') {")
	build := strings.Index(s, "const swarms = new SwarmService(")
	if gate < 0 || build < gate || strings.Count(s, "new SwarmService(") != 1 || strings.Index(s[gate:], "swarms.start();") < 0 {
		t.Fatal("Node builds its SwarmService under ALMA_GO_SWARMS=1")
	}
}
