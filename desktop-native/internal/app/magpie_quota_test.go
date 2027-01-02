package app

import (
	"bytes"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// TestGwQuotaBox: a Magpie provider's page shows each account's allowance
// as Magpie knows it, the first few until "Show all"; Refresh has Magpie
// read them again, and a Magpie that can't tell says why (Discord: lzyleo.).
func TestGwQuotaBox(t *testing.T) {
	var asked []string
	status, answer := 200, ""
	soon := time.Now().Add(3 * time.Hour).UTC().Format(time.RFC3339)
	later := time.Now().Add(70 * time.Hour).UTC().Format(time.RFC3339)
	cards := fmt.Sprintf(`{"cards":[
{"name":"Claude Code","account":"Work","plan":"max","windows":[{"name":"5 hours","used":62.687105,"resetsAt":%[1]q},{"name":"7 days","used":93,"resetsAt":%[2]q},{"name":"7 days · Fable","used":8,"resetsAt":%[2]q}]},
{"name":"Claude Code","account":"somebody.with.a.long.name@a-long-domain.example.com","plan":"ultra","windows":[{"name":"5 hours","used":0},{"name":"7 days","used":71,"resetsAt":%[2]q}]},
{"name":"Antigravity","plan":"Google AI Ultra","asOf":%[1]q,"windows":[{"name":"7 days","group":"Gemini","used":20},{"name":"5 hours","group":"Claude & GPT","used":0}]},
{"name":"Cursor","plan":"Pro","windows":[{"name":"Month","used":15,"display":"7.48 / 50","resetsAt":%[2]q},{"name":"Tab","used":0,"unlimited":true,"display":"Unlimited"}]},
{"name":"DeepSeek","balance":"$75.00","windows":[]},
{"name":"WorkBuddy","account":"Free one","windows":[]}]}`, soon, later)
	answer = cards
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.Path)
		w.WriteHeader(status)
		fmt.Fprint(w, answer)
	}))
	defer srv.Close()

	a := New()
	posted := make(chan func(), 16)
	a.post = func(fn func()) { posted <- fn }
	a.client = api.NewClient(srv.URL)
	st := &provState{}
	prov := &api.ProvConfig{ID: "k8f2", Type: "openai", APIKey: "sk-magpie-1", BaseURL: "http://10.0.0.2:3425/v1"}
	p := theme.Light()
	if os.Getenv("GWQ_DARK") != "" {
		p = theme.Dark()
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Padding(16).Width(592).Background(p.Background).Children(func() {
			a.gwQuotaBox(c, p, st, prov)
		})
	}, 592, 700)
	tt.SetScale(2)
	run := func() {
		t.Helper()
		tt.Frame()
		deadline := time.After(5 * time.Second)
		for st.gwQuota[prov.ID] == nil || st.gwQuota[prov.ID].loading {
			select {
			case fn := <-posted:
				fn()
			case <-deadline:
				t.Fatal("timed out")
			case <-time.After(5 * time.Millisecond):
			}
			tt.Frame()
		}
		tt.Frame()
	}
	shot := func(name string) {
		if dir := os.Getenv("AGY_SHOTS"); dir != "" {
			var b bytes.Buffer
			_ = png.Encode(&b, tt.Image())
			_ = os.WriteFile(dir+"/"+name+".png", b.Bytes(), 0o644)
		}
	}
	has := func(yes bool, words ...string) {
		t.Helper()
		texts := strings.Join(tt.Texts(), "\n")
		for _, w := range words {
			if strings.Contains(texts, w) != yes {
				t.Errorf("%q shown = %v in\n%s", w, !yes, texts)
			}
		}
	}

	run()
	shot("gwq-first")
	has(true, "Usage quota", "Claude Code", "max · Work", "5-hour", "37% left", "7-day · Fable", "92% left", "Gemini\n7-day",
		"Claude & GPT\n5-hour", "as of ", "Monthly", "7.48 / 50", "Unlimited", "Show all (6)")
	has(false, "DeepSeek", "WorkBuddy", "85% left")
	if tt.Click("Show all (6)") != nil {
		t.Fatal("no Show all")
	}
	tt.Frame()
	has(true, "DeepSeek", "$75.00", "WorkBuddy", "No data")
	has(false, "Show all")
	shot("gwq-all")
	if n := len(asked); n != 1 || asked[0] != "GET /api/providers/k8f2/gateway-quotas" {
		t.Fatalf("asked %v", asked)
	}

	// Refresh asks Magpie to read again; an answer without cards says why
	// and keeps the last ones.
	answer = `{"cards":[],"reason":"unreachable"}`
	a.gwQuotaFetch(st.gwQuota[prov.ID], prov.ID, true)
	run()
	if asked[len(asked)-1] != "POST /api/providers/k8f2/gateway-quotas/refresh" {
		t.Fatalf("asked %v", asked)
	}
	has(true, "Magpie isn't answering", "Claude Code")

	// A Magpie with no account that has a quota: no empty box.
	st.gwQuota, answer = nil, `{"cards":[]}`
	run()
	has(false, "Usage quota")

	// An older server has no such route: no box.
	st.gwQuota, status = nil, 404
	run()
	has(false, "Usage quota")

	// Another vendor's provider is never asked.
	n := len(asked)
	prov = &api.ProvConfig{ID: "o", Type: "openai", APIKey: "sk-1", BaseURL: "https://api.openai.com/v1"}
	tt.Frame()
	tt.Frame()
	if len(asked) != n || st.gwQuota["o"] != nil {
		t.Error("a provider that isn't Magpie was asked for its quotas")
	}
	has(false, "Usage quota")
}

// The detail card is 124pt wide at the smallest Settings width, 324pt
// at 800pt and 504pt at the default width. Leave room outside it in the
// tester so the window doesn't clip the very overflow we're looking for.
func TestGwQuotaCardFitsItsColumn(t *testing.T) {
	defer i18n.SetLanguage(i18n.Tag())
	p := theme.Light()
	now := time.Now()
	reset := now.AddDate(0, 0, 7).Format(time.RFC3339)
	q := api.GatewayQuotaCard{Name: "Demo", Windows: []api.GatewayQuotaWindow{
		{Name: "7 days", Used: 24, ResetsAt: reset},
		{Name: "Credits", Display: "625 / 10000", Used: 6.25},
		{Name: "Requests", Text: "4 / 20"},
		{Name: "Tab", Unlimited: true},
	}}
	for _, lang := range []string{"en", "zh-CN"} {
		i18n.SetLanguage(lang)
		for _, width := range []float32{124, 295, 296, 308, 324, 344, 504} {
			t.Run(fmt.Sprintf("%s/%.0f", lang, width), func(t *testing.T) {
				tt := ui.NewTester(func(c *ui.Context) {
					ui.Column(c).AlignItems(ui.Start).Children(func() {
						sGroup(c, p, "", func() { gwQuotaCard(c, p, 0, &q) }).Width(width)
					})
				}, 600, 500)
				tt.SetRendering(false)
				tt.Frame()
				const inset = sgCardPadX + sgRule
				check := func(label string) ui.Rect {
					t.Helper()
					r, ok := tt.Find(label)
					if !ok || r.W <= 0 || r.H <= 0 || r.X < inset-1 || r.X+r.W > width-inset+1 {
						t.Errorf("%q outside the card's content [%d, %.0f]: %+v", label, inset, width-inset, r)
					}
					return r
				}
				for _, w := range q.Windows {
					name, left := check(gwQuotaWindowName(w)), check(gwQuotaWindowLeft(w))
					if width <= 295 && left.Y < name.Y+name.H {
						t.Errorf("%q: expected the figure below the name, got %+v and %+v", w.Name, name, left)
					}
					if width >= 296 && w.ResetsAt == "" && name.Y != left.Y {
						t.Errorf("%q wrapped with room to spare", w.Name)
					}
					if w.ResetsAt != "" {
						at := check(brOaClT("resetsAt", "resets {{time}}", "time", brOaResetTime(reset, now)))
						if at.Y < left.Y+left.H && at.X < left.X+left.W {
							t.Errorf("reset overlaps the figure: %+v and %+v", at, left)
						}
						if width == 504 && (name.Y != left.Y || left.Y != at.Y) {
							t.Error("name, figure and reset should share a line in a wide card")
						}
					}
				}
			})
		}
	}
}

func TestGwQuotaWhyIsTranslated(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range []string{"unreachable", "tooOld", "refused", "failed"} {
		s := gwQuotaWhy(r)
		if s == "" || seen[s] {
			t.Errorf("%s: %q", r, s)
		}
		seen[s] = true
	}
}
