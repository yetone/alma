package app

import (
	"bytes"
	"fmt"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestSettingsProvidersNarrowHeading verifies that in a narrow Settings window
// (down to its 600pt minimum width), the Providers page heading keeps the
// provider's name, description and action button ("Enable provider", or the
// test/enable controls) legible, non-overlapping and inside the window.
func TestSettingsProvidersNarrowHeading(t *testing.T) {
	prev := frQsProbe
	frQsProbe = func() []string { return []string{"magpie", "codex-acp"} }
	t.Cleanup(func() { frQsProbe = prev })

	shotDir := os.Getenv("ALMA_NARROW_SHOTS")
	if shotDir != "" {
		_ = os.MkdirAll(shotDir, 0o755)
	}

	const enabledList = `[
		{"id":"claude-code-acp","name":"Claude Code (ACP)","type":"acp","apiKey":"acp-provider","acpCommand":"npx","acpArgs":["-y","@agentclientprotocol/claude-agent-acp"],"enabled":true,"models":["sonnet","opus"],"availableModels":[{"id":"sonnet","name":"Sonnet"},{"id":"opus","name":"Opus"},{"id":"haiku","name":"Haiku"}]}
	]`

	for _, w := range []int{600, 637, 720, 800, 900, 980} {
		t.Run(fmt.Sprintf("disabled_openai_w%d", w), func(t *testing.T) {
			sh := newSettingsHarnessWith(t, "providers", 740, func(rw http.ResponseWriter, r *http.Request) bool {
				switch {
				case r.Method == http.MethodGet && strings.TrimSuffix(r.URL.Path, "/") == "/api/providers":
					rw.Write([]byte(enabledList))
				case r.URL.Path == "/api/claude-subscription/quota":
					rw.Write([]byte(`{"fiveHour":{"utilization":42,"resetsAt":"2099-01-01T00:00:00Z"},"sevenDay":{"utilization":81,"resetsAt":null},"subscriptionType":"max"}`))
				default:
					return false
				}
				return true
			})
			sh.tt.SetSize(w, 740)
			sh.tt.SetScale(2)
			sh.tt.SetRendering(false)
			st := sh.a.provState()
			st.active = "openai"
			for i := 0; i < 120 && !st.loaded; i++ {
				sh.drainFor(5 * time.Millisecond)
			}
			sh.frames(40)

			if shotDir != "" {
				sh.tt.SetRendering(true)
				sh.tt.Frame()
				var buf bytes.Buffer
				if err := png.Encode(&buf, sh.tt.Image()); err != nil {
					t.Fatal(err)
				}
				_ = os.WriteFile(filepath.Join(shotDir, fmt.Sprintf("openai-w%d.png", w)), buf.Bytes(), 0o644)
				sh.tt.SetRendering(false)
			}

			enableRect, ok := sh.tt.Find("Enable provider")
			if !ok {
				t.Fatalf("w=%d: Enable provider button not found in %v", w, sh.tt.Texts())
			}
			desc := provT(provPredefByID("openai").descKey)
			descRect, ok := sh.tt.Find(desc)
			if !ok {
				t.Fatalf("w=%d: description %q not found in %v", w, desc, sh.tt.Texts())
			}
			// Find the heading "OpenAI" (not the list item in prov-side).
			openaiRects := sh.tt.FindAll("OpenAI")
			var headName ui.Rect
			for _, r := range openaiRects {
				// The heading sits near descRect vertically; skip clipped list items.
				if r.W > 0 && r.H > 0 && r.Y <= descRect.Y && descRect.Y-r.Y < 40 {
					headName = r
					break
				}
			}
			if headName.W <= 0 {
				t.Fatalf("w=%d: heading OpenAI not found near desc %+v (all OpenAI=%+v)", w, descRect, openaiRects)
			}

			t.Logf("w=%d: name=%+v desc=%+v enable=%+v", w, headName, descRect, enableRect)

			if enableRect.X+enableRect.W > float32(w)+0.5 {
				t.Errorf("w=%d: Enable provider button overflows window right edge (%.1f > %d)", w, enableRect.X+enableRect.W, w)
			}
			if headName.W < 40 {
				t.Errorf("w=%d: heading name is crushed (width=%.1f < 40)", w, headName.W)
			}
			if descRect.W < 80 {
				t.Errorf("w=%d: heading description is crushed (width=%.1f < 80)", w, descRect.W)
			}
			if rectsOverlap(headName, enableRect) {
				t.Errorf("w=%d: heading name %+v overlaps Enable provider %+v", w, headName, enableRect)
			}
			if rectsOverlap(descRect, enableRect) {
				t.Errorf("w=%d: heading description %+v overlaps Enable provider %+v", w, descRect, enableRect)
			}
		})

		t.Run(fmt.Sprintf("enabled_claude_w%d", w), func(t *testing.T) {
			sh := newSettingsHarnessWith(t, "providers", 740, func(rw http.ResponseWriter, r *http.Request) bool {
				switch {
				case r.Method == http.MethodGet && strings.TrimSuffix(r.URL.Path, "/") == "/api/providers":
					rw.Write([]byte(enabledList))
				case r.URL.Path == "/api/claude-subscription/quota":
					rw.Write([]byte(`{"fiveHour":{"utilization":42,"resetsAt":"2099-01-01T00:00:00Z"},"sevenDay":{"utilization":81,"resetsAt":null},"subscriptionType":"max"}`))
				default:
					return false
				}
				return true
			})
			sh.tt.SetSize(w, 740)
			sh.tt.SetScale(2)
			sh.tt.SetRendering(false)
			st := sh.a.provState()
			st.active = "claude-code-acp"
			for i := 0; i < 120 && !sh.tt.HasText("58% left"); i++ {
				sh.drainFor(5 * time.Millisecond)
			}
			sh.frames(40)

			if shotDir != "" {
				sh.tt.SetRendering(true)
				sh.tt.Frame()
				var buf bytes.Buffer
				if err := png.Encode(&buf, sh.tt.Image()); err != nil {
					t.Fatal(err)
				}
				_ = os.WriteFile(filepath.Join(shotDir, fmt.Sprintf("claude-w%d.png", w)), buf.Bytes(), 0o644)
				sh.tt.SetRendering(false)
			}

			pctRect, ok := sh.tt.Find("58% left")
			if !ok {
				t.Fatalf("w=%d: quota 58%% left not found", w)
			}
			if pctRect.X+pctRect.W > float32(w)+0.5 {
				t.Errorf("w=%d: quota text overflows window right edge (%.1f > %d)", w, pctRect.X+pctRect.W, w)
			}
		})
	}
}
