package app

// bp_genui_secret_test.go: the secret card's host half (GitHub:
// alma-releases#637). What matters here is that a value typed in a card
// reaches the secret store with environment injection on, that a name the
// store would refuse never gets that far, and that the TypeScript document and
// this host keep the same bridge.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// A card's name is a secret name: the store's own rule, so a name the card
// posts is a name Settings shows.
func TestBpgSecretName(t *testing.T) {
	for _, c := range []struct {
		name string
		ok   bool
	}{
		{"GH_TOKEN", true},
		{"A", true},
		{"A1_B2", true},
		{"A" + strings.Repeat("B", 63), true},
		{"", false},
		{"gh_token", false},
		{"1TOKEN", false},
		{"A-B", false},
		{"A B", false},
		{"A" + strings.Repeat("B", 64), false},
		{"ghp_abcdefghijklmnopqrstuvwxyz", false},
	} {
		if got := bpgSecretNameRe.MatchString(c.name); got != c.ok {
			t.Errorf("%q: %v", c.name, got)
		}
	}
}

// secretHost is a stand-in for the Alma server's /api/secrets.
func secretHost(t *testing.T) (*api.Client, func() []map[string]any) {
	t.Helper()
	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(srv.Close)
	return api.NewClient(srv.URL), func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]any(nil), bodies...)
	}
}

// answer collects the one answer bpgSaveSecretReply gives.
func answer(t *testing.T) (func(bpgSecretAnswer), func() bpgSecretAnswer) {
	t.Helper()
	ch := make(chan bpgSecretAnswer, 1)
	return func(a bpgSecretAnswer) { ch <- a }, func() bpgSecretAnswer {
		t.Helper()
		select {
		case a := <-ch:
			return a
		case <-time.After(5 * time.Second):
			t.Fatal("no answer to the page")
			return bpgSecretAnswer{}
		}
	}
}

func TestBpgSaveSecret(t *testing.T) {
	client, calls := secretHost(t)
	a := &App{client: client, ctx: context.Background()}
	reply, got := answer(t)
	a.bpgSaveSecretReply(bpgMsg{Type: "save-secret", ID: "s7", Secrets: []bpgSecretItem{
		{Name: "GH_TOKEN", Value: "ghp_example"},
		{Name: "OPENAI_API_KEY", Value: "sk-example"},
	}}, reply)
	ans := got()
	if !ans.OK || ans.ID != "s7" || ans.Error != "" {
		t.Fatalf("answer: %+v", ans)
	}
	posted := calls()
	if len(posted) != 2 {
		t.Fatalf("%d saves, want 2", len(posted))
	}
	for i, want := range []struct{ name, value string }{{"GH_TOKEN", "ghp_example"}, {"OPENAI_API_KEY", "sk-example"}} {
		body := posted[i]
		if body["name"] != want.name || body["value"] != want.value {
			t.Errorf("save %d: %v", i, body)
		}
		// env on: the point of typing it in the chat is that the agent's
		// commands find it as $NAME.
		if body["env"] != true {
			t.Errorf("save %d: env = %v, want true", i, body["env"])
		}
		if note, ok := body["note"]; !ok || note != nil {
			t.Errorf("save %d: note = %v, want nil", i, note)
		}
	}
}

// A name the store would refuse, an empty value or a crowd of fields never
// reaches the server, and the page hears why.
func TestBpgSecretRefused(t *testing.T) {
	client, calls := secretHost(t)
	for _, c := range []struct {
		name  string
		secrets []bpgSecretItem
	}{
		{"lower case", []bpgSecretItem{{Name: "gh_token", Value: "x"}}},
		{"empty value", []bpgSecretItem{{Name: "GH_TOKEN", Value: ""}}},
		{"no fields", nil},
		{"nine fields", []bpgSecretItem{
			{Name: "A", Value: "1"}, {Name: "B", Value: "2"}, {Name: "C", Value: "3"},
			{Name: "D", Value: "4"}, {Name: "E", Value: "5"}, {Name: "F", Value: "6"},
			{Name: "G", Value: "7"}, {Name: "H", Value: "8"}, {Name: "I", Value: "9"},
		}},
	} {
		a := &App{client: client, ctx: context.Background()}
		reply, got := answer(t)
		a.bpgSaveSecretReply(bpgMsg{Type: "save-secret", ID: "s1", Secrets: c.secrets}, reply)
		ans := got()
		if ans.OK || ans.Error == "" || ans.ID != "s1" {
			t.Errorf("%s: answer %+v", c.name, ans)
		}
	}
	if posted := calls(); len(posted) != 0 {
		t.Fatalf("%d saves reached the server, want none: %v", len(posted), posted)
	}
}

// The answer carries the server's reason and never the value.
func TestBpgSecretHostFailed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "secret store is locked", 500)
	}))
	defer srv.Close()
	a := &App{client: api.NewClient(srv.URL), ctx: context.Background()}
	reply, got := answer(t)
	a.bpgSaveSecretReply(bpgMsg{Type: "save-secret", ID: "s2", Secrets: []bpgSecretItem{{Name: "GH_TOKEN", Value: "ghp_example"}}}, reply)
	ans := got()
	if ans.OK {
		t.Fatalf("answer: %+v", ans)
	}
	if strings.Contains(ans.Error, "ghp_example") {
		t.Fatalf("the answer repeats the value: %q", ans.Error)
	}
}

// A view with no server behind it (and the phone apps, which never answer)
// says where to save instead, and the value goes nowhere.
func TestBpgSecretNoHost(t *testing.T) {
	a := &App{client: nil, ctx: context.Background()}
	reply, got := answer(t)
	a.bpgSaveSecretReply(bpgMsg{Type: "save-secret", ID: "s3", Secrets: []bpgSecretItem{{Name: "GH_TOKEN", Value: "x"}}}, reply)
	if ans := got(); ans.OK || ans.Error == "" {
		t.Fatalf("answer: %+v", ans)
	}
}

// The document's bridge is one block: the Go twin must be the TypeScript
// string, byte for byte, or a card saves on one side and not the other.
func TestBpgSecretBridgeMatchesTS(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "shared", "components", "generative-ui", "assemble-document.ts"))
	if err != nil {
		t.Skip("the shared document is not here")
	}
	ts := strings.ReplaceAll(string(b), "\r\n", "\n")
	const head = "const SECRET_BRIDGE_JS = `"
	i := strings.Index(ts, head)
	if i < 0 {
		t.Fatal("assemble-document.ts has no SECRET_BRIDGE_JS")
	}
	rest := ts[i+len(head):]
	j := strings.Index(rest, "\n`;")
	if j < 0 {
		t.Fatal("SECRET_BRIDGE_JS does not end")
	}
	want := rest[:j+1]
	if bpgSecretBridgeJS != want {
		t.Fatalf("bpgSecretBridgeJS differs from SECRET_BRIDGE_JS:\n%s", firstDiffLine(want, bpgSecretBridgeJS))
	}
	// Both documents use it: assembleDocument and assembleShellDocument.
	for _, doc := range []string{bpgFullScript, bpgBridgeJS} {
		if !strings.Contains(doc, "window.almaSaveSecret") {
			t.Error("a document lost the secret card's bridge")
		}
	}
	if strings.Count(bpgBridgeJS, "window.sendPrompt") != 1 || strings.Count(bpgFullScript, "window.sendPrompt") != 1 {
		t.Error("the bridge is in a document twice")
	}
}

// firstDiffLine names the line the two strings part on.
func firstDiffLine(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := 0; i < len(w) && i < len(g); i++ {
		if w[i] != g[i] {
			return "line " + strconv.Itoa(i+1) + ":\n want: " + w[i] + "\n  got: " + g[i]
		}
	}
	return "length " + strconv.Itoa(len(w)) + " vs " + strconv.Itoa(len(g))
}
