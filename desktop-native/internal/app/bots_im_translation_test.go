package app

import (
	"slices"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func TestBotIMLiveTranslation(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)
	a.client = api.NewClient("http://localhost")
	settings := map[string]any{"mode": ltOriginal, "target": "zh-Hans", "emphasis": ltTranslation}
	a.settingsTree = map[string]any{"liveTranslation": settings}
	const plain = "The report is ready to read."
	const heading = "Here are the next steps"
	const markdown = "## " + heading
	const user = "Please give me the latest news."
	ts := a.state("th")
	ts.data = &api.ThreadWithMessages{Thread: api.Thread{ID: ts.id}, Messages: []api.Message{
		botIMMsgAt(t, "u", "user", time.Now(), map[string]any{"type": "text", "text": user}),
		botIMMsgAt(t, "b", "assistant", time.Now(), map[string]any{"type": "text", "text": plain}),
		botIMMsgAt(t, "md", "assistant", time.Now(), map[string]any{"type": "text", "text": markdown}),
	}}
	tt := botIMTester(t, a, ts, false, false, 640)
	st := a.lt()
	draw := func(mode string) {
		settings["mode"] = mode
		a.ltFrame()
		st.armed = true // inspect the queue without sending a request
		botIMPump(tt)
	}
	draw(ltOriginal) // warm the Markdown cache with translation off
	if len(st.queue) != 0 || !tt.HasText(plain) || !tt.HasText(heading) {
		t.Fatalf("original: queue %q, texts %q", st.queue, tt.Texts())
	}
	draw(ltBilingual)
	if len(st.queue) != 2 || !slices.Contains(st.queue, plain) || !slices.Contains(st.queue, markdown) {
		t.Fatalf("want only the two bot replies queued, got %q", st.queue)
	}
	st.queue = nil
	clear(st.pending)
	st.got[plain], st.got[markdown] = "报告已完成。", "## 后续步骤"
	draw(ltBilingual)
	if !tt.HasText(plain) || !tt.HasText(heading) || !tt.HasText(st.got[plain]) || !tt.HasText("后续步骤") {
		t.Fatalf("bilingual: %q", tt.Texts())
	}
	draw(ltTranslation)
	if tt.HasText(plain) || tt.HasText(heading) || !tt.HasText(st.got[plain]) || !tt.HasText("后续步骤") || !tt.HasText(user) {
		t.Fatalf("translation only: %q", tt.Texts())
	}
	settings["source"] = "zh-Hans"
	draw(ltBilingual)
	if len(st.queue) != 0 || !tt.HasText(plain) || !tt.HasText(heading) {
		t.Fatalf("same language: queue %q, texts %q", st.queue, tt.Texts())
	}
}
