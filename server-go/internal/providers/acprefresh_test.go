package providers

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
	"github.com/yetone/alma/server-go/internal/acpsession"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// acpAgent is a Claude Code whose version and models a test changes. It names
// a model after both: "OPUS v2".
type acpAgent struct {
	version string
	ids     []string
	session string // answered instead of ids
	err     error
	// reading and during run while the version is read and the agent asked,
	// as a user's edit would.
	reading, during func()
	reads, runs     int
	background      bool       // the last run
	bundled         bool       // the launch would run the adapter's own Claude Code
	told            int        // broadcasts
	alma            *ACPModels // since Alma was started
}

func (a *acpAgent) check() { a.alma.Refresh(context.Background()) }

func acpRig(t *testing.T) (*rig, *acpAgent) {
	t.Helper()
	t.Setenv("ALMA_NODE_ACP_FETCH", "")
	r, a := newRig(t), &acpAgent{version: "v1", ids: []string{"opus"}}
	r.svc.Caps, a.alma = g442Caps{}, &ACPModels{Service: r.svc}
	r.svc.Changed = func() { a.told++ }
	r.svc.ACPClaudeVersion = func(_ context.Context, _, _ *jsonx.Object) acpsession.ClaudeCliProbe {
		a.reads++
		if a.reading != nil {
			a.reading()
		}
		return acpsession.ClaudeCliProbe{Version: a.version}
	}
	r.svc.ACPDiscover = func(ctx context.Context, _, _ *jsonx.Object,
		cli acpsession.ClaudeCliProbe) (func() ([]byte, error), string, bool) {
		background := cli.Version != ""
		if !background {
			cli = r.svc.ACPClaudeVersion(ctx, nil, nil)
		}
		return func() ([]byte, error) {
			a.runs++
			a.background = background
			var opts []string
			for _, id := range a.ids {
				opts = append(opts, fmt.Sprintf(`{"modelId":%q,"name":"%s %s"}`, id, strings.ToUpper(id), a.version))
			}
			if a.during != nil {
				a.during()
			}
			if a.session != "" {
				return []byte(a.session), a.err
			}
			return []byte(`{"models":{"availableModels":[` + strings.Join(opts, ",") + `]}}`), a.err
		}, cli.Version, !a.bundled
	}
	return r, a
}

// claude adds an enabled Claude Code provider with a stored list.
func (r *rig) claude(t *testing.T, id, models string, more map[string]any) {
	t.Helper()
	vals := map[string]any{"id": id, "type": "acp", "acpCommand": "claude-code-acp", "availableModels": models}
	maps.Copy(vals, more)
	r.insert(t, vals)
}

func (r *rig) exec(t *testing.T, q string) {
	t.Helper()
	if _, err := r.db.Exec(q); err != nil {
		t.Error(err)
	}
}

func logged(t *testing.T) *bytes.Buffer {
	var b bytes.Buffer
	log.SetOutput(&b)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &b
}

func wantStored(t *testing.T, r *rig, has, lacks string) {
	t.Helper()
	s := r.stored(t, "a")
	if !strings.Contains(s, has) || (lacks != "" && strings.Contains(s, lacks)) {
		t.Errorf("want %s and not %q stored: %s", has, lacks, s)
	}
}

// An upgraded Claude Code gets its models fetched again, across restarts of
// Alma, and open windows hear of it; one that did not change is not started.
func TestACPModelsRefreshAfterUpgrade(t *testing.T) {
	r, a := acpRig(t)
	r.claude(t, "a", `[]`, map[string]any{"models": `["opus"]`})
	r.fetchModels(t, "a")
	a.check()
	if a.runs != 1 || a.told != 1 || a.background {
		t.Fatalf("same version: %d agents, told %d times, background %v, want the user's fetch alone", a.runs, a.told, a.background)
	}

	srv := httptest.NewServer(r.svc.Channel)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	window, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer window.CloseNow() //nolint:errcheck
	for i := 0; i < 100 && r.svc.Channel.Clients() == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	a.version, a.reads = "v2", 0
	a.check()
	_, msg, err := window.Read(ctx)
	if err != nil || !strings.HasPrefix(string(msg), `{"type":"provider_updated","data":{"id":"a"`) {
		t.Errorf("told %s %v", msg, err)
	}
	wantStored(t, r, `"name":"OPUS v2"`, "v1")
	if !a.background || a.reads != 1 { // a second read could outlast a change
		t.Errorf("the check's agent: background %v, version read %d times", a.background, a.reads)
	}
	var enabled string
	if err := r.db.QueryRow(`select models from providers where id = 'a'`).Scan(&enabled); err != nil || enabled != `["opus"]` {
		t.Errorf("the user's enabled models changed: %s %v", enabled, err)
	}
	a.alma = &ACPModels{Service: r.svc}
	a.check()
	if a.runs != 2 {
		t.Errorf("after the refresh: %d agents, want 2", a.runs)
	}
}

// Whatever else writes the list, its version goes with its names: an old list
// written back over a new one is fetched again.
func TestACPModelsRefreshAfterOtherWrites(t *testing.T) {
	r, a := acpRig(t)
	put := func(list string) {
		if w, err := r.do(t, "PUT", "/api/providers/a/models", `{"models":[],"availableModels":`+list+`}`); err != nil || w.Code != 200 {
			t.Fatalf("put: %v %v", w, err)
		}
	}
	r.claude(t, "a", `[{"id":"x"}]`, nil)
	a.check()
	old := r.stored(t, "a")
	a.version = "v2"
	a.check()
	r.svc.RecordACPEffortLevels(context.Background(), "a", "opus", []string{"low", "high"}, nil, false)
	put(r.stored(t, "a"))
	a.check()
	wantStored(t, r, `"acpEffortLevels"`, "")
	if a.runs != 2 {
		t.Errorf("%d agents, want 2: the list is still v2's", a.runs)
	}

	put(old) // by a settings page opened before
	a.check()
	wantStored(t, r, `"name":"OPUS v2"`, "v1")
	v, _ := jsonx.Parse([]byte(old)) // by a RecordACPEffortLevels that read it before
	if _, err := r.svc.storeAvailable(context.Background(), r.db, "a", v.([]any)); err != nil {
		t.Fatal(err)
	}
	a.check()
	wantStored(t, r, `"name":"OPUS v2"`, "v1")
}

// Back at a version seen before, the list is fetched again: the one stored is
// another version's, and a failure in between is no longer the last word.
func TestACPModelsRefreshVersionsBackAndForth(t *testing.T) {
	// "!" is a fetch by hand, "?" an agent that fails.
	for _, steps := range []string{"v1 v2! v1", "v1 v2? v1 v2", "v1 v2? v3 v2", "v1 v2? v3! v2"} {
		r, a := acpRig(t)
		r.claude(t, "a", `[{"id":"x"}]`, nil)
		for _, step := range strings.Fields(steps) {
			a.version, a.err = strings.TrimRight(step, "!?"), nil
			if strings.HasSuffix(step, "?") {
				a.err = errors.New("not signed in")
			}
			if strings.HasSuffix(step, "!") {
				r.fetchModels(t, "a")
			} else {
				a.check()
			}
			if a.err == nil {
				wantStored(t, r, "OPUS "+a.version, "")
			}
		}
	}
}

// A list that does not say which one version it came from may be stale.
func TestACPModelsRefreshUnknownVersion(t *testing.T) {
	for _, list := range []string{`[{"id":"old"}]`, `[{"id":"old","claudeCodeVersion":"v1"},{"id":"older","claudeCodeVersion":"v0"}]`} {
		r, a := acpRig(t)
		r.claude(t, "a", list, nil)
		a.check()
		wantStored(t, r, `"opus"`, `"old`)
	}

}

// Claude Code upgraded while its agent is asked, by the user or by a check:
// the list, either version's, is fetched again. So is one a user's slow fetch
// puts over a newer one. Each with a linked provider, whose list has no version.
func TestACPModelsRefreshUpgradedMeanwhile(t *testing.T) {
	for _, first := range []string{"check", "fetch", "slow fetch"} {
		r, a := acpRig(t)
		r.insert(t, map[string]any{"id": "api", "type": "azure"})
		r.claude(t, "a", `[{"id":"old","claudeCodeVersion":"v0"}]`, map[string]any{"acpApiProviderId": "api"})
		a.during = func() {
			a.during, a.version = nil, "v2"
			if first == "slow fetch" {
				a.check()
				wantStored(t, r, `"name":"OPUS v2"`, "v1")
			}
		}
		if first == "check" {
			a.check()
		} else {
			r.fetchModels(t, "a")
		}
		wantStored(t, r, `"name":"OPUS v1"`, "v2")
		a.check()
		wantStored(t, r, `"name":"OPUS v2"`, "v1")
	}
}

// An agent that fails, or names no model, leaves the list as it is, is not
// started again until something changes, and is not quoted in the log.
func TestACPModelsRefreshKeepsListOnFailure(t *testing.T) {
	for name, session := range map[string]string{
		"fails":       ``,
		"no models":   `{"sessionId":"s"}`,
		"empty name":  `{"models":{"availableModels":[""]}}`,
		"empty model": `{"models":{"availableModels":[{}]}}`,
		"named empty": `{"configOptions":[{"id":"model","category":"model","type":"select","options":[{"value":"","name":"None"}]}]}`,
		"empty value": `{"configOptions":[{"id":"model","category":"model","type":"select","options":[{"value":""}]}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			out := logged(t)
			r, a := acpRig(t)
			if a.session = session; session == "" {
				a.err = errors.New("bad key FAKE-KEY")
			}
			list := `[{"id":"old"},{"id":"mine","isManual":true}]`
			r.claude(t, "a", list, nil)
			a.check()
			a.version = "" // unreadable once
			a.check()
			a.version = "v1"
			a.check()
			if s := r.stored(t, "a"); s != list || a.runs != 1 || a.told != 0 {
				t.Fatalf("stored %s after %d agents, told %d times", s, a.runs, a.told)
			}
			if s := out.String(); strings.Contains(s, "FAKE-KEY") || !strings.Contains(s, "listed no models for provider a") {
				t.Errorf("logged %s", s)
			}
			r.fetchModels(t, "a") // what a user's fetch makes up is no version's list
			wantStored(t, r, "", "claudeCodeVersion")
			r.exec(t, `update providers set acp_args = '["--other"]'`)
			a.err, a.session, a.ids = nil, "", []string{"default", "model-0"} // named so by the agent
			a.check()
			wantStored(t, r, `"id":"default","name":"DEFAULT v1"`, `"old"`)
			wantStored(t, r, `"id":"model-0","name":"MODEL-0 v1"`, "")
			a.version, a.session = "v2", `{"models":{"availableModels":[{},{"modelId":"model-0","name":"Real"}]}}`
			a.check()
			wantStored(t, r, `"id":"model-0","name":"Real"`, "v1")
		})
	}
}

// A launch that would run the adapter's own Claude Code is no failure: the same
// version is fetched once the launch would run the user's.
func TestACPModelsRefreshAfterBundled(t *testing.T) {
	out := logged(t)
	r, a := acpRig(t)
	r.claude(t, "a", `[{"id":"opus","claudeCodeVersion":"v0"}]`, nil)
	a.bundled = true
	a.check()
	if a.runs != 0 || out.Len() != 0 {
		t.Fatalf("%d agents, logged %s", a.runs, out)
	}
	a.bundled = false
	a.check()
	wantStored(t, r, `"name":"OPUS v1"`, "v0")
}

// What the user set up is kept, whether the agent offers the model or not.
func TestACPModelsRefreshKeepsUserModels(t *testing.T) {
	out := logged(t)
	r, a := acpRig(t)
	r.claude(t, "a", `[{"id":"plain","customHeaders":"","capabilityOverrides":null,"providerOptions":{}},`+
		`{"id":"set","customHeaders":"{\"x\":1}","claudeCodeVersion":"v0"},{"id":"format","apiFormat":"openai-chat"},`+
		`{"id":"opus","name":"Old","apiFormat":"anthropic","extraBody":"{\"y\":1}"},`+
		`{"id":"mine","name":"Mine","isManual":true},{"id":"gone","isManual":true}]`, nil)
	a.ids = []string{"opus", "mine"}
	a.check()
	wantStored(t, r, `{"id":"set","customHeaders":"{\"x\":1}"},{"id":"format","apiFormat":"openai-chat"}]`, `"plain"`)
	wantStored(t, r, `"id":"opus","name":"OPUS v1"`, "")
	wantStored(t, r, `"extraBody":"{\"y\":1}","apiFormat":"anthropic"}`, "")
	wantStored(t, r, `{"id":"mine","name":"Mine",`, "")
	wantStored(t, r, `"isManual":true},{"id":"gone","isManual":true}`, "")
	if !strings.Contains(out.String(), "has 5 models") {
		t.Errorf("logged %s", out)
	}

	// Which of two of an ID, or one without, to keep is the user's call.
	for _, list := range []string{`[{"id":"opus","customHeaders":"x"},{"id":"opus"}]`,
		`[{"id":["bad"],"customHeaders":"x"},{"id":"opus"}]`, `[null,{"id":"opus"}]`, `[{"id":"","name":"Mine","isManual":true},{"id":"opus"}]`} {
		r, a := acpRig(t)
		r.claude(t, "a", list, nil)
		a.check()
		if wantStored(t, r, list, ""); a.runs != 0 {
			t.Errorf("%s: %d agents", list, a.runs)
		}
	}
}

// A provider, or the one it is linked to, changed meanwhile keeps its list and
// is asked again at the next check; one turned off is not even started.
func TestACPModelsRefreshChangedMeanwhile(t *testing.T) {
	for _, c := range []struct {
		change  string
		reading bool
		runs    int
	}{
		{`update providers set acp_args = '["--other"]' where id = 'a'`, false, 1},
		{`update providers set api_key = 'other' where id = 'api'`, false, 1},
		{`update providers set enabled = 0 where id = 'a'`, true, 0},
	} {
		r, a := acpRig(t)
		list := `[{"id":"old","claudeCodeVersion":"v0"}]`
		r.insert(t, map[string]any{"id": "api", "type": "openai"})
		r.claude(t, "a", list, map[string]any{"acpApiProviderId": "api"})
		if a.during = func() { r.exec(t, c.change) }; c.reading {
			a.reading = a.during
		}
		a.check()
		if s := r.stored(t, "a"); s != list || a.runs != c.runs || a.told != 0 {
			t.Errorf("%s: stored %s after %d agents, told %d times", c.change, s, a.runs, a.told)
		}
		a.reading, a.during = nil, nil
		r.exec(t, `update providers set enabled = 1`)
		a.check()
		wantStored(t, r, `"opus"`, `"old"`)
	}

	r, a := acpRig(t) // turned off while the one before it was asked
	r.claude(t, "a", `[{"id":"old"}]`, map[string]any{"createdAt": "2026-01-02T00:00:00.000Z"})
	r.claude(t, "b", `[{"id":"old"}]`, nil)
	a.during = func() { r.exec(t, `update providers set enabled = 0 where id = 'b'`) }
	a.check()
	if a.runs != 1 {
		t.Errorf("started %d agents", a.runs)
	}
}

// Quitting Alma while the agent is asked is not the agent's failure.
func TestACPModelsRefreshQuit(t *testing.T) {
	r, a := acpRig(t)
	r.claude(t, "a", `[{"id":"old"}]`, nil)
	ctx, quit := context.WithCancel(context.Background())
	a.during, a.err = quit, context.Canceled
	a.alma.Refresh(ctx)
	wantStored(t, r, `[{"id":"old"}]`, "")
	a.during, a.err = nil, nil
	a.check()
	wantStored(t, r, `"opus"`, "")
}

// Only an enabled Claude Code provider with a list of its agent's is asked.
func TestACPModelsRefreshSkips(t *testing.T) {
	r, a := acpRig(t)
	list := `[{"id":"old"}]`
	r.claude(t, "off", list, map[string]any{"enabled": 0})
	r.claude(t, "empty", `[]`, nil)
	r.claude(t, "api", list, map[string]any{"type": "openai"})
	r.claude(t, "linked", list, map[string]any{"acpApiProviderId": "api"})
	a.check()
	r.claude(t, "a", `[{"id":"old","claudeCodeVersion":"v1"}]`, nil)
	a.version = "" // another agent, or it could not be read
	a.check()
	if a.runs != 0 {
		t.Errorf("started %d agents", a.runs)
	}
}

// A linked provider that lists nothing leaves the list to the agent, so an
// upgrade changes it; one the linked provider gave, an upgrade does not.
func TestACPModelsRefreshLinked(t *testing.T) {
	r, a := acpRig(t)
	r.insert(t, map[string]any{"id": "api", "type": "azure"})
	r.claude(t, "a", `[]`, map[string]any{"acpApiProviderId": "api"})
	r.fetchModels(t, "a")

	r.exec(t, `update providers set type = 'custom', base_url = '`+r.url+`' where id = 'api'`)
	r.up.handle = func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"data":[{"id":"theirs"}]}`)) }
	a.version = "v2"
	a.check()
	wantStored(t, r, `"OPUS v2"`, "v1")
	if n := len(r.up.take()); n != 0 {
		t.Errorf("the check asked the linked provider %d times", n)
	}

	a.reads, a.runs = 0, 0
	r.fetchModels(t, "a")
	if a.reads != 0 {
		t.Errorf("read Claude Code's version %d times for the linked provider's list", a.reads)
	}
	a.version = "v3"
	a.check()
	wantStored(t, r, `"theirs"`, `"opus"`)
	if a.runs != 0 {
		t.Errorf("started %d agents", a.runs)
	}
}

// The first check comes 20 seconds after launch, then one every 30 minutes.
func TestACPModelsRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start, ctx := time.Now(), t.Context()
		var at []time.Duration
		m := &ACPModels{Service: &Service{DB: func() *sql.DB { // each check asks for it
			at = append(at, time.Since(start))
			return nil
		}}}
		go m.Run(ctx, func(context.Context) error { return nil })
		time.Sleep(time.Hour + time.Minute)
		synctest.Wait()
		if s := fmt.Sprint(at); s != "[20s 30m20s 1h0m20s]" {
			t.Errorf("checked at %s", s)
		}
	})
}
