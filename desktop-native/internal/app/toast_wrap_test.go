package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func TestToastWrapsLongUnbrokenTextWithinBounds(t *testing.T) {
	const (
		winWidth  = 1280
		winHeight = 820
	)
	sha := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	errDesc := "download vits-melo-tts-zh_en: sha256 mismatch for tts/vits-melo-tts-zh_en.tar.bz2: expected " + sha + ", got " + sha + " (not retrying)"

	advance := func(tester *ui.Tester) {
		for step := 0; step < 60; step++ {
			tester.Advance(16 * time.Millisecond)
			tester.Frame()
		}
	}

	assertInside := func(t *testing.T, label string, rect ui.Rect, toastLeft, toastRight float32) {
		t.Helper()
		const slack = 1.0
		if rect.X < toastLeft-slack || rect.X+rect.W > toastRight+slack {
			t.Errorf("%s overflows toast [%.1f, %.1f]: rect=(x=%.1f w=%.1f right=%.1f)",
				label, toastLeft, toastRight, rect.X, rect.W, rect.X+rect.W)
		}
	}

	t.Run("error toast with long hash description", func(t *testing.T) {
		application := New()
		defer application.Close()
		tester := ui.NewTester(application.View, winWidth, winHeight)

		title := "Chinese voice download failed"
		application.pushToast(toastError, title, errDesc)
		advance(tester)

		toastLeft := float32(winWidth)/2 - float32(toastWidth)/2
		toastRight := toastLeft + float32(toastWidth)

		descRect, ok := tester.Find(errDesc)
		if !ok {
			t.Fatalf("description not found in %q", tester.Texts())
		}
		assertInside(t, "description", descRect, toastLeft, toastRight)
		if descRect.H <= toastDescLH*1.5 {
			t.Errorf("expected wrapped multiline description, got height %.1f", descRect.H)
		}

		btnRect, ok := tester.Find("Copy error")
		if !ok {
			t.Fatalf("Copy error button not found in %q", tester.Texts())
		}
		assertInside(t, "Copy error button", btnRect, toastLeft, toastRight)

		if gotH := application.toasts[0].h; descRect.Y+descRect.H > float32(toastOffset)+gotH+1 {
			t.Errorf("description bottom %.1f exceeds toast bottom %.1f", descRect.Y+descRect.H, float32(toastOffset)+gotH)
		}
		if err := tester.Click("Copy error"); err != nil {
			t.Fatalf("clicking Copy error failed: %v", err)
		}
		tester.Frame()
		if got := tester.Clipboard(); got != title+"\n"+errDesc {
			t.Fatalf("clipboard = %q, want %q", got, title+"\n"+errDesc)
		}
	})

	t.Run("tts model-error toast keeps 320px width bounds", func(t *testing.T) {
		application := New()
		defer application.Close()
		tester := ui.NewTester(application.View, winWidth, winHeight)

		application.w4TtsHandle(api.TTSEvent{Type: "download-progress", Lang: "zh", Downloaded: 1024, Total: 2048})
		advance(tester)
		application.w4TtsHandle(api.TTSEvent{Type: "model-error", Lang: "zh", Message: errDesc})
		advance(tester)

		toastLeft := float32(winWidth)/2 - float32(toastWidth)/2
		toastRight := toastLeft + float32(z2TtsToastWidth)

		descRect, ok := tester.Find(errDesc)
		if !ok {
			t.Fatalf("tts error description not found in %q", tester.Texts())
		}
		assertInside(t, "tts description", descRect, toastLeft, toastRight)

		btnRect, ok := tester.Find("Copy error")
		if !ok {
			t.Fatalf("tts Copy error button not found in %q", tester.Texts())
		}
		assertInside(t, "tts Copy error button", btnRect, toastLeft, toastRight)
	})

	t.Run("error toast with long unbroken title", func(t *testing.T) {
		application := New()
		defer application.Close()
		tester := ui.NewTester(application.View, winWidth, winHeight)

		longTitle := "sha256:" + sha + sha
		application.showError(longTitle)
		advance(tester)

		toastLeft := float32(winWidth)/2 - float32(toastWidth)/2
		toastRight := toastLeft + float32(toastWidth)

		titleRect, ok := tester.Find(longTitle)
		if !ok {
			t.Fatalf("title not found in %q", tester.Texts())
		}
		assertInside(t, "title", titleRect, toastLeft, toastRight)

		btnRect, ok := tester.Find("Copy error")
		if !ok {
			t.Fatalf("Copy error button not found in %q", tester.Texts())
		}
		assertInside(t, "Copy error button", btnRect, toastLeft, toastRight)
	})

	t.Run("action toast wraps long unbroken title and description", func(t *testing.T) {
		application := New()
		defer application.Close()
		tester := ui.NewTester(application.View, winWidth, winHeight)

		longTitle := "hash:" + sha
		longDesc := "digest:" + sha
		item := application.pushToast(toastError, longTitle, longDesc)
		item.action = "Retry"
		advance(tester)

		toastLeft := float32(winWidth)/2 - float32(toastWidth)/2
		toastRight := toastLeft + float32(toastWidth)

		titleRect, ok := tester.Find(longTitle)
		if !ok {
			t.Fatalf("action title not found in %q", tester.Texts())
		}
		assertInside(t, "action title", titleRect, toastLeft, toastRight)

		descRect, ok := tester.Find(longDesc)
		if !ok {
			t.Fatalf("action description not found in %q", tester.Texts())
		}
		assertInside(t, "action description", descRect, toastLeft, toastRight)

		btnRect, ok := tester.Find("Retry")
		if !ok {
			t.Fatalf("Retry button not found in %q", tester.Texts())
		}
		assertInside(t, "Retry button", btnRect, toastLeft, toastRight)
	})
}
