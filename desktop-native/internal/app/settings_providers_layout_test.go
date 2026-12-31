package app

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSettingsProvidersAPIProviderRowKeepsHintReadable(t *testing.T) {
	prev := frQsProbe
	frQsProbe = func() []string { return []string{"magpie", "claude-code-acp"} }
	t.Cleanup(func() { frQsProbe = prev })

	const magpie = `{"id":"magpie","name":"Magpie","type":"custom","apiKey":"fixture","baseURL":"` + magpieGatewayBaseURL + `","enabled":true,"models":["m1"],"availableModels":[{"id":"m1"}]}`
	const claude = `{"id":"claude-code-acp","name":"Claude Code (ACP)","type":"acp","apiKey":"fixture","acpCommand":"claude-code-acp","enabled":true,"models":["sonnet","opus"]}`
	hint := provT("settings.providersUi.runClaudeLoginHint")
	for _, tc := range []struct{ name, providers, hint string }{
		{"empty", claude, hint + " " + provT("settings.providersUi.noCompatibleProvidersAnthropic")},
		{"compatible", claude + "," + magpie, hint},
	} {
		for _, w := range []int{800, 870, 975, 976, 977, 979, 980, 981, 1000, 1200} {
			t.Run(fmt.Sprintf("%s-w%d", tc.name, w), func(t *testing.T) {
				sh := newSettingsHarnessWith(t, "providers", 740, func(rw http.ResponseWriter, r *http.Request) bool {
					switch strings.TrimSuffix(r.URL.Path, "/") {
					case "/api/providers":
						fmt.Fprintf(rw, "[%s]", tc.providers)
					case "/api/claude-subscription/quota":
						rw.Write([]byte(`{"fiveHour":{"utilization":42,"resetsAt":"2099-01-01T00:00:00Z"},"sevenDay":{"utilization":81,"resetsAt":null},"subscriptionType":"max"}`))
					default:
						return false
					}
					return true
				})
				tt := sh.tt
				tt.SetSize(w, 740)
				tt.SetScale(2)
				tt.SetRendering(false)
				st := sh.a.provState()
				st.active = "claude-code-acp"
				for i := 0; i < 120 && (!st.loaded || !tt.HasText("58% left")); i++ {
					sh.drainFor(5 * time.Millisecond)
				}
				sh.frames(40)
				title, _ := tt.Find("API provider")
				hint, _ := tt.Find(tc.hint)
				pick, ok := tt.Find(provT("settings.providersUi.noneUseAnthropicDirectly"))
				if !ok {
					t.Fatal("provider select missing")
				}
				t.Logf("title=%+v hint=%+v pick=%+v", title, hint, pick)
				if title.H > 24 || hint.W < 160 {
					t.Errorf("text crushed: title=%+v hint=%+v", title, hint)
				}
				if rectsOverlap(hint, pick) || rectsOverlap(title, pick) || pick.X+pick.W > float32(w)-30 {
					t.Errorf("select collides: pick=%+v", pick)
				}
				if beside := pick.Y < hint.Y+hint.H; w >= 1200 && !beside {
					t.Error("select left its row in a wide window")
				}
				tt.ClickAt(pick.X+pick.W-10, pick.Y+pick.H/2)
				sh.frames(4)
				if !sh.a.sw.selState("prov-acp-api-claude-code-acp").open {
					t.Error("select did not open")
				}
			})
		}
	}
}
