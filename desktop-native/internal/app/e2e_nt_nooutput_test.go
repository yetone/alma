//go:build e2e

package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// TestE2ENtNoOutput: a herdr · alma run whose reply is "(no output)"
// finishes, then one with real words: only the second raises the card
// (a "herdr · alma — (no output)" macOS notification popped up before).
func TestE2ENtNoOutput(t *testing.T) {
	t.Setenv("ALMA_NATIVE_NOTIFICATIONS", "0") // inspect the in-app card on Linux too
	qwNtE2EReset(t)
	maxVis := qwNtMaxVisible
	qwNtMaxVisible = 1
	t.Cleanup(func() { qwNtMaxVisible = maxVis })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"t1","title":"herdr · alma","messages":[
			{"id":"silent","message":{"id":"silent","role":"assistant","parts":[{"type":"step-start"},{"type":"text","text":"(no output)"}]}},
			{"id":"zh","message":{"id":"zh","role":"assistant","parts":[{"type":"text","text":"（无输出）"}]}},
			{"id":"real","message":{"id":"real","role":"assistant","parts":[{"type":"text","text":"Claude finished: the release notes are in CHANGELOG.md."}]}}
		]}`))
	}))
	defer srv.Close()
	p := &pump{ch: make(chan func(), 64)}
	a := New()
	a.post = p.post
	a.client = api.NewClient(srv.URL)
	tt := ui.NewTester(qwNtE2EBackdrop(a), qwNtPanelW, qwNtPanelH)
	tt.SetScale(2)
	tt.Move(2, 300)

	for _, id := range []string{"silent", "zh"} {
		a.qwNtReplyNotification("t1", id, "")
		a.qwNtReplyNotification("t1", "real", "(no output)") // its overview is the sentinel
	}
	quiet := time.Now().Add(1500 * time.Millisecond)
	p.until(t, "quiet", 3*time.Second, tt, func() bool { return time.Now().After(quiet) })
	if qwNtTop() != nil {
		t.Fatalf("a (no output) reply notified: %+v", qwNtTop().n)
	}
	tt.Frame()
	shot(t, tt, "nt-nooutput-none")

	defer i18n.SetLanguage(i18n.Tag())
	i18n.SetLanguage("zh")
	a.qwNtReplyNotification("t1", "real", "")
	p.until(t, "notification", 5*time.Second, tt, func() bool { return qwNtTop() != nil })
	if it := qwNtTop(); it != nil {
		it.life, it.left = 0, 0
	}
	tt.Frame()
	tt.Advance(60 * time.Millisecond)
	tt.Advance(600 * time.Millisecond)
	if n := qwNtTop().n; n.Title != "herdr · alma" || n.Message != "Claude finished: the release notes are in CHANGELOG.md." {
		t.Fatalf("real reply notification = %+v", n)
	}
	if cta := qwNtTop().n.CTA; cta != "打开对话" {
		t.Fatalf("reply action = %q", cta)
	}
	shot(t, tt, "nt-nooutput-real")
}
