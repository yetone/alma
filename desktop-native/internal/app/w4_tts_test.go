package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func TestTtsDownloadSwipeStaysDismissed(t *testing.T) {
	a, _ := liveApp()
	tt := ui.NewTester(a.View, 1280, 820)
	tt.Frame()
	ev := api.TTSEvent{Type: "engine-progress", Engine: "cosyvoice2", Phase: "download", Downloaded: 1, Total: 4}
	a.w4TtsHandle(ev)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	r, ok := tt.Find("25%")
	if !ok {
		t.Fatalf("missing download progress: %v", tt.Texts())
	}
	x, y := r.X+r.W/2, r.Y+r.H/2
	tt.Press(x, y)
	tt.Frame()
	for i := 1; i <= 6; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.Move(x, y-float32(i)*10)
		tt.Frame()
	}
	tt.Release(x, y-60)
	tt.Frame()
	if len(a.toasts) != 1 || a.toasts[0].removed.IsZero() {
		t.Fatal("swipe did not dismiss download progress")
	}
	ev.Downloaded++
	a.w4TtsHandle(ev) // while the toast is sliding out
	tt.Advance(toastUnmount + time.Millisecond)
	tt.Frame()
	ev.Downloaded++
	a.w4TtsHandle(ev) // after unmount
	if len(a.toasts) != 0 {
		t.Fatal("a progress update brought the dismissed toast back")
	}
	a.w4TtsHandle(api.TTSEvent{Type: "engine-ready", Engine: ev.Engine})
	if len(a.toasts) != 1 || a.toasts[0].kind != toastSuccess || a.toasts[0].w4Body != nil {
		t.Fatal("completion should still notify once")
	}
}

func TestTtsDownloadDismissalIsPerDownload(t *testing.T) {
	a := &App{}
	model := api.TTSEvent{Type: "download-progress", Lang: "zh", Total: 4, Downloaded: 1}
	a.w4TtsHandle(model)
	a.toasts[0].removed = time.Now()
	a.toasts = nil // unmounted
	a.w4TtsHandle(api.TTSEvent{Type: "engine-progress", Engine: "cosyvoice3"})
	a.w4TtsHandle(model)
	if len(a.toasts) != 1 || a.toasts[0].c2Key != "tts-engine-cosyvoice3" {
		t.Fatal("only the other download should show progress")
	}
	a.w4TtsHandle(api.TTSEvent{Type: "model-error", Lang: model.Lang, Message: "disk full"})
	if len(a.toasts) != 2 || a.toasts[0].kind != toastError || a.toasts[0].desc != "disk full" {
		t.Fatal("download failure should still notify")
	}
	a.w4TtsHandle(model)
	if a.toasts[0].w4Body == nil {
		t.Fatal("retry should show progress")
	}
	a.w4TtsHandle(api.TTSEvent{Type: "model-cancelled", Lang: model.Lang})
	a.w4TtsHandle(model)
	if !a.toasts[0].removed.IsZero() || a.toasts[0].w4Body == nil {
		t.Fatal("a new download after cancellation should show progress")
	}
}
