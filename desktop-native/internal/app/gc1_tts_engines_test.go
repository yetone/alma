package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func TestGc1EngineChoices(t *testing.T) {
	engines := []api.TTSEngineInfo{
		{ID: "cosyvoice2", Installable: true},
		{ID: "cosyvoice3", Installable: true, Installed: true},
		{ID: "qwen3"}, // legacy, not installed: hidden
	}
	if got := strings.Join(gc1EngineChoices("cosyvoice2", engines), ","); got != "cosyvoice2,cosyvoice3,sherpa" {
		t.Fatalf("choices %s", got)
	}
	// The chosen engine stays listed even when it can't be installed.
	if got := strings.Join(gc1EngineChoices("qwen3", engines), ","); got != "cosyvoice2,cosyvoice3,qwen3,sherpa" {
		t.Fatalf("choices %s", got)
	}
	engines[2].Installed = true
	if got := strings.Join(gc1EngineChoices("sherpa", engines), ","); got != "cosyvoice2,cosyvoice3,qwen3,sherpa" {
		t.Fatalf("choices %s", got)
	}
}

func TestGc1EngineLabel(t *testing.T) {
	for id, want := range map[string]string{"cosyvoice2": "CosyVoice 2", "cosyvoice3": "CosyVoice 3", "qwen3": "Qwen3-TTS", "other": "other"} {
		if got := gc1EngineLabel(id); got != want {
			t.Fatalf("%s: %q", id, got)
		}
	}
	if gc1EngineLabel("sherpa") == "" || gc1EngineLabel("sherpa") == "sherpa" {
		t.Fatalf("sherpa label %q", gc1EngineLabel("sherpa"))
	}
}

func TestGc1InstallPercent(t *testing.T) {
	cases := []struct {
		in   *api.TTSEngineInstall
		want int
	}{
		{nil, 0},
		{&api.TTSEngineInstall{Phase: "runtime"}, 0},
		{&api.TTSEngineInstall{Phase: "download", Downloaded: 5}, 0},
		{&api.TTSEngineInstall{Phase: "download", Downloaded: 1, Total: 3}, 33},
		{&api.TTSEngineInstall{Phase: "download", Downloaded: 12, Total: 10}, 100},
	}
	for _, c := range cases {
		if got := gc1InstallPercent(c.in); got != c.want {
			t.Fatalf("%+v: %d want %d", c.in, got, c.want)
		}
	}
	if got := gc1FormatGB(2.5 * 1024 * 1024 * 1024); got != "2.5 GB" {
		t.Fatalf("gb %q", got)
	}
}

func TestGc1TtsEngineToast(t *testing.T) {
	a := &App{}
	a.gc1TtsEngineToast(api.TTSEvent{Type: "engine-progress", Engine: "cosyvoice3", Phase: "download", Downloaded: 1 << 30, Total: 4 << 30})
	if len(a.toasts) != 1 || a.toasts[0].c2Key != "tts-engine-cosyvoice3" || a.toasts[0].w4Body == nil {
		t.Fatalf("progress toast %+v", a.toasts)
	}
	if d := a.toasts[0].w4Body; d.percent != 25 || d.label != "CosyVoice 3" || d.loading {
		t.Fatalf("progress body %+v", d)
	}
	a.gc1TtsEngineToast(api.TTSEvent{Type: "engine-progress", Engine: "cosyvoice3", Phase: "runtime"})
	if len(a.toasts) != 1 || a.toasts[0].w4Body.percent != 0 {
		t.Fatalf("runtime toast %+v", a.toasts[0].w4Body)
	}
	a.gc1TtsEngineToast(api.TTSEvent{Type: "engine-error", Engine: "cosyvoice3", Message: "disk full"})
	if it := a.toasts[0]; len(a.toasts) != 1 || it.kind != toastError || it.desc != "disk full" || it.w4Body != nil {
		t.Fatalf("error toast %+v", it)
	}
	a.gc1TtsEngineToast(api.TTSEvent{Type: "engine-ready", Engine: "cosyvoice2"})
	byKey := func(k string) *toastItem {
		for _, it := range a.toasts {
			if it.c2Key == k {
				return it
			}
		}
		t.Fatalf("no toast %s", k)
		return nil
	}
	if len(a.toasts) != 2 || byKey("tts-engine-cosyvoice2").kind != toastSuccess {
		t.Fatalf("ready toast %+v", a.toasts)
	}
	a.gc1TtsEngineToast(api.TTSEvent{Type: "engine-cancelled", Engine: "cosyvoice3"})
	if byKey("tts-engine-cosyvoice3").removed.IsZero() || !byKey("tts-engine-cosyvoice2").removed.IsZero() {
		t.Fatal("cancel dismissed the wrong toast")
	}
}

func TestGc1TtsSet(t *testing.T) {
	s := &settingsWindow{}
	s.begin(map[string]any{"tts": map[string]any{"voiceId": "v1", "cosyvoice": map[string]any{"refAudioPath": "/a.wav", "refText": "hi"}}})
	gc1TtsSet(s, map[string]any{"engine": "cosyvoice3"})
	if s.get("tts.engine") != "cosyvoice3" || s.get("tts.voiceId") != "v1" || s.get("tts.provider") != "elevenlabs" {
		t.Fatalf("tts = %#v", s.get("tts"))
	}
	// cosyvoice: nil clears the key as null, which the server's deep merge
	// takes (leaving it out would keep the saved reference voice).
	gc1TtsSet(s, map[string]any{"cosyvoice": nil})
	want := map[string]any{"provider": "elevenlabs", "apiKey": "", "voiceId": "v1", "engine": "cosyvoice3", "cosyvoice": nil}
	if got := s.get("tts"); !reflect.DeepEqual(got, want) {
		t.Fatalf("tts = %#v", got)
	}
}

// TestGc1TtsEngineToastSettingsFocused: clicking Download on the Read Aloud
// page leaves the Settings window focused, so the engine-progress event's
// a.update callback routed the keyed toast's push to the Settings stack
// while c2PushKeyedToast read a.toasts[0] of the (empty) main stack: index
// out of range on the UI thread, and the app quit. These are
// TtsDownloadNotifications' toasts, which origin mounts in the main window
// only.
func TestGc1TtsEngineToastSettingsFocused(t *testing.T) {
	reset := func() { w7SwToasts = w7SwToastStack{}; w7SwFocusedHook = nil }
	reset()
	t.Cleanup(reset)
	w7SwFocusedHook = func() bool { return true }
	a := &App{settingsOpen: true}
	for _, ev := range []api.TTSEvent{
		{Type: "engine-progress", Engine: "cosyvoice2", Phase: "runtime", Total: 1 << 30},
		{Type: "engine-progress", Engine: "cosyvoice2", Phase: "download", Downloaded: 1 << 29, Total: 1 << 30},
		{Type: "engine-progress", Engine: "cosyvoice2", Phase: "download", Downloaded: 3 << 28, Total: 1 << 30},
	} {
		a.w4TtsHandle(ev)
	}
	if len(a.toasts) != 1 || a.toasts[0].c2Key != "tts-engine-cosyvoice2" || a.toasts[0].w4Body == nil || a.toasts[0].w4Body.percent != 75 {
		t.Fatalf("main toasts %+v", a.toasts)
	}
	if len(w7SwToasts.toasts) != 0 {
		t.Fatalf("engine toast went to Settings: %+v", w7SwToasts.toasts)
	}
	a.w4TtsHandle(api.TTSEvent{Type: "engine-error", Engine: "cosyvoice2", Message: "uv exited 2"})
	if it := a.toasts[0]; len(a.toasts) != 1 || it.kind != toastError || it.desc != "uv exited 2" || it.w4Body != nil {
		t.Fatalf("error toast %+v", a.toasts)
	}
	// The voice-model toasts (download-progress) go the same way.
	a.w4TtsHandle(api.TTSEvent{Type: "download-progress", Lang: "zh", Downloaded: 1, Total: 2})
	if len(a.toasts) != 2 || len(w7SwToasts.toasts) != 0 {
		t.Fatalf("model toast: main %d settings %d", len(a.toasts), len(w7SwToasts.toasts))
	}
}

// TestC2PushKeyedToastSettings: a keyed toast that routes to Settings is
// found and updated in the Settings stack; the main stack is untouched.
func TestC2PushKeyedToastSettings(t *testing.T) {
	reset := func() { w7SwToasts = w7SwToastStack{}; w7SwFocusedHook = nil }
	reset()
	t.Cleanup(reset)
	w7SwFocusedHook = func() bool { return true }
	a := &App{settingsOpen: true}
	a.c2PushKeyedToast("k", toastPlain, "one", "")
	it := a.c2PushKeyedToast("k", toastError, "two", "")
	if len(a.toasts) != 0 || len(w7SwToasts.toasts) != 1 || w7SwToasts.toasts[0] != it || it.title != "two" || it.kind != toastError {
		t.Fatalf("main %+v settings %+v", a.toasts, w7SwToasts.toasts)
	}
	// With a toast already in the main stack, the Settings push must not
	// relabel that one.
	a.toasts = []*toastItem{{id: 99, title: "other"}}
	a.c2PushKeyedToast("k2", toastPlain, "three", "")
	if a.toasts[0].c2Key != "" || a.toasts[0].title != "other" || len(w7SwToasts.toasts) != 2 || w7SwToasts.toasts[0].c2Key != "k2" {
		t.Fatalf("main %+v settings %d", a.toasts[0], len(w7SwToasts.toasts))
	}
}

// A failed engine install shows under its row in Settings (its toast is
// the main window's): an engine-error sets it, progress or ready clears it.
func TestGc1TtsSettingsEngineError(t *testing.T) {
	a := &App{}
	st := a.gc1Tts()
	a.gc1TtsSettingsEvent(api.TTSEvent{Type: "engine-error", Engine: "cosyvoice2", Message: "uv exited 2"})
	if got := st.errs["cosyvoice2"]; got != "uv exited 2" {
		t.Fatalf("error = %q", got)
	}
	a.gc1TtsSettingsEvent(api.TTSEvent{Type: "engine-error", Engine: "kokoro"})
	if st.errs["kokoro"] == "" {
		t.Fatal("an engine-error without a message shows nothing")
	}
	a.gc1TtsSettingsEvent(api.TTSEvent{Type: "engine-progress", Engine: "cosyvoice2", Phase: "runtime"})
	if _, ok := st.errs["cosyvoice2"]; ok {
		t.Fatal("progress kept the old error")
	}
	a.gc1TtsSettingsEvent(api.TTSEvent{Type: "engine-ready", Engine: "kokoro"})
	if len(st.errs) != 0 {
		t.Fatalf("errs = %v", st.errs)
	}
}

// TestGc1EnginePickShowsAtOnce: the engine list comes from the server, and
// the settings write only goes out at the end of the frame. Reading the
// list back before it landed answered with the engine just replaced, so a
// pick looked ignored and the next one showed the previous pick. The row
// draws the engine picked until the server reports it, and the list is
// read again once the save is through.
func TestGc1EnginePickShowsAtOnce(t *testing.T) {
	a := &App{}
	s := &a.sw
	s.begin(map[string]any{"tts": map[string]any{"provider": "elevenlabs", "engine": "cosyvoice3"}})
	st := a.gc1Tts()
	e := &api.TTSEngines{Supported: true, Engine: "cosyvoice3", Engines: []api.TTSEngineInfo{
		{ID: "cosyvoice2", Installable: true, Installed: true},
		{ID: "cosyvoice3", Installable: true, Installed: true},
	}}
	st.engines = e

	// Nothing picked: the server's engine.
	if got := gc1EngineNow(s, st, e); got != "cosyvoice3" {
		t.Fatalf("engine %q", got)
	}
	// The user picks "Standard": it shows at once, before any refetch, and
	// its row keeps showing it while the list still says the old engine.
	st.pending = "sherpa"
	gc1TtsSet(s, map[string]any{"engine": "sherpa"})
	if got := gc1EngineNow(s, st, e); got != "sherpa" {
		t.Fatalf("after the pick the row still shows %q", got)
	}
	if got := gc1EngineChoices(gc1EngineNow(s, st, e), e.Engines); len(got) != 3 || got[2] != "sherpa" {
		t.Fatalf("choices %v", got)
	}
	// The after-save hook is registered once, however many picks.
	a.gc1TtsAfterSave()
	a.gc1TtsAfterSave()
	if n := len(s.afterSave); n != 1 {
		t.Fatalf("%d after-save hooks, want 1", n)
	}
	// The server reports the engine picked: the pick is the truth now.
	e.Engine = "sherpa"
	if got := gc1EngineNow(s, st, e); got != "sherpa" || st.pending != "" {
		t.Fatalf("engine %q, pending %q", got, st.pending)
	}
	// A write that failed gives up the pick: the engine in force is the
	// server's.
	st.pending = "cosyvoice2"
	s.failed = map[string]any{}
	if got := gc1EngineNow(s, st, e); got != "sherpa" {
		t.Fatalf("engine %q", got)
	}
	if st.pending != "" {
		t.Fatal("the pick outlived a failed save")
	}
	// So does a local copy that no longer holds the pick (a revert).
	s.failed = nil
	s.begin(map[string]any{"tts": map[string]any{"provider": "elevenlabs", "engine": "cosyvoice3"}})
	e.Engine = "cosyvoice3"
	gc1TtsSet(s, map[string]any{"engine": "sherpa"})
	st.pending = "sherpa"
	if got := gc1EngineNow(s, st, e); got != "sherpa" {
		t.Fatalf("engine %q", got)
	}
	s.set("tts.engine", "cosyvoice2") // reverted: the pick is gone from the copy
	if got := gc1EngineNow(s, st, e); got != "cosyvoice3" || st.pending != "" {
		t.Fatalf("engine %q, pending %q", got, st.pending)
	}
}

// TestGc1EnginePickInTheSelect: the Voice engine select changes as soon as
// an item is picked. The engines come from the server and the settings
// write goes out at the end of the frame, so the row used to keep drawing
// the engine the server still reported: the pick looked ignored, and the
// next pick showed the one before (the list read back in that gap).
func TestGc1EnginePickInTheSelect(t *testing.T) {
	fxWithLang(t, "en")
	var mu sync.Mutex
	engines := api.TTSEngines{Supported: true, Engine: "cosyvoice3", Engines: []api.TTSEngineInfo{
		{ID: "cosyvoice2", Installable: true, Installed: true},
		{ID: "cosyvoice3", Installable: true, Installed: true},
	}}
	var put []map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("/api/tts/speech/engines", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		e := engines
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(e)
	})
	mux.HandleFunc("/api/settings", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			var patch map[string]any
			_ = json.NewDecoder(r.Body).Decode(&patch)
			mu.Lock()
			put = append(put, patch)
			if tts, ok := patch["tts"].(map[string]any); ok {
				if e, ok := tts["engine"].(string); ok {
					engines.Engine = e // the server saves it
				}
			}
			mu.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	})
	mux.HandleFunc("/api/tts/model-status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"available":true}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	a := New()
	posted := make(chan func(), 256)
	a.post = func(fn func()) { posted <- fn } // the UI thread the app would use
	a.client = api.NewClient(srv.URL)
	a.settingsTree = map[string]any{"tts": map[string]any{"provider": "elevenlabs", "engine": "cosyvoice3"}}
	a.sw.tab, a.settingsTab = "whisper", "whisper"
	tt := ui.NewTester(a.SettingsView, 980, 1400)
	frames := func(n int) {
		for i := 0; i < n; i++ {
			for {
				select {
				case fn := <-posted:
					fn()
					continue
				default:
				}
				break
			}
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
			time.Sleep(2 * time.Millisecond)
		}
	}
	waitText := func(what string) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
			frames(1)
			if tt.HasText(what) {
				return
			}
		}
		t.Fatalf("no %q: %q", what, tt.Texts())
	}
	waitText("Voice engine")
	waitText("CosyVoice 3")

	// Open the list and pick the other engine.
	if err := tt.Click("CosyVoice 3"); err != nil {
		t.Fatal(err)
	}
	frames(8)
	if err := tt.Click("CosyVoice 2"); err != nil {
		t.Fatalf("no CosyVoice 2 in the list: %q", tt.Texts())
	}
	// No refetch is waited for: the label says the engine picked at once.
	frames(4)
	if !tt.HasText("CosyVoice 2") {
		t.Fatalf("the pick did not show: %q", tt.Texts())
	}
	if got := a.sw.get("tts.engine"); got != "cosyvoice2" {
		t.Fatalf("saved engine %v", got)
	}
	// The write goes out, and the row keeps the pick: the list is read
	// back only once it landed, so the answer has the engine just picked
	// (not the one it replaced).
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
			frames(1)
			if ok() {
				return
			}
		}
		t.Fatalf("%s: %q", what, tt.Texts())
	}
	until("the save to be written", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(put) > 0 && engines.Engine == "cosyvoice2"
	})
	st := a.gc1Tts()
	until("the engines read back", func() bool { return st.poll.done && st.pending == "" })
	if !tt.HasText("CosyVoice 2") {
		t.Fatalf("the row fell back after the save: %q", tt.Texts())
	}
}
