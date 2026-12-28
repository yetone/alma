package app

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
)

type ssFakeStore struct {
	m      map[string][]byte
	getErr error
	sets   int
}

func (s *ssFakeStore) Get(k string) ([]byte, error) {
	if s.getErr != nil {
		return nil, s.getErr
	}
	v, ok := s.m[k]
	if !ok {
		return nil, mygo.ErrSecretNotFound
	}
	return v, nil
}

func (s *ssFakeStore) Set(k string, v []byte) error { s.sets++; s.m[k] = v; return nil }

func TestSSServerKeyMadeOnceThenKept(t *testing.T) {
	st := &ssFakeStore{m: map[string][]byte{}}
	k1, err := ssServerKey(st)
	if err != nil || len(k1) != 32 {
		t.Fatalf("first key: %v %d", err, len(k1))
	}
	k2, err := ssServerKey(st)
	if err != nil || !bytes.Equal(k1, k2) || st.sets != 1 {
		t.Fatalf("second key differs or was rewritten: %v sets=%d", err, st.sets)
	}
}

func TestSSServerKeyNeverReplacedOnStoreError(t *testing.T) {
	st := &ssFakeStore{m: map[string][]byte{ssServerKeySecret: []byte("keep")}, getErr: errors.ErrUnsupported}
	if _, err := ssServerKey(st); err == nil {
		t.Fatal("want an error from an unavailable store")
	}
	if st.sets != 0 || string(st.m[ssServerKeySecret]) != "keep" {
		t.Fatal("an unavailable store must not get a new key")
	}
	st = &ssFakeStore{m: map[string][]byte{ssServerKeySecret: []byte("damaged")}}
	if _, err := ssServerKey(st); err == nil || st.sets != 0 {
		t.Fatalf("a damaged key must be reported, not replaced: %v sets=%d", err, st.sets)
	}
}

func TestSSEnv(t *testing.T) {
	if env := ssEnv(nil, nil); len(env) != 0 {
		t.Fatalf("no key, no env: %v", env)
	}
	key := bytes.Repeat([]byte{7}, 32)
	env := ssEnv(key, key[:16])
	if len(env) != 1 || !strings.HasPrefix(env[0], ssServerKeyEnv+"=") {
		t.Fatalf("env = %v", env)
	}
	if got, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(env[0], ssServerKeyEnv+"=")); !bytes.Equal(got, key) {
		t.Fatal("key round trip")
	}
	if env := ssEnv(key, key); len(env) != 2 || !strings.HasPrefix(env[1], ssElectronKeyEnv+"=") {
		t.Fatalf("electron key env = %v", env)
	}
}

// TestSSServerKeyRealStore makes, reads back and removes the key in this
// machine's own credential store. ALMA_SS_REAL_STORE=1 runs it.
func TestSSServerKeyRealStore(t *testing.T) {
	if os.Getenv("ALMA_SS_REAL_STORE") != "1" {
		t.Skip("ALMA_SS_REAL_STORE=1 runs it against the real credential store")
	}
	store := mygo.Secrets.Service("alma-ss-test")
	defer store.Delete(ssServerKeySecret)
	k1, err := ssServerKey(store)
	if err != nil {
		t.Fatalf("make: %v", err)
	}
	k2, err := ssServerKey(store)
	if err != nil || !bytes.Equal(k1, k2) {
		t.Fatalf("read back: %v", err)
	}
	t.Logf("credential store key ok; env %d entries", len(ssEnv(k1, nil)))
}

// Electron Alma's Keychain key is read only while a plugin's secrets are
// still sealed with it (macOS "v10" in context.ts's envelope).
func TestX3ElectronSealedPluginSecrets(t *testing.T) {
	dir := t.TempDir()
	if x3ElectronSealedPluginSecrets(dir) {
		t.Fatal("no plugin-storage")
	}
	put := func(rel, body string) {
		t.Helper()
		p := filepath.Join(dir, "plugin-storage", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	envelope := func(sealed string) string {
		return `{"format":"alma-safestorage-v1","data":"` + base64.StdEncoding.EncodeToString([]byte(sealed)) + `"}`
	}
	put("a/secrets.json", `{"token":"plain"}`)
	put("a/storage.json", envelope("v10xxxx"))
	put("b/secrets.json", envelope("\x00an1native"))
	put("b/providers/p/secrets.json", envelope("plain-shim"))
	if x3ElectronSealedPluginSecrets(dir) {
		t.Fatal("nothing Electron sealed")
	}
	put("c/providers/p/secrets.json", envelope("v10sealed"))
	if !x3ElectronSealedPluginSecrets(dir) {
		t.Fatal("a provider's Electron-sealed secrets")
	}
	if err := os.RemoveAll(filepath.Join(dir, "plugin-storage", "c")); err != nil {
		t.Fatal(err)
	}
	put("d/secrets.json", envelope("v10sealed"))
	if !x3ElectronSealedPluginSecrets(dir) {
		t.Fatal("a plugin's Electron-sealed secrets")
	}
	if env := ssEnv(nil, nil, bytes.Repeat([]byte{1}, 16)); len(env) != 1 || !strings.HasPrefix(env[0], ssElectronCBCKeyEnv+"=") {
		t.Fatalf("cbc key env = %v", env)
	}
	if env := ssEnv(nil, nil, bytes.Repeat([]byte{1}, 32)); len(env) != 0 {
		t.Fatalf("a 32-byte cbc key: %v", env)
	}
}

func TestX3ElectronSealedSecretRows(t *testing.T) {
	if _, err := os.Stat("/usr/bin/sqlite3"); err != nil {
		t.Skip("no /usr/bin/sqlite3")
	}
	dir := t.TempDir()
	if x3ElectronSealedSecretRows(dir) {
		t.Fatal("no database")
	}
	db := gd1SettingsDBPath(dir)
	sql := func(q string) {
		t.Helper()
		if out, err := exec.Command("/usr/bin/sqlite3", db, q).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", q, err, out)
		}
	}
	sql(`CREATE TABLE app_settings (id TEXT)`)
	if x3ElectronSealedSecretRows(dir) {
		t.Fatal("no secrets table")
	}
	native := base64.StdEncoding.EncodeToString([]byte("\x00an1sealed"))
	electron := base64.StdEncoding.EncodeToString([]byte("v10sealed"))
	sql(`CREATE TABLE secrets (name TEXT PRIMARY KEY, encrypted_value TEXT NOT NULL); INSERT INTO secrets VALUES ('A', 'plain:aGk='), ('B', 'enc:` + native + `')`)
	if x3ElectronSealedSecretRows(dir) {
		t.Fatal("nothing Electron sealed")
	}
	sql(`INSERT INTO secrets VALUES ('C', 'enc:` + electron + `')`)
	if !x3ElectronSealedSecretRows(dir) {
		t.Fatal("an Electron-sealed row")
	}
}

func TestLocalKeychainGuard(t *testing.T) {
	key := make([]byte, 32)
	for _, env := range [][]string{nil, ssEnv(nil, key), {ssServerKeyEnv + "=x"}} {
		if CheckLocalKeychain(env) == nil {
			t.Fatal("accepted missing or invalid key")
		}
	}
	if err := CheckLocalKeychain(ssEnv(key, nil)); err != nil {
		t.Fatal(err)
	}
}
