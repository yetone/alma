package chromerelay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func (f *fixture) guide(t *testing.T, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/chrome-relay/guide", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	if err := f.hub.guide(rec, req, []byte(body), false); err != nil {
		t.Fatal(err)
	}
	return rec.Code, strings.TrimSpace(rec.Body.String())
}

// A phone's guide presses its buttons on this computer: the desktop app
// takes them, and the status says whether it is there to.
func TestGuideGoesToTheDesktop(t *testing.T) {
	here := false
	var asked []string
	f := newFixture(t, Config{
		DesktopHere: func() bool { return here },
		Desktop: func(_ context.Context, b *jsonx.Object) (int, any) {
			asked = append(asked, jsonx.MarshalString(b))
			o := jsonx.NewObject()
			o.Set("success", true)
			return 200, o
		},
	})
	if a := f.about(); strings.Contains(a, "desktop") {
		t.Errorf("no app here, yet the status says %s", a)
	}
	if code, b := f.guide(t, `{"action":"extensions"}`); code != 503 || !strings.Contains(b, `"code":"desktop_unavailable"`) {
		t.Errorf("no app here: %d %s", code, b)
	}
	here = true
	if a := f.about(); !strings.Contains(a, `"desktop":true`) {
		t.Errorf("the app is here, the status says %s", a)
	}
	if code, b := f.guide(t, `{"action":"extensions","browser":"edge","path":"/etc"}`); code != 200 || b != `{"success":true}` {
		t.Errorf("extensions: %d %s", code, b)
	}
	if code, b := f.guide(t, `{"action":"store","browser":"edge"}`); code != 200 || b != `{"success":true}` {
		t.Errorf("store: %d %s", code, b)
	}
	for _, bad := range []string{`{}`, `{"action":"rm"}`, `{"action":3}`} {
		if code, b := f.guide(t, bad); code != 400 {
			t.Errorf("%s: %d %s", bad, code, b)
		}
	}
	if len(asked) != 2 || asked[0] != `{"action":"extensions","browser":"edge"}` || asked[1] != `{"action":"store","browser":"edge"}` {
		t.Errorf("the app was asked %q", asked)
	}
	// A server with no socket for the app (its group off) has no such help.
	if a := newFixture(t, Config{}).about(); strings.Contains(a, "desktop") {
		t.Errorf("no socket: %s", a)
	}
}
