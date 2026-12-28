package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestAgyAccountProfile(t *testing.T) {
	home := filepath.Join(t.TempDir(), "中文 work", "profile-123")
	first := agyAccountBody(home, "Work")
	next := agyAccountBody(filepath.Join(t.TempDir(), "profile-456"), "Home")
	if first["id"] == next["id"] || first["id"] == agyProviderID || first["acpCommand"] != "agy" {
		t.Fatal("account must not replace a provider")
	}
	args, env := agyProfile(home)
	if !reflect.DeepEqual(first["acpArgs"], args) || !reflect.DeepEqual(first["acpEnv"], env) ||
		len(args) != 5 || args[2] != filepath.Join(home, ".gemini") || env["GEMINI_HOME"] != args[2] ||
		env["AGY_CLI_FORCE_FILE_TOKEN_STORAGE"] != "1" || env["AGY_ACP_FORCE_FILE_STORAGE"] != "1" {
		t.Fatal("login and chat must use the same isolated profile")
	}
	if agyManaged(&api.ProvConfig{ID: "custom", Type: "acp", AcpCommand: "agy", AcpEnv: env}) {
		t.Fatal("manual profiles must stay editable")
	}
}

func TestAgyAccountDialog(t *testing.T) {
	prev, lang := agyLogin, i18n.Language()
	defer func() { agyLogin = prev; i18n.SetLanguage(lang) }()
	i18n.SetLanguage("en")
	var saves atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/models" {
			w.Write([]byte(`{"data":[]}`))
			return
		}
		if r.URL.Path != "/api/providers" || r.Method != "POST" {
			w.Write([]byte("[]"))
			return
		}
		var p api.ProvConfig
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil || p.Name != "Work" || !agyManaged(&p) {
			t.Errorf("bad profile: %v", err)
		}
		if saves.Add(1) == 1 {
			w.WriteHeader(503)
			return
		}
		json.NewEncoder(w).Encode(p)
	}))
	defer srv.Close()

	a := New()
	defer a.Close()
	posted := make(chan func(), 32)
	a.post = func(fn func()) { posted <- fn }
	a.client = api.NewClient("https://remote.example.invalid")
	if a.agyAccountsLocal() {
		t.Fatal("a non-local URL cannot use this desktop's login")
	}
	a.client = api.NewClient(srv.URL)
	a.client.Remote = true
	if a.agyAccountsLocal() {
		t.Fatal("a remote server cannot use this desktop's login")
	}
	a.client.Remote = false
	st := a.provState()
	st.list = []api.ProvConfig{{ID: agyProviderID, Name: "Main"}}
	if st.agyNameError(agyProviderID, "main") != "" || st.agyNameError("new", " MAIN ") == "" || st.agyNameError("new", "   ") == "" {
		t.Fatal("invalid or duplicate account name")
	}
	st.active = agyProviderID
	d := &st.agyDlg
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Padding(16).Children(func() { a.agyAccounts(c, p, st) })
		a.agyAccountDialog(c, p, st)
	}, 610, 430)
	tt.SetScale(0.5)
	settle := func() {
		for range 3 {
			tt.Advance(125 * time.Millisecond)
			tt.Frame()
		}
	}
	wait := func() {
		t.Helper()
		deadline := time.After(4 * time.Second)
		for d.cancel != nil || d.saving {
			select {
			case fn := <-posted:
				fn()
			case <-deadline:
				t.Fatal("timed out waiting for login")
			}
		}
		settle()
	}
	click := func(text string) {
		t.Helper()
		if err := tt.Click(text); err != nil {
			t.Fatalf("%v (%v)", err, tt.Texts())
		}
		settle()
	}
	var logins atomic.Int32
	home := filepath.Join(t.TempDir(), "profile-123")
	agyLogin = func(ctx context.Context) (string, error) {
		switch logins.Add(1) {
		case 1:
			<-ctx.Done()
			return "", ctx.Err()
		case 2:
			return "", errors.New("failed")
		}
		return home, nil
	}
	settle()
	click("Add Account")
	if swKeepers["providers"](a, st) != st {
		t.Fatal("closing Settings while signing in must preserve the dialog")
	}
	d.name = " main "
	settle()
	if !strings.Contains(strings.Join(tt.Texts(), " "), "already in use") {
		t.Fatal("duplicate name was not flagged")
	}
	d.name = "Work"
	settle()
	click("Sign in with Google")
	tt.Key(0, ui.KeyEscape)
	settle()
	wait()
	if saves.Load() != 0 || d.open {
		t.Fatal("cancel must not create a provider")
	}
	click("Add Account")
	d.name = "Work"
	settle()
	click("Sign in with Google")
	wait()
	if saves.Load() != 0 || d.err == "" {
		t.Fatal("failed login created a provider or gave no feedback")
	}
	click("Sign in with Google")
	wait()
	if d.err == "" || d.home != home || !d.open {
		t.Fatal("failed save must allow retry without signing in again")
	}
	click("Retry")
	wait()
	if d.open || st.active != "antigravity-acp-profile-123" || logins.Load() != 3 || saves.Load() != 2 {
		t.Fatalf("active=%s, logins=%d, saves=%d", st.active, logins.Load(), saves.Load())
	}
}
