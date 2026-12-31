package acphost

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/store"
)

// TestIdleTimeoutForProviderCachesSettings: the host reads chat settings at
// most every 15s, and a new value is visible after the cache expires.
func TestIdleTimeoutForProviderCachesSettings(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), store.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO app_settings VALUES ('default', ?)`, `{"chat":{"acpIdleTimeoutMinutesByProvider":{"prov1":90}}}`); err != nil {
		t.Fatal(err)
	}
	h, _ := newHost(t, &fakeAgent{}, db)
	if got := h.idleTimeoutForProvider("prov1"); got != 90*time.Minute {
		t.Fatalf("first read = %v", got)
	}
	if _, err := db.Exec(`UPDATE app_settings SET settings_data = ? WHERE id = 'default'`, `{"chat":{"acpIdleTimeoutMinutesByProvider":{"prov1":120}}}`); err != nil {
		t.Fatal(err)
	}
	if got := h.idleTimeoutForProvider("prov1"); got != 90*time.Minute {
		t.Fatalf("cached read changed early = %v", got)
	}
	h.limitsMu.Lock()
	h.limitsAt = time.Now().Add(-16 * time.Second)
	h.limitsMu.Unlock()
	if got := h.idleTimeoutForProvider("prov1"); got != 120*time.Minute {
		t.Fatalf("read after cache expiry = %v", got)
	}
	if got := h.idleTimeoutForProvider("missing"); got != 0 {
		t.Fatalf("missing provider = %v", got)
	}
}
