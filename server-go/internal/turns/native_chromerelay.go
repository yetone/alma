package turns

// The ChromeRelay* tools (electron/tools/chromeRelay.ts) in a Go turn. Once
// the Go server owns the Chrome extension's socket (B37), Node's tools only
// post their requests back to it; Node sets TurnNativeTools.ChromeRelay then
// (unless ALMA_NODE_CHROME_RELAY_TOOLS=1) and the turn runs them on the Go
// hub directly (chromerelay.RunTool), with Node's results and throws.

import (
	"context"
	"time"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/provider"
)

// ChromeRelayHost is the Go server's Chrome extension hub
// (*chromerelay.Hub).
type ChromeRelayHost interface {
	RunTool(ctx context.Context, name string, input []byte) ([]byte, error)
	Hung(err error) bool
}

// chromeRelayKind: the ChromeRelay* tools.
func chromeRelayKind(kind string) bool {
	switch kind {
	case "ChromeRelayListTabs", "ChromeRelayNavigate", "ChromeRelayClick", "ChromeRelayType", "ChromeRelayScreenshot",
		"ChromeRelayRead", "ChromeRelayReadDom", "ChromeRelayEval", "ChromeRelayScroll", "ChromeRelayUpload",
		"ChromeRelayBack", "ChromeRelayForward", "ChromeRelayCloseTab":
		return true
	}
	return false
}

func (t *turn) chromeRelayHost() ChromeRelayHost {
	if t.r.ChromeRelay == nil {
		return nil
	}
	return t.r.ChromeRelay()
}

// chromeRelayRun runs one call: the hub's throw is the tool's error; a
// request Node would never settle hangs until the call's timeout.
func chromeRelayRun(ctx context.Context, h ChromeRelayHost, kind string, in *jsjson.Object) (any, error) {
	b, err := jsjson.Marshal(in)
	if err != nil {
		return nil, errNativeFallback
	}
	out, err := h.RunTool(ctx, kind, b)
	if err != nil {
		if h.Hung(err) {
			<-ctx.Done()
			// execNative's select has taken the timeout by now.
			time.Sleep(100 * time.Millisecond)
			return nil, ctx.Err()
		}
		return nil, &nativeToolError{Msg: err.Error()}
	}
	return jsjson.Decode(out)
}

// chromeRelayScreenshotModelOutput is ChromeRelayScreenshot's toModelOutput:
// the preview as a JPEG with its caption for vision-capable models, else the
// caption and imageNotLoadedNotice. A string (the vision gate's reason) is
// returned as text.
func chromeRelayScreenshotModelOutput(out any, visionInput *bool) provider.ToolResultOutput {
	o, ok := out.(*jsjson.Object)
	if !ok || o == nil {
		s, _ := out.(string)
		return provider.ToolResultOutput{Type: "text", Value: s}
	}
	get := func(k string) any { v, _ := o.Get(k); return v }
	image, _ := get("image_base64").(string)
	if jsTruthy(get("success")) && image != "" {
		if visionInput == nil || !*visionInput {
			notice := toolImageNoticeUnconfirmed
			if visionInput != nil {
				notice = toolImageNoticeUnsupported
			}
			return provider.ToolResultOutput{
				Type: "text",
				Value: "Chrome tab screenshot (" + jsTemplateField(o, "width") + "x" + jsTemplateField(o, "height") +
					") - " + jsTemplateField(o, "title") + " (" + jsTemplateField(o, "url") +
					"). Full resolution saved at: " + jsTemplateField(o, "full_image_path") + "\n" + notice,
			}
		}
		caption := "Chrome tab screenshot (" + jsTemplateField(o, "width") + "x" + jsTemplateField(o, "height") +
			", resized to 1024px wide for context) - " + jsTemplateField(o, "title") + " (" + jsTemplateField(o, "url") +
			"). Full resolution saved at: " + jsTemplateField(o, "full_image_path")
		fn, _ := get("full_image_path").(string)
		return provider.ToolResultOutput{Type: "content", Content: []provider.ToolResultContent{
			{Type: "text", Text: caption},
			{Type: "file", Data: provider.DataFromBase64(image), MediaType: "image/jpeg", Filename: fn},
		}}
	}
	if e, ok := get("error").(string); ok && e != "" {
		return provider.ToolResultOutput{Type: "text", Value: e}
	}
	return provider.ToolResultOutput{Type: "text", Value: "Screenshot failed"}
}
