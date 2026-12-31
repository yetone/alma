package vnc

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestVNCPoolIsolationAndIdleReap(t *testing.T) {
	tmp := t.TempDir()
	baseProfiles := filepath.Join(tmp, "browser-profiles")
	legacyDir := filepath.Join(tmp, "browser-profile")
	if err := os.MkdirAll(legacyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "cookie.txt"), []byte("admin-cookie"), 0o600); err != nil {
		t.Fatal(err)
	}

	pool := NewPool(PoolConfig{
		BaseProfileDir:        baseProfiles,
		LegacyProfileDir:      legacyDir,
		PrimaryAdminAccountID: "acc_admin",
		IdleTimeout:           10 * time.Minute,
		ProxyURLForAccount: func(accountID string) string {
			return "http://127.0.0.1:9999/" + accountID
		},
	})
	defer pool.StopAll()

	adminMgr, err := pool.Get("acc_admin")
	if err != nil {
		t.Fatal(err)
	}
	aliceMgr, err := pool.Get("acc_alice")
	if err != nil {
		t.Fatal(err)
	}

	if adminMgr.Display == aliceMgr.Display || adminMgr.RFBAddr == aliceMgr.RFBAddr || adminMgr.CDPAddr == aliceMgr.CDPAddr || adminMgr.ProfileDir == aliceMgr.ProfileDir || adminMgr.ProxyURL == aliceMgr.ProxyURL {
		t.Fatalf("expected isolated VNC configs:\nadmin=%+v\nalice=%+v", adminMgr, aliceMgr)
	}
	if adminMgr.Display != ":100" || aliceMgr.Display != ":101" {
		t.Fatalf("unexpected displays: %s / %s", adminMgr.Display, aliceMgr.Display)
	}
	if _, err := os.Stat(filepath.Join(adminMgr.ProfileDir, "cookie.txt")); err != nil {
		t.Fatalf("expected legacy admin cookie seeded into pooled profile: %v", err)
	}
	if _, err := os.Stat(filepath.Join(aliceMgr.ProfileDir, "cookie.txt")); err == nil {
		t.Fatal("alice must NOT inherit admin legacy cookie")
	}

	// Active WS session must be skipped by ReapIdle; idle slot must be reclaimed.
	pool.mu.Lock()
	pool.entries["acc_admin"].activeWS = 1
	pool.entries["acc_admin"].lastActive = time.Now().Add(-30 * time.Minute)
	pool.entries["acc_alice"].lastActive = time.Now().Add(-30 * time.Minute)
	pool.mu.Unlock()

	reaped := pool.ReapIdle(time.Now())
	if reaped != 1 {
		t.Fatalf("expected 1 idle browser reaped, got %d", reaped)
	}
	pool.mu.Lock()
	_, adminStill := pool.entries["acc_admin"]
	_, aliceStill := pool.entries["acc_alice"]
	pool.mu.Unlock()
	if !adminStill || aliceStill {
		t.Fatalf("expected admin kept (activeWS=1) and alice reaped, got admin=%v alice=%v", adminStill, aliceStill)
	}
}
