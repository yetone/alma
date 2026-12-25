//go:build e2e

package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// A saved prompt with two blanks: the first is skipped, the app restarts,
// the second is filled in, and the server gets the message without either.
func TestE2EPromptBlanks(t *testing.T) {
	base := os.Getenv("ALMA_E2E_URL")
	if base == "" {
		t.Skip("ALMA_E2E_URL not set")
	}
	uxDraftPersist = true // the unit tests' init turns it off
	defer func() { uxDraftPersist = false }()
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	cmpE2EPost(t, "POST", base+"/api/prompts", map[string]any{"name": "blanks-merge", "content": "合并 pr {{ repo }} {{ pr no. }}。之后清理分支"}, 409)
	prov := map[string]any{
		"id": "fake", "name": "Fake", "type": "custom", "apiKey": "x", "baseURL": cmpSlowLLM(t),
		"enabled": true, "models": []string{"fake-1"}, "apiFormat": "openai-chat",
	}
	cmpE2EPost(t, "POST", base+"/api/providers", prov, 400, 409, 500)
	cmpE2EPost(t, "PUT", base+"/api/providers/fake", prov)
	client := api.NewClient(base)
	if err := client.UpdateSettings(context.Background(), map[string]any{"chat": map[string]any{"defaultModel": "fake:fake-1"}}); err != nil {
		t.Fatal(err)
	}
	th, err := client.CreateThread(context.Background(), map[string]any{"title": "Blanks", "model": "fake:fake-1"})
	if err != nil {
		t.Fatal(err)
	}

	open := func() (*App, *pump, *ui.Tester) {
		p := &pump{ch: make(chan func(), 4096)}
		a := New()
		a.post = p.post
		tt := ui.NewTester(a.View, 1100, 700)
		a.Connect(base)
		p.until(t, "connect", 20*time.Second, tt, func() bool {
			return a.connected && a.threadsReady && len(a.cmp.prompts) > 0 && len(a.models) > 0 && a.defaultModel != ""
		})
		a.openThread(th.ID)
		p.until(t, "thread open", 10*time.Second, tt, func() bool {
			ts := a.states[a.current]
			return ts != nil && ts.data != nil
		})
		a.cmp.refFocus = &th.ID
		tt.Frame()
		return a, p, tt
	}

	a, p, tt := open()
	tt.Type("/blanks-merge")
	p.until(t, "slash picker", 5*time.Second, tt, func() bool {
		s := a.cmp.slash
		return s != nil && s.p.open && len(s.items) > 0
	})
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	shot(t, tt, "prompt-blanks-skipped")
	saved := time.Now().Add(2 * uxDraftDebounce)
	p.until(t, "draft saved", 10*time.Second, tt, func() bool { return time.Now().After(saved) })
	a.Close()

	a, p, tt = open()
	defer a.Close()
	if err := tt.Click("Fill in pr no."); err != nil {
		t.Fatalf("the restored draft %q: %v", a.draft[th.ID], err)
	}
	tt.Type("#67")
	tt.Key(0, ui.KeyEnter)
	want, got := "合并 pr #67。之后清理分支", ""
	p.until(t, "the message on the server", 15*time.Second, tt, func() bool {
		full, err := client.Thread(context.Background(), th.ID)
		if err != nil || len(full.Messages) == 0 {
			return false
		}
		got = messageText(&full.Messages[0])
		return true
	})
	if got != want {
		t.Fatalf("sent %q, want %q", got, want)
	}
}
