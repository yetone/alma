package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// keyServer answers /api/providers as alma-server does: a second record of
// the same id is refused.
type keyServer struct {
	mu    sync.Mutex
	list  []map[string]any
	calls []string      // "POST openai apiKey=sk enabled=true"
	hold  chan struct{} // when set, a POST waits for it after it has made the record
	fail  bool
}

func (s *keyServer) serve(w http.ResponseWriter, r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, "/api/providers") {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	note := func(id string, b map[string]any) {
		line := r.Method + " " + id
		for _, k := range []string{"apiKey", "enabled", "baseURL"} {
			if v, ok := b[k]; ok && v != "" {
				line += fmt.Sprintf(" %s=%v", k, v)
			}
		}
		s.calls = append(s.calls, line)
	}
	var b map[string]any
	if r.Body != nil {
		json.NewDecoder(r.Body).Decode(&b)
	}
	switch {
	case r.URL.Path == "/api/providers" && r.Method == "GET":
		json.NewEncoder(w).Encode(s.list)
	case r.URL.Path == "/api/providers" && r.Method == "POST":
		id, _ := b["id"].(string)
		note(id, b)
		if s.fail || slices.ContainsFunc(s.list, func(p map[string]any) bool { return p["id"] == id }) {
			w.WriteHeader(500)
			w.Write([]byte(`{"error":"Failed to create provider"}`))
			return true
		}
		s.list = append(s.list, b)
		if hold := s.hold; hold != nil {
			s.mu.Unlock()
			<-hold
			s.mu.Lock()
		}
		json.NewEncoder(w).Encode(b)
	case r.Method == "PUT":
		id := strings.TrimPrefix(r.URL.Path, "/api/providers/")
		note(id, b)
		for _, p := range s.list {
			if p["id"] == id {
				for k, v := range b {
					p[k] = v
				}
			}
		}
		w.Write([]byte(`{}`))
	default:
		w.Write([]byte(`{"data":[],"models":[]}`))
	}
	return true
}

func (s *keyServer) writes() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

// keyPage opens Settings > Providers on a built-in provider nobody set up.
func keyPage(t *testing.T, s *keyServer, id string, dark bool) *settingsHarness {
	t.Helper()
	prev := frQsProbe
	frQsProbe = func() []string { return nil }
	t.Cleanup(func() { frQsProbe = prev })
	if s.list == nil {
		s.list = []map[string]any{}
	}
	sh := newSettingsHarnessWith(t, "providers", 760, s.serve)
	if dark {
		sh.a.settingsTree = map[string]any{"general": map[string]any{"theme": "dark"}}
		sh.tt.SetDark(true)
	}
	sh.tt.SetRendering(false) // keyShot draws
	sh.a.provState().active = id
	sh.wait(t, "the list is read", func() bool { return sh.a.provState().loaded })
	sh.frames(20)
	return sh
}

// wait runs frames until ok, for ten seconds at most.
func (sh *settingsHarness) wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); {
		sh.frames(2)
		if ok() {
			return
		}
	}
	t.Fatalf("never: %s", what)
}

// keyField is a place in the key field: left of its eye.
func keyField(t *testing.T, sh *settingsHarness) (x, y float32) {
	t.Helper()
	r, ok := sh.tt.Find("Show")
	if !ok {
		t.Fatalf("no key field; the page says %q", sh.tt.Texts())
	}
	return r.X - 60, r.Y + r.H/2
}

// keyShot keeps the page's picture when $ALMA_SETTINGS_SHOTS is set.
func keyShot(t *testing.T, sh *settingsHarness, name string) {
	if os.Getenv("ALMA_SETTINGS_SHOTS") == "" {
		return
	}
	sh.tt.SetRendering(true)
	sh.tt.SetScale(2)
	sh.frames(2)
	artThumbShot(t, sh.tt, name)
	sh.tt.SetScale(1)
	sh.tt.SetRendering(false)
}

// The key field of a built-in provider is there before it is set up, and
// pasting a key is all it takes.
func TestProviderKeyFieldWithoutEnabling(t *testing.T) {
	for _, id := range []string{"openai", "anthropic", "gemini", "moonshot", "azure", "cloudflare-ai-gateway"} {
		t.Run(id, func(t *testing.T) {
			s := &keyServer{}
			sh := keyPage(t, s, id, id == "anthropic")
			if sh.tt.HasText("Enable provider") {
				t.Error("still asks to be enabled first")
			}
			keyShot(t, sh, "providers-key-"+id)
			sh.tt.ClickAt(keyField(t, sh))
			sh.frames(4)
			sh.tt.Type("sk-test-1")
			sh.wait(t, "the record is made", func() bool { return len(s.writes()) > 0 })
			sh.frames(40)
			w := s.writes()
			if len(w) != 1 || !strings.HasPrefix(w[0], "POST "+id+" apiKey=sk-test-1 enabled=true") {
				t.Errorf("wrote %q; want one POST with the key, switched on", w)
			}
			st := sh.a.provState()
			if p := st.byID(id); p == nil || !p.Enabled || p.APIKey != "sk-test-1" || p.BaseURL != provPredefByID(id).baseURL && p.BaseURL != "" {
				t.Errorf("record %+v", p)
			}
			if !st.drafts["key-"+id].focused {
				t.Error("the field lost the keyboard when the record was made")
			}
			keyShot(t, sh, "providers-key-"+id+"-set")
		})
	}
}

// Typing goes on while the server makes the record: one record, and the
// whole key in it. A reload in the middle brings no second row.
func TestProviderKeyTypedWhileMade(t *testing.T) {
	s := &keyServer{hold: make(chan struct{})}
	sh := keyPage(t, s, "openai", false)
	st := sh.a.provState()
	sh.tt.ClickAt(keyField(t, sh))
	sh.frames(4)
	sh.tt.Type("sk-a")
	sh.wait(t, "the POST is sent", func() bool { return len(s.writes()) == 1 })
	sh.tt.Type("bc")
	sh.a.provLoad(st) // what /ws/providers brings
	sh.wait(t, "the rest is kept for later", func() bool { return st.making["openai"]["apiKey"] == "sk-abc" })
	sh.frames(20)
	if len(st.list) != 1 || st.list[0].APIKey != "sk-abc" {
		t.Errorf("while it is made the list is %+v", st.list)
	}
	if w := s.writes(); len(w) != 1 {
		t.Errorf("wrote %q before the record was made", w)
	}
	close(s.hold)
	sh.wait(t, "the whole key is saved", func() bool { return len(s.writes()) == 2 })
	sh.frames(40)
	if w := s.writes(); !slices.Equal(w, []string{"POST openai apiKey=sk-a enabled=true baseURL=https://api.openai.com/v1", "PUT openai apiKey=sk-abc"}) {
		t.Errorf("wrote %q", w)
	}
	if d := st.drafts["key-openai"]; d.val != "sk-abc" || !d.focused {
		t.Errorf("the field holds %q, focused %v", d.val, d.focused)
	}
	if len(st.list) != 1 || st.list[0].APIKey != "sk-abc" || len(st.making) != 0 {
		t.Errorf("list %+v, making %v", st.list, st.making)
	}
}

// A refused record leaves the page as it was, says so, and keeps the key
// that was typed; leaving the field tries again.
func TestProviderKeyRefused(t *testing.T) {
	s := &keyServer{fail: true}
	sh := keyPage(t, s, "openai", false)
	st := sh.a.provState()
	sh.tt.ClickAt(keyField(t, sh))
	sh.frames(4)
	sh.tt.Type("sk-a")
	sh.wait(t, "the POST is refused", func() bool { return len(s.writes()) == 1 && len(st.making) == 0 })
	sh.frames(20)
	if len(st.list) != 0 {
		t.Errorf("list %+v", st.list)
	}
	if len(sh.a.toasts) != 1 || !strings.Contains(sh.a.toasts[0].title, "Failed to create provider") {
		t.Errorf("toasts %+v", sh.a.toasts)
	}
	if d := st.drafts["key-openai"]; d.val != "sk-a" {
		t.Errorf("the field holds %q", d.val)
	}
	s.mu.Lock()
	s.fail = false
	s.mu.Unlock()
	r, _ := sh.tt.Find("Connection")
	sh.tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	sh.wait(t, "it is tried again", func() bool { return len(s.writes()) == 2 })
	sh.wait(t, "the record is there", func() bool { p := st.byID("openai"); return p != nil && p.APIKey == "sk-a" && len(st.making) == 0 })
}

// The switch sets one up too, and looking at the page writes nothing.
func TestProviderSwitchMakesIt(t *testing.T) {
	s := &keyServer{}
	sh := keyPage(t, s, "openai", false)
	sh.frames(60)
	if w := s.writes(); len(w) != 0 {
		t.Fatalf("looking at the page wrote %q", w)
	}
	r, ok := sh.tt.Find("Active")
	if !ok {
		t.Fatalf("no switch; the page says %q", sh.tt.Texts())
	}
	sh.tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	sh.wait(t, "the record is made", func() bool { return len(s.writes()) > 0 })
	sh.frames(40)
	if w := s.writes(); !slices.Equal(w, []string{"POST openai enabled=true baseURL=https://api.openai.com/v1"}) {
		t.Errorf("wrote %q", w)
	}
}

// Cloudflare's address is made of two ids: typed one after the other on a page
// with no address yet, they give it. Each alone writes nothing.
func TestProviderCloudflareIDs(t *testing.T) {
	const id = "cloudflare-ai-gateway"
	s := &keyServer{}
	sh := keyPage(t, s, id, false)
	x, _ := keyField(t, sh)
	typeIn := func(row, v string) {
		t.Helper()
		r, ok := sh.tt.Find(row)
		if !ok {
			t.Fatalf("no %q; the page says %q", row, sh.tt.Texts())
		}
		sh.tt.ClickAt(x, r.Y+r.H+2)
		sh.frames(4)
		sh.tt.Type(v)
		sh.frames(4)
	}
	st := sh.a.provState()
	typeIn("Account ID", "acc1")
	sh.wait(t, "the account is typed", func() bool { d := st.drafts["cf-acc-"+id]; return d != nil && d.val == "acc1" })
	time.Sleep(600 * time.Millisecond) // the field's own wait
	sh.frames(20)
	if w := s.writes(); len(w) != 0 {
		t.Fatalf("the account alone wrote %q", w)
	}
	typeIn("Gateway ID", "gw1")
	sh.wait(t, "the address is saved", func() bool { return len(s.writes()) > 0 && len(st.making) == 0 })
	sh.frames(40)
	if w := s.writes(); !slices.Equal(w, []string{"POST " + id + " enabled=true baseURL=https://gateway.ai.cloudflare.com/v1/acc1/gw1"}) {
		t.Errorf("wrote %q", w)
	}
	if a, g := st.drafts["cf-acc-"+id].val, st.drafts["cf-gw-"+id].val; a != "acc1" || g != "gw1" {
		t.Errorf("the fields hold %q and %q", a, g)
	}
}

// Those with nothing to paste keep their button: a program to run, a
// sign-in, a server on this computer.
func TestProviderEnableButtonStays(t *testing.T) {
	sh := keyPage(t, &keyServer{}, "openai", false)
	for _, d := range provPredefined {
		sh.a.provState().active = d.id
		sh.frames(4)
		button, field := sh.tt.HasText("Enable provider"), sh.tt.HasText("API key")
		want := d.isACP || d.typ == "copilot" || d.typ == "claude-subscription" || d.typ == "ollama" || d.id == "magpie"
		if button != want || field == want {
			t.Errorf("%s: button %v, key field %v", d.id, button, field)
		}
	}
}
