package turns

import (
	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/provider"
)

// G269: a replayed BrowserScreenshot / ChromeRelayScreenshot result is
// converted by the tools' own toModelOutput (browser.ts, chromeRelay.ts),
// which Go already has for the live call. Kill switch
// ALMA_NODE_HISTORY_SHOTS=1 (turnprep's historyShotsInGo).

// shotModelOutput is the toModelOutput of a replayed screenshot tool under
// the turn's visionInput; an output Go would not render as Node does (a
// number, a boolean, an array, or an object whose fields JS would
// stringify otherwise) is Node's conversion.
func shotModelOutput(name string, vision *bool) func(ai.ToModelOutputOptions) (provider.ToolResultOutput, error) {
	return func(o ai.ToModelOutputOptions) (provider.ToolResultOutput, error) {
		switch out := o.Output.(type) {
		case nil, string:
		case *jsjson.Object:
			if out == nil {
				break
			}
			if why := shotOutputOdd(out); why != "" {
				return provider.ToolResultOutput{}, errHistoryFallback("a replayed " + name + " result " + why)
			}
		default:
			if !jsjson.IsUndefined(o.Output) {
				return provider.ToolResultOutput{}, errHistoryFallback("a replayed " + name + " result that is not an object")
			}
		}
		switch name {
		case "ChromeRelayScreenshot":
			return chromeRelayScreenshotModelOutput(o.Output, vision), nil
		case "Screenshot":
			return legacyScreenshotModelOutput(o.Output, vision), nil
		default:
			return browserScreenshotModelOutput(o.Output, vision), nil
		}
	}
}

// legacyScreenshotModelOutput is screenshot.ts's toModelOutput for historical
// Screenshot tool parts: the JPEG preview only for a model confirmed to see
// images (modelCanSeeImages), else the caption and imageNotLoadedNotice; a
// string output as is.
func legacyScreenshotModelOutput(out any, visionInput *bool) provider.ToolResultOutput {
	o, ok := out.(*jsjson.Object)
	if !ok || o == nil {
		s, _ := out.(string)
		return provider.ToolResultOutput{Type: "text", Value: s}
	}
	get := func(k string) any { v, _ := o.Get(k); return v }
	image, _ := get("image_base64").(string)
	if jsTruthy(get("success")) && image != "" {
		tmpl := func(k string) string { return jsTemplateField(o, k) }
		if visionInput == nil || !*visionInput {
			notice := toolImageNoticeUnconfirmed
			if visionInput != nil {
				notice = toolImageNoticeUnsupported
			}
			return provider.ToolResultOutput{
				Type:  "text",
				Value: "Screenshot captured (" + tmpl("width") + "x" + tmpl("height") + ") and saved at: " + tmpl("full_image_path") + "\n" + notice,
			}
		}
		fn, _ := get("full_image_path").(string)
		return provider.ToolResultOutput{Type: "content", Content: []provider.ToolResultContent{
			{Type: "text", Text: "Screenshot captured (" + tmpl("width") + "x" + tmpl("height") + ", resized to 1024px wide for context). Full resolution saved at: " + tmpl("full_image_path")},
			{Type: "file", Data: provider.DataFromBase64(image), MediaType: "image/jpeg", Filename: fn},
		}}
	}
	if e, ok := get("error").(string); ok && e != "" {
		return provider.ToolResultOutput{Type: "text", Value: e}
	}
	return provider.ToolResultOutput{Type: "text", Value: "Screenshot failed"}
}

// shotOutputOdd names a field of a screenshot result whose JS reading Go
// does not mirror: a truthy non-string image or error, or a caption field
// that is an object or an array (String() of it).
func shotOutputOdd(o *jsjson.Object) string {
	for _, k := range []string{"image_base64", "error"} {
		v, _ := o.Get(k)
		if _, ok := v.(string); !ok && jsTruthy(v) {
			return "with a non-string " + k
		}
	}
	for _, k := range []string{"width", "height", "title", "url", "full_image_path"} {
		v, _ := o.Get(k)
		switch v.(type) {
		case *jsjson.Object, []any:
			return "with an object " + k
		}
	}
	return ""
}
