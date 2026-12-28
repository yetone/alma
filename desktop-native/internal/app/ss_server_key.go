package app

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// The server's secrets table (electron/services/secretsService.ts) is
// sealed with a key the app keeps in the system credential store
// (mygo.Secrets: the login Keychain, the Credential Manager, the Secret
// Service). The server gets it in its environment and takes it out again
// at once (electron/headless/safe-storage.ts), so the shells it starts
// never see it. Without a credential store (Linux with no Secret Service)
// the server stores secrets as it did before, unencrypted, and the
// Secrets page says so.

const (
	ssServerKeySecret = "server-safe-storage-key"
	// ssServerKeyEnv / ssElectronKeyEnv are safe-storage.ts's
	// SAFE_STORAGE_KEY_ENV and SAFE_STORAGE_ELECTRON_KEY_ENV.
	ssServerKeyEnv   = "ALMA_SAFE_STORAGE_KEY"
	ssElectronKeyEnv = "ALMA_SAFE_STORAGE_ELECTRON_KEY"
	// ssElectronCBCKeyEnv is SAFE_STORAGE_ELECTRON_CBC_KEY_ENV: macOS
	// Electron Alma's 16-byte safeStorage key (x3SafeStorageCBCKey).
	ssElectronCBCKeyEnv = "ALMA_SAFE_STORAGE_ELECTRON_CBC_KEY"
	// ssKeyWait bounds the credential store: a Secret Service that never
	// answers must not hold the server back.
	ssKeyWait = 8 * time.Second
)

// ssSecretStore is mygo.Secrets, as the key needs it.
type ssSecretStore interface {
	Get(key string) ([]byte, error)
	Set(key string, value []byte) error
}

// ssServerKey returns the 32-byte key, making it on first use. Only "not
// found" makes a new one: any other failure (a locked or missing store)
// returns the error, so an existing key is never replaced.
func ssServerKey(store ssSecretStore) ([]byte, error) {
	b, err := store.Get(ssServerKeySecret)
	if err == nil {
		key, derr := base64.StdEncoding.DecodeString(string(b))
		if derr != nil || len(key) != 32 {
			return nil, errors.New("the server's safeStorage key in the credential store is damaged")
		}
		return key, nil
	}
	if !errors.Is(err, mygo.ErrSecretNotFound) {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := store.Set(ssServerKeySecret, []byte(base64.StdEncoding.EncodeToString(key))); err != nil {
		return nil, err
	}
	return key, nil
}

// ssEnv is the environment the keys go in.
func ssEnv(key, electronKey []byte, cbcKey ...[]byte) []string {
	var env []string
	if len(key) == 32 {
		env = append(env, ssServerKeyEnv+"="+base64.StdEncoding.EncodeToString(key))
	}
	if len(electronKey) == 32 {
		env = append(env, ssElectronKeyEnv+"="+base64.StdEncoding.EncodeToString(electronKey))
	}
	if len(cbcKey) > 0 && len(cbcKey[0]) == 16 {
		env = append(env, ssElectronCBCKeyEnv+"="+base64.StdEncoding.EncodeToString(cbcKey[0]))
	}
	return env
}

// SafeStorageEnv is what main.go adds to the server's environment: the
// server's key, and on Windows Electron Alma's safeStorage key, so secrets
// Electron sealed still open. Local builds may need interactive Keychain approval.
func SafeStorageEnv() []string {
	type result struct {
		key []byte
		err error
	}
	dir := x3ElectronUserData()
	// Electron Alma's macOS key, when needed, is looked up meanwhile: a
	// Keychain that asks the user holds the launch back once, not twice.
	cbc := make(chan []byte, 1)
	go func() { cbc <- ssElectronCBCKey(dir) }()
	ch := make(chan result, 1)
	go func() {
		k, err := ssServerKey(ksSecrets())
		ch <- result{k, err}
	}()
	wait := ssKeyWait
	if RequireLocalKeychain() {
		wait = 2 * time.Minute
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	var key []byte
	select {
	case r := <-ch:
		if r.err != nil && RequireLocalKeychain() {
			log.Print("[safeStorage] local Keychain access unavailable")
			return nil
		}
		if r.err != nil {
			log.Printf("[safeStorage] no credential store key, secrets stay unencrypted: %v", r.err)
		}
		key = r.key
	case <-deadline.C:
		if RequireLocalKeychain() {
			log.Print("[safeStorage] timed out awaiting local Keychain access")
			return nil
		}
		log.Printf("[safeStorage] the credential store did not answer in %s, secrets stay unencrypted", wait)
		deadline.Reset(0) // the Electron key's wait is over too
	}
	var electronKey, cbcKey []byte
	if dir != "" {
		electronKey, _ = x3SafeStorageGCMKey(dir)
	}
	select {
	case cbcKey = <-cbc:
	case <-deadline.C:
		log.Printf("[safeStorage] the Keychain did not give Electron Alma's key in %s; its plugin secrets stay sealed", wait)
	}
	return ssEnv(key, electronKey, cbcKey)
}

// ssElectronCBCKey is macOS Electron Alma's safeStorage key, read only
// while a plugin's secrets or a row of the secrets table are still sealed
// with it (Node reseals them with the server's key once it has opened
// them).
func ssElectronCBCKey(dir string) []byte {
	if runtime.GOOS != "darwin" || dir == "" || !x3ElectronSealedPluginSecrets(dir) && !x3ElectronSealedSecretRows(dir) {
		return nil
	}
	k, err := x3SafeStorageCBCKey()
	if err != nil {
		log.Printf("[safeStorage] Electron Alma's secrets stay sealed: %v", err)
	}
	return k
}

// RequireLocalKeychain is enabled by the local macOS launcher only.
func RequireLocalKeychain() bool {
	return runtime.GOOS == "darwin" && os.Getenv("ALMA_LOCAL_REQUIRE_KEYCHAIN") == "1"
}

// CheckLocalKeychain accepts only the server key, never a legacy Electron key alone.
func CheckLocalKeychain(env []string) error {
	for _, item := range env {
		if v, ok := strings.CutPrefix(item, ssServerKeyEnv+"="); ok {
			if raw, err := base64.StdEncoding.DecodeString(v); err == nil && len(raw) == 32 {
				return nil
			}
		}
	}
	return errors.New(i18n.T("chat.localKeychainRequired", "Allow Alma to access the login Keychain, then retry."))
}
