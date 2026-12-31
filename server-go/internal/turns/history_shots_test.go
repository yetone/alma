package turns

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

// Fixture screenshots: fake base64 (a PNG and a JPEG magic), never a capture.
const (
	g269PNG = "iVBORw0KGgo="
	g269JPG = "/9j/AA=="
)

func g269Part(tool, output string) string {
	return `{"type":"tool-` + tool + `","toolCallId":"c-` + tool + `","state":"output-available","input":{},"output":` + output + `}`
}

func g269Msgs(parts ...string) string {
	return `[{"id":"u","role":"user","parts":[{"type":"text","text":"look"}]},{"id":"a","role":"assistant","parts":[` +
		strings.Join(parts, ",") + `]},{"id":"u2","role":"user","parts":[{"type":"text","text":"again"}]}]`
}

func g269Convert(t *testing.T, messages string, vision *bool) (string, error) {
	t.Helper()
	req := TurnHistoryRequest{Messages: []json.RawMessage{}, ShotTools: []string{"BrowserScreenshot", "ChromeRelayScreenshot", "Screenshot"}, VisionInput: vision}
	if err := json.Unmarshal([]byte(messages), &req.Messages); err != nil {
		t.Fatal(err)
	}
	msgs, err := ConvertHistory(&req)
	if err != nil {
		return "", err
	}
	b, err := jsjson.Marshal(msgs)
	if err != nil {
		t.Fatal(err)
	}
	return string(b), nil
}

// TestG269ConvertShots: a replayed screenshot result goes through the
// tool's toModelOutput (browser.ts / chromeRelay.ts) in Go.
func TestG269ConvertShots(t *testing.T) {
	yes, no := true, false
	browser := g269Part("BrowserScreenshot", `{"success":true,"image_base64":"`+g269PNG+`","width":800,"height":600,"title":"T","url":"https://example.invalid/"}`)
	relay := g269Part("ChromeRelayScreenshot", `{"success":true,"image_base64":"`+g269JPG+`","width":1600,"height":900,"title":"R","url":"https://example.invalid/r","full_image_path":"/tmp/x.png"}`)
	msgs := g269Msgs(browser, relay)

	got, err := g269Convert(t, msgs, &yes)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Browser screenshot (800x600) - T (https://example.invalid/)", `"mediaType":"image/png"`,
		"Chrome tab screenshot (1600x900, resized to 1024px wide for context) - R (https://example.invalid/r). Full resolution saved at: /tmp/x.png",
		`"mediaType":"image/jpeg"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("vision: no %q in %s", want, got)
		}
	}

	// A model without vision: both BrowserScreenshot and ChromeRelayScreenshot
	// withhold their inline images in toModelOutput.
	got, err = g269Convert(t, msgs, &no)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "Browser screenshot (800x600) - T (https://example.invalid/)\\n"+toolImageNoticeUnsupported) ||
		!strings.Contains(got, "Chrome tab screenshot (1600x900) - R (https://example.invalid/r). Full resolution saved at: /tmp/x.png\\n"+toolImageNoticeUnsupported) ||
		strings.Contains(got, "image/png") || strings.Contains(got, "image/jpeg") {
		t.Errorf("no vision: %s", got)
	}

	// Legacy Screenshot built-in (retired from active catalog, replayed from old threads).
	legacy := g269Part("Screenshot", `{"success":true,"image_base64":"`+g269JPG+`","width":1280,"height":720,"full_image_path":"/tmp/legacy.jpg"}`)
	got, err = g269Convert(t, g269Msgs(legacy), &yes)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "Screenshot captured (1280x720, resized to 1024px wide for context). Full resolution saved at: /tmp/legacy.jpg") ||
		!strings.Contains(got, `"mediaType":"image/jpeg"`) {
		t.Errorf("legacy screenshot vision: %s", got)
	}
	got, err = g269Convert(t, g269Msgs(legacy), &no)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "Screenshot captured (1280x720) and saved at: /tmp/legacy.jpg\\n"+toolImageNoticeUnsupported) ||
		strings.Contains(got, g269JPG) {
		t.Errorf("legacy screenshot no vision: %s", got)
	}

	// The vision gate's reason (a string) and a failure.
	got, err = g269Convert(t, g269Msgs(g269Part("BrowserScreenshot", `"blocked by the gate"`), g269Part("ChromeRelayScreenshot", `{"success":false}`), g269Part("Screenshot", `{"success":false,"error":"denied"}`)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "blocked by the gate") || !strings.Contains(got, "Screenshot failed") || !strings.Contains(got, "denied") {
		t.Errorf("text outputs: %s", got)
	}

	// Outputs JS reads otherwise: Node converts.
	for _, out := range []string{
		`5`, `true`, `[1]`,
		`{"success":true,"image_base64":5}`,
		`{"error":{"x":1}}`,
		`{"success":true,"image_base64":"AA==","title":{"a":1}}`,
		`{"success":true,"image_base64":"AA==","width":[1]}`,
	} {
		for _, tool := range []string{"BrowserScreenshot", "ChromeRelayScreenshot", "Screenshot"} {
			_, err := g269Convert(t, g269Msgs(g269Part(tool, out)), &yes)
			var fb errHistoryFallback
			if !errors.As(err, &fb) {
				t.Errorf("%s %s: %v", tool, out, err)
			}
		}
	}
}

// TestG269ApplyStrips: Go's runner offloads, then strips a replayed relay
// image for a model that does not see; Node is never asked.
func TestG269ApplyStrips(t *testing.T) {
	relay := g269Part("ChromeRelayScreenshot", `{"success":true,"image_base64":"`+g269JPG+`","width":1,"height":1,"title":"R","url":"https://example.invalid/","full_image_path":"/tmp/x.png"}`)
	body := func(vision string, offload bool) json.RawMessage {
		s := `{"messages":` + g269Msgs(relay) + `,"readTools":[],"shotTools":["ChromeRelayScreenshot"],"visionInput":` + vision + `,"galleryCacheDir":""`
		if offload {
			s += `,"imageOffloadAt":100,"attachmentsDir":` + mustJSON(t, t.TempDir())
		}
		return json.RawMessage(s + `}`)
	}
	for _, c := range []struct {
		vision    string
		offload   bool
		node      int
		image     bool
		noticeSub string
	}{
		{"false", true, 0, false, toolImageNoticeUnsupported},
		{"null", true, 0, false, toolImageNoticeUnconfirmed},
		{"true", true, 0, true, ""},
		{"false", false, 0, false, toolImageNoticeUnsupported}, // vision gate already withholds the image
		{"true", false, 1, false, ""},                          // image survives without offload inputs: Node's steps
	} {
		b := &fakeHistoryNodeBridge{out: json.RawMessage(`[{"role":"user","content":"node"}]`)}
		p := nodebridge.TurnPrepareResponse{TurnID: "t", HistoryInGo: body(c.vision, c.offload)}
		if err := applyHistoryInGo(context.Background(), b, &p); err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
		got := string(p.ModelMessages)
		if b.calls != c.node || strings.Contains(got, "image/jpeg") != c.image || !strings.Contains(got, c.noticeSub) {
			t.Errorf("%+v: node=%d %s", c, b.calls, got)
		}
	}
}
