/**
 * [INPUT]: 设置窗口测试框架、模拟麦克风和可选的本地中文语言包。
 * [OUTPUT]: 验证引擎隔离、语言选择、转写和草稿写回。
 * [POS]: 覆盖语音设置和输入框之间的桌面听写流程。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
package app

import (
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/tinyasr"
)

func TestTinyASRSettings(t *testing.T) {
	if webBuild {
		t.Skip("desktop only")
	}
	t.Setenv("ALMA_DATA_DIR", t.TempDir())
	prev := i18n.Tag()
	defer i18n.SetLanguage(prev)
	for tag, want := range map[string]string{"en": "en", "zh-CN": "zh-Hans", "zh-HK": "zh-Hant", "ja": "ja"} {
		i18n.SetLanguage(tag)
		if got := spTinyLanguage(""); got != want {
			t.Fatalf("%s: got %s", tag, got)
		}
	}
	for _, o := range spTinyLanguages {
		if _, ok := tinyasr.ForLanguage(o.value); !ok {
			t.Fatal(o.value)
		}
	}
	i18n.SetLanguage("en")
	opts := spInputOptions()
	if opts[0].value != "local" || opts[1].value != spTinyID || speechCloudProvider(spTinyID) || speechTTSProvider(spTinyID) {
		t.Fatal(opts)
	}
	sh := newSettingsHarness(t, "whisper", 1100)
	s := &sh.a.sw
	s.set("whisper.enabled", true)
	s.set("whisper.provider", spTinyID)
	s.set("whisper.language", "auto")
	s.set("whisper.model", "small")
	s.set(spTinyLanguageKey, "zh-Hant")
	sh.frames(20)
	for _, label := range []string{"On-device TinyASR", "繁體中文", "Download"} {
		if !sh.tt.HasText(label) {
			t.Fatalf("missing %q: %q", label, sh.tt.Texts())
		}
	}
	for _, label := range []string{"API key", "Active model", "Detect automatically", "Available models", "Test recognition"} {
		if sh.tt.HasText(label) {
			t.Fatalf("unexpected %q", label)
		}
	}
	voiceShot(t, sh, "tinyasr")
	sh.a.sp.tinyFiles.installed = map[string]bool{"zh.tzf.gz": true}
	sh.frames(5)
	if !sh.tt.HasText("Test recognition") || !sh.tt.HasText("Installed") {
		t.Fatal(sh.tt.Texts())
	}
	s.set(spTinyLanguageKey, "en")
	sh.frames(5)
	if sh.tt.HasText("Test recognition") {
		t.Fatal("Mandarin sample offered for English")
	}
	s.set("whisper.provider", "local")
	sh.frames(10)
	if !sh.tt.HasText("On-device Whisper") || s.str("whisper.language") != "auto" || s.str("whisper.model") != "small" {
		t.Fatal(sh.tt.Texts())
	}
}

func TestTinyASRNoModel(t *testing.T) {
	tr := &spTinyASR{ctx: t.Context(), dir: t.TempDir()}
	if err := tr.Init("zh-Hans"); err == nil || tr.cmd != nil {
		t.Fatal("missing files started a worker")
	}
	if _, err := tr.Transcribe([]byte{1}, "en"); err == nil {
		t.Fatal("short WAV accepted")
	}
}

// ALMA_TINYASR_TEST_DIR 指向包含官方运行时、VAD 和中文模型的目录。
func TestTinyASRDictation(t *testing.T) {
	dir := os.Getenv("ALMA_TINYASR_TEST_DIR")
	if dir == "" || webBuild {
		t.Skip("needs local TinyASR assets")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected speech request: %s", r.URL.Path)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	a := New()
	a.ctx = t.Context()
	a.client = api.NewClient(server.URL)
	a.settingsTree = map[string]any{"whisper": map[string]any{"provider": spTinyID, "tinyasrLanguage": "zh-Hans", "language": "auto"}}
	a.current = "thread"
	tr := &spTinyASR{ctx: a.ctx, dir: dir}
	a.sp.tiny = tr
	defer tr.Close()
	oldSrc, oldAccess := spOpenSource, spMicAccess
	defer func() { spOpenSource, spMicAccess = oldSrc, oldAccess }()
	mic := &spFakeInput{}
	spMicAccess = func() string { return "granted" }
	spOpenSource = func(push func([]float32)) (spSource, error) { mic.onFrames = push; return mic, nil }
	posted := make(chan func(), 8)
	a.post = func(fn func()) { posted <- fn }
	step := func() {
		select {
		case fn := <-posted:
			fn()
		case <-time.After(30 * time.Second):
			t.Fatal("no speech update")
		}
	}
	a.spStart(a.current)
	for a.sp.pending {
		step()
	}
	if a.sp.phase != spRecording || a.sp.cloud || a.sp.tr != tr || a.sp.whisper != nil {
		t.Fatalf("start: %s", a.sp.err)
	}
	wav := speechTestClip()[44:]
	pcm := make([]float32, len(wav)/2)
	for i := range pcm {
		pcm[i] = float32(int16(binary.LittleEndian.Uint16(wav[2*i:]))) / 32768
	}
	mic.feed(spResample(pcm, spWhisperRate, spRate))
	setPath(a.settingsTree, "whisper.provider", "deepgram")
	setPath(a.settingsTree, spTinyLanguageKey, "zh-Hant")
	a.spStop()
	for a.sp.phase != spIdle {
		step()
	}
	if got := a.draft[a.current]; !strings.Contains(got, "希望你以后能够") {
		t.Fatalf("dictation: %q (%s)", got, a.sp.err)
	} else {
		t.Log(got)
	}
	text, err := tr.Transcribe(speechTestClip(), "zh-Hant")
	if err != nil || !strings.Contains(text, "希望你以後能夠") {
		t.Fatalf("second clip: %q (%v)", text, err)
	}
	t.Log(text)
	text, err = tr.Transcribe(spWAV(make([]float32, 2*spWhisperRate), spWhisperRate), "zh-Hans")
	if err != nil || text != "" {
		t.Fatalf("silence: %q (%v)", text, err)
	}
}
