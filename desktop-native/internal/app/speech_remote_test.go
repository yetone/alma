package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// spRemoteRig is a window with another computer's chat in front: each
// computer has its own server, settings and model folder.
func spRemoteRig(t *testing.T) (root, kid *App, hits func(string) int) {
	t.Helper()
	var mu sync.Mutex
	seen := map[string]int{}
	serve := func(name, dir string) *api.Client {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			seen[name+" "+r.URL.Path]++
			mu.Unlock()
			if r.URL.Path == "/api/speech/transcribe" {
				_ = json.NewEncoder(w).Encode(map[string]any{"text": name + " heard it", "language": "en"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"downloadedModels": []string{"base", "small"}, "modelsDir": dir})
		}))
		t.Cleanup(srv.Close)
		return api.NewClient(srv.URL)
	}
	whisper := func(model string) map[string]any {
		return map[string]any{"whisper": map[string]any{"enabled": true, "model": model, "language": "en"}}
	}
	root, kid = New(), New()
	kid.rc.parent = root
	root.ctx, kid.ctx = context.Background(), context.Background()
	root.client, kid.client = serve("here", "/here/models"), serve("there", "/there/models")
	root.settingsTree, kid.settingsTree = whisper("small"), whisper("base")
	return root, kid, func(k string) int {
		mu.Lock()
		defer mu.Unlock()
		return seen[k]
	}
}

// spRecordIn starts a dictation in a and stops it once it records (or
// fails); it returns what the mic shows and what reached the draft.
func spRecordIn(t *testing.T, a *App) (errText, draft string) {
	t.Helper()
	old, access := spOpenSource, spMicAccess
	t.Cleanup(func() { spOpenSource, spMicAccess = old, access })
	spMicAccess = func() string { return "granted" }
	spOpenSource = func(onFrames func([]float32)) (spSource, error) {
		onFrames(spTone(spRate, 0.05))
		return spNoSource{}, nil
	}
	posted := make(chan func(), 16)
	a.post = func(fn func()) { posted <- fn }
	a.spStart("k")
	stopped := false
	for end := time.After(10 * time.Second); ; {
		select {
		case fn := <-posted:
			fn()
		case <-end:
			t.Fatalf("phase %v, pending %v: the dictation never finished", a.sp.phase, a.sp.pending)
		}
		switch {
		case a.sp.phase == spRecording && !stopped:
			stopped = true
			a.spStop()
		case a.sp.phase == spIdle && !a.sp.pending:
			return a.sp.err, a.draft["k"]
		}
	}
}

type spNoSource struct{}

func (spNoSource) Close() {}

// Dictating into another computer's chat uses this computer's model: its
// microphone and Whisper helper are here (GitHub: #1729).
func TestSpRemoteChatUsesThisComputersModel(t *testing.T) {
	old := spNewTranscriber
	t.Cleanup(func() { spNewTranscriber = old })
	fake := &voiceFakeTr{}
	made := 0
	spNewTranscriber = func(context.Context) spTranscriber { made++; return fake }
	root, kid, hits := spRemoteRig(t)
	errText, draft := spRecordIn(t, kid)
	if errText != "" || draft == "" {
		t.Fatalf("err %q, draft %q", errText, draft)
	}
	if want := spModelPath("/here/models", "small"); fake.path != want {
		t.Fatalf("loaded %q, want %q", fake.path, want)
	}
	if hits("there /api/whisper/models") != 0 || hits("there /api/speech/transcribe") != 0 {
		t.Fatal("the other computer was asked for its models")
	}
	// The next dictation in this computer's own chat finds the model loaded.
	if _, draft := spRecordIn(t, root); draft == "" || made != 1 {
		t.Fatalf("draft %q, %d helpers started", draft, made)
	}
}

// The switch, provider and language are this computer's too: they are on
// its Speech Input page, the only one its user sees.
func TestSpRemoteChatReadsThisComputersSettings(t *testing.T) {
	root, kid, hits := spRemoteRig(t)
	kid.settingsTree["whisper"].(map[string]any)["enabled"] = false
	if !kid.spOn() {
		t.Fatal("the other computer's switch hides the mic")
	}
	root.settingsTree["whisper"].(map[string]any)["provider"] = "deepgram"
	root.settingsTree["speechProviders"] = map[string]any{"deepgram": map[string]any{"apiKey": "k"}}
	if _, draft := spRecordIn(t, kid); draft != "here heard it" || hits("there /api/speech/transcribe") != 0 {
		t.Fatalf("draft %q", draft)
	}
	root.settingsTree["whisper"].(map[string]any)["enabled"] = false
	if kid.spOn() {
		t.Fatal("speech input is off here and the mic still shows")
	}
}

// A computer without a server of its own has no models: a cloud provider on
// the other computer still dictates, its model folder is never opened here.
func TestSpRemoteChatWithNoServerHere(t *testing.T) {
	old := spNewTranscriber
	t.Cleanup(func() { spNewTranscriber = old })
	spNewTranscriber = func(context.Context) spTranscriber {
		t.Error("a helper started for a model that isn't here")
		return &voiceFakeTr{}
	}
	root, kid, _ := spRemoteRig(t)
	root.client = nil
	if errText, draft := spRecordIn(t, kid); !strings.HasPrefix(errText, "This computer has no speech model") || draft != "" {
		t.Fatalf("err %q, draft %q", errText, draft)
	}
	kid.settingsTree["whisper"].(map[string]any)["provider"] = "deepgram"
	kid.settingsTree["speechProviders"] = map[string]any{"deepgram": map[string]any{"apiKey": "k"}}
	if errText, draft := spRecordIn(t, kid); errText != "" || draft != "there heard it" {
		t.Fatalf("err %q, draft %q", errText, draft)
	}
}
