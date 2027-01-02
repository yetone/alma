package app

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/i18n"
)

type qaFakeFiles struct {
	mu      sync.Mutex
	have    []string
	hold    chan struct{}
	deleted string
	err     error
}

func (f *qaFakeFiles) Downloaded() ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.have), f.err
}

func (f *qaFakeFiles) Download(m string, progress func(done, total float64)) error {
	progress(1, 4)
	<-f.hold
	return nil
}

func (f *qaFakeFiles) Delete(m string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = m
	return nil
}

func qaSettingsRig(t *testing.T, supported bool, have ...string) (*settingsHarness, *qaFakeFiles) {
	f := &qaFakeFiles{have: have, hold: make(chan struct{})}
	oldF, oldS, oldE := qaNewFiles, qaSupported, qaNewEngine
	qaNewFiles = func(context.Context) qaFiles { return f }
	qaNewEngine = func(context.Context) qaEngine { return &qaFakeEngine{} }
	qaSupported = func() bool { return supported }
	t.Cleanup(func() { qaNewFiles, qaSupported, qaNewEngine = oldF, oldS, oldE; delete(sAdvOpen, "whisper-models") })
	sh := newSettingsHarnessWith(t, "whisper", 1400, nil)
	sh.a.sw.set("whisper.enabled", true)
	sh.a.sw.set("whisper.provider", qaProvider)
	sh.frames(30)
	return sh, f
}

func (sh *settingsHarness) waitText(t *testing.T, want string) {
	t.Helper()
	for i := 0; i < 300 && !sh.tt.HasText(want); i++ {
		sh.frames(1)
	}
	if !sh.tt.HasText(want) {
		t.Fatalf("no %q: %q", want, sh.tt.Texts())
	}
}

func TestQaSettings(t *testing.T) {
	sh, f := qaSettingsRig(t, true)
	s := &sh.a.sw
	// No model yet: the list is open, and the first one downloaded is used.
	sh.waitText(t, "Qwen3-ASR 0.6B")
	voiceShot(t, sh, "quickasr-empty")
	sh.a.qaDownload("qwen3-asr-0.6b")
	sh.waitText(t, "25%")
	voiceShot(t, sh, "quickasr-downloading")
	close(f.hold)
	for i := 0; i < 300 && len(sh.a.qaDownloaded()) == 0; i++ {
		sh.frames(1)
	}
	sh.frames(5)
	if got := s.str(qaModelPath); got != "qwen3-asr-0.6b" {
		t.Errorf("the model downloaded is not picked: %q", got)
	}
	sh.waitText(t, "2 s")
	voiceShot(t, sh, "quickasr-ready")
	s.set(qaChunkPath, float64(qaChunkOff))
	sh.waitText(t, "When I stop")
	voiceShot(t, sh, "quickasr-not-live")
	sh.click(t, "Test")
	sh.waitText(t, "“whole text”")
	sh.a.qaDelete("qwen3-asr-0.6b")
	for i := 0; i < 300 && len(sh.a.qaDownloaded()) > 0; i++ {
		sh.frames(1)
	}
	if f.deleted != "qwen3-asr-0.6b" || len(sh.a.qaDownloaded()) > 0 {
		t.Errorf("deleted %q, left %v", f.deleted, sh.a.qaDownloaded())
	}
	if got := s.str("whisper.model"); got != "" && got != "base" {
		t.Errorf("Whisper's model changed: %q", got) // bots still use it
	}
}

func TestQaRecommended(t *testing.T) {
	const nano, qwen = "cohere-transcribe-2-nano", "qwen3-asr-0.6b"
	for tag, want := range map[string]string{
		"": nano, "en": nano, "en-US": nano, "ja": nano, "ko": nano, "vi": nano,
		"zh": qwen, "zh-CN": qwen, "zh_TW": qwen, "ru": qwen, "tr": qwen,
	} {
		if got := qaRecommended(tag); got != want {
			t.Errorf("%q: %s, want %s", tag, got, want)
		}
	}
	prev := i18n.Tag()
	defer i18n.SetLanguage(prev)
	i18n.SetLanguage("zh")
	l := qaModelList()
	if len(l) != len(qaModels) || l[0].id != qwen || qaModels[0].id != nano {
		t.Errorf("in Chinese: %+v", l)
	}
	if qaModelID("") != qwen || qaModelID(nano) != nano {
		t.Error("a model picked must stay whatever the UI language")
	}
}

// A setting synced from a computer that runs quickasr means Whisper here.
func TestQaSettingsUnsupported(t *testing.T) {
	sh, _ := qaSettingsRig(t, false)
	if sh.a.qaOn() || !sh.tt.HasText("On-device Whisper") || sh.tt.HasText("Latency vs performance") {
		t.Errorf("quickasr is offered where it does not run: %q", sh.tt.Texts())
	}
}

func TestQaSettingsNoHelper(t *testing.T) {
	sh, f := qaSettingsRig(t, true)
	f.err = errors.New("quickasr not available")
	sh.a.qaRefresh()
	sh.waitText(t, "quickasr not available")
}
