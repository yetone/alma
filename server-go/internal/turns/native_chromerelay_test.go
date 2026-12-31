package turns

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

var errFakeHung = errors.New("hung")

type fakeChromeRelay struct {
	out  string
	err  error
	got  []string
	hung bool
}

func (f *fakeChromeRelay) RunTool(_ context.Context, name string, input []byte) ([]byte, error) {
	f.got = append(f.got, name+" "+string(input))
	if f.hung {
		return nil, errFakeHung
	}
	return []byte(f.out), f.err
}

func (f *fakeChromeRelay) Hung(err error) bool { return errors.Is(err, errFakeHung) }

func TestChromeRelayRun(t *testing.T) {
	in, _ := jsjson.Decode([]byte(`{"tabId":1,"direction":"up","amount":500}`))
	h := &fakeChromeRelay{out: `{"success":true}`}
	v, err := chromeRelayRun(context.Background(), h, "ChromeRelayScroll", in.(*jsjson.Object))
	if err != nil || jsjson.MarshalString(v) != `{"success":true}` {
		t.Fatalf("got %s %v", jsjson.MarshalString(v), err)
	}
	if strings.Join(h.got, "\n") != `ChromeRelayScroll {"tabId":1,"direction":"up","amount":500}` {
		t.Fatalf("host got %q", h.got)
	}
	// The hub's throw is the tool's.
	h = &fakeChromeRelay{err: errors.New("Chrome extension is not connected")}
	_, err = chromeRelayRun(context.Background(), h, "ChromeRelayBack", in.(*jsjson.Object))
	var ne *nativeToolError
	if !errors.As(err, &ne) || ne.Msg != "Chrome extension is not connected" {
		t.Fatalf("err %v", err)
	}
	// A request that never settles waits for the call's timeout.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = chromeRelayRun(ctx, &fakeChromeRelay{hung: true}, "ChromeRelayListTabs", jsjson.NewObject())
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) < 30*time.Millisecond {
		t.Fatalf("err %v after %v", err, time.Since(start))
	}
}

func TestChromeRelayGate(t *testing.T) {
	tr := &turn{r: &Runner{}, p: &nodebridge.TurnPrepareResponse{}}
	if tr.chromeRelayHost() != nil {
		t.Fatal("no hub: Node runs them")
	}
	tr.r.ChromeRelay = func() ChromeRelayHost { return &fakeChromeRelay{} }
	if tr.chromeRelayHost() == nil {
		t.Fatal("hub: Go runs them")
	}
	for _, k := range []string{"ChromeRelayListTabs", "ChromeRelayScreenshot", "ChromeRelayForward"} {
		if !chromeRelayKind(k) || nativeNeedsRoot(k) {
			t.Errorf("%s: a ChromeRelay kind needing no root", k)
		}
	}
	if chromeRelayKind("ChromeRelayDetach") {
		t.Error("ChromeRelayDetach is not a tool")
	}
}

// chromeRelayScreenshotTool's toModelOutput (chromeRelay.ts).
func TestChromeRelayScreenshotModelOutput(t *testing.T) {
	obj := func(s string) any {
		v, err := jsjson.Decode([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	wire := func(mo provider.ToolResultOutput) string {
		if mo.Type != "content" {
			return mo.Type + ":" + mo.Value.(string)
		}
		var parts []string
		for _, c := range mo.Content {
			fn := ""
			if c.Filename != "" {
				fn = "#" + c.Filename
			}
			parts = append(parts, c.Type+":"+c.Text+c.Data.Data+"|"+c.MediaType+fn)
		}
		return "content:" + strings.Join(parts, ",")
	}
	yes, no := true, false
	for _, c := range []struct {
		name   string
		out    any
		vision *bool
		want   string
	}{
		{"the image", obj(`{"success":true,"image_base64":"/9j/4A","full_image_path":"/tmp/f.jpg","width":2048,"height":1000.5,"url":"u","title":"T"}`), &yes,
			"content:text:Chrome tab screenshot (2048x1000.5, resized to 1024px wide for context) - T (u). Full resolution saved at: /tmp/f.jpg|,file:/9j/4A|image/jpeg#/tmp/f.jpg"},
		{"withheld when vision false", obj(`{"success":true,"image_base64":"/9j/4A","full_image_path":"/tmp/f.jpg","width":2048,"height":1000.5,"url":"u","title":"T"}`), &no,
			"text:Chrome tab screenshot (2048x1000.5) - T (u). Full resolution saved at: /tmp/f.jpg\n" + toolImageNoticeUnsupported},
		{"withheld when vision unknown", obj(`{"success":true,"image_base64":"/9j/4A","full_image_path":"/tmp/f.jpg","width":2048,"height":1000.5,"url":"u","title":"T"}`), nil,
			"text:Chrome tab screenshot (2048x1000.5) - T (u). Full resolution saved at: /tmp/f.jpg\n" + toolImageNoticeUnconfirmed},
		{"missing fields", obj(`{"success":1,"image_base64":"x","title":null}`), &yes,
			"content:text:Chrome tab screenshot (undefinedxundefined, resized to 1024px wide for context) - null (undefined). Full resolution saved at: undefined|,file:x|image/jpeg"},
		{"failure", obj(`{"success":false,"error":"Tab gone"}`), &yes, "text:Tab gone"},
		{"no image", obj(`{"success":true,"image_base64":""}`), &yes, "text:Screenshot failed"},
		{"the vision gate's reason", "Image inspection is unavailable", &no, "text:Image inspection is unavailable"},
	} {
		if got := wire(chromeRelayScreenshotModelOutput(c.out, c.vision)); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}
