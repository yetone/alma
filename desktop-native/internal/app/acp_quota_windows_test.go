package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestWindowsProviderQuotas(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	main := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/acp/agy-usage":
			id := r.URL.Query().Get("providerId")
			switch id {
			case "":
				select {
				case <-main:
				case <-r.Context().Done():
					return
				}
			case "office & school":
				fmt.Fprintf(w, `{"providerId":%q,"windows":[{"group":"Gemini","window":"weekly","remaining":20},{"group":"Gemini","window":"fiveHour","remaining":0}]}`, id)
				return
			}
			// Also emulate an older server returning default data for an unknown id.
			fmt.Fprint(w, `{"windows":[{"group":"Gemini","window":"weekly","remaining":60}]}`)
		case "/api/quotas":
			fmt.Fprint(w, `{"accounts":[
				{"id":"codex:one","provider":"codex","name":"Codex","windows":[{"name":"7 days","used":50}]},
				{"id":"codex:two","provider":"codex","name":"Codex","label":"Work","windows":[{"name":"7 days","used":70}]},
				{"id":"agy:one","provider":"agy","name":"Other provider","windows":[{"name":"5 hours","used":80}]}
			]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	defer func() {
		select {
		case <-main:
		default:
			close(main)
		}
	}()
	a := New()
	defer a.Close()
	a.client = api.NewClient(srv.URL)
	posted := make(chan func(), 32)
	a.post = func(f func()) { posted <- f }
	st := a.provState()
	def := api.ProvConfig{ID: "antigravity-acp", Type: "acp", AcpCommand: "agy", Enabled: true}
	other := def
	other.ID = "office & school"
	other.AcpEnv = map[string]string{"GEMINI_HOME": "C:/Work profile/.gemini"}
	prov := &def
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(450).Children(func() {
			a.agyQuotaBox(c, p, st, prov)
			a.codexQuotaBox(c, p, prov)
		})
	}, 480, 320)
	tt.SetScale(.5)
	wait := func(until func() bool) {
		t.Helper()
		tt.Frame()
		deadline := time.After(4 * time.Second)
		for !until() {
			select {
			case f := <-posted:
				f()
			case <-deadline:
				t.Fatalf("timeout: %v", tt.Texts())
			}
			tt.Frame()
		}
	}
	tt.Frame()
	prov = &other
	wait(func() bool { return !st.agyAccountQuota(prov).loading })
	close(main)
	wait(func() bool { return !st.agyQuota.loading })
	if !tt.HasText("20% left") || !tt.HasText("0% left") || tt.HasText("60% left") {
		t.Fatalf("a late reply changed accounts: %v", tt.Texts())
	}
	prov = &def
	tt.Frame()
	if !tt.HasText("60% left") || tt.HasText("20% left") {
		t.Fatal(tt.Texts())
	}
	prov = &other
	before := st.agyAccountQuota(prov)
	prov.AcpEnv["GEMINI_HOME"] = "C:/Another/.gemini"
	if s := st.agyAccountQuota(prov); s == before || s.asked || len(s.windows) > 0 {
		t.Fatal("stale quota after editing a profile")
	}
	st.updating[prov.ID] = time.Now().Add(2 * time.Second)
	tt.Frame()
	if st.agyAccountQuota(prov).asked || tt.HasText("20% left") {
		t.Fatal("requested old profile before the edit was saved")
	}
	delete(st.updating, prov.ID)
	prov.Enabled = false
	tt.Frame()
	if st.agyAccountQuota(prov).asked {
		t.Fatal("queried a disabled profile")
	}
	prov.Enabled = true
	other.ID = "old-server"
	wait(func() bool { return !st.agyAccountQuota(prov).loading })
	if tt.HasText("60% left") || !st.agyAccountQuota(prov).failed {
		t.Fatal("default login leaked from an older server")
	}
	for _, key := range []string{"UserProfile", "home", "gemini_home", "AGY_CLI_FORCE_FILE_TOKEN_STORAGE"} {
		other.AcpEnv = map[string]string{key: "custom"}
		if st.agyAccountQuota(&other).profile != other.ID {
			t.Fatalf("a %s override borrowed the default login", key)
		}
	}
	prov = &api.ProvConfig{ID: "codex-acp", AcpCommand: "codex-acp", Enabled: true, Type: "acp"}
	a.settingsTree = map[string]any{"general": map[string]any{"hiddenFeatures": []any{featQuota}}}
	if a.quotaHere() != nil {
		t.Fatal("sidebar should stay hidden")
	}
	wait(func() bool { return tt.HasText("50% left") })
	if !tt.HasText("Codex · Work") || !tt.HasText("30% left") {
		t.Fatalf("missing second Codex login or its limits: %v", tt.Texts())
	}
	if !tt.HasText("7-day") || strings.Contains(strings.Join(tt.Texts(), " "), "Other provider") {
		t.Fatal(tt.Texts())
	}
	prov.AcpAPIProviderID = "linked-api"
	tt.Frame()
	if tt.HasText("50% left") {
		t.Fatal("an API key is not a Codex subscription")
	}
	prov.AcpAPIProviderID = ""
	prov.AcpAuthMethodID = "openai-api-key"
	tt.Frame()
	if tt.HasText("50% left") {
		t.Fatal("a different auth method showed the local subscription")
	}
	prov.AcpAuthMethodID = "chatgpt"
	prov.AcpEnv = map[string]string{"Codex_Home": "C:/Work"}
	tt.Frame()
	if tt.HasText("50% left") {
		t.Fatal("a provider with its own home showed the default subscription")
	}
	prov.AcpEnv = nil
	tt.Frame()
	if !tt.HasText("50% left") {
		t.Fatal("missing ChatGPT subscription")
	}
}
