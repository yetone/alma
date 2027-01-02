package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/server-go/internal/mobilerelay"
	"github.com/yetone/alma/server-go/internal/nodechild"
	"github.com/yetone/alma/server-go/internal/schema"
	"github.com/yetone/alma/server-go/internal/store"
)

// Who gets nothing of another computer's Alma through this one
// (herdr/farprefix.go): the phone's app and a device that is let in no more.
// A paired desktop comes through the phones' tunnels, with their proof, and
// shows the chats this computer lists: it does get it.
func TestFarPrefixKeepsOutPhonesNotDesktops(t *testing.T) {
	dir := t.TempDir()
	if _, err := schema.Migrate(context.Background(), filepath.Join(dir, store.DBFile)); err != nil {
		t.Fatal(err)
	}
	s := New(Config{DataDir: dir, Child: nodechild.Config{Lazy: true}})
	t.Cleanup(func() {
		if db := s.DB(); db != nil {
			_ = db.Close()
		}
	})
	s.openDB()
	s.Secret = "tunnel-proof"
	if _, err := s.DB().Exec(`INSERT INTO mobile_revoked_devices (key, device_name, revoked_at) VALUES ('device:gone-device-1', 'Old Mac', '2026-12-31')`); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		h    map[string]string
		out  bool
	}{
		{"this computer's app", nil, false},
		{"a paired desktop", map[string]string{mobilerelay.PhoneProofHeader: "tunnel-proof", "X-Alma-Device": "good-device-1"}, false},
		{"the phone's app", map[string]string{mobilerelay.PhoneProofHeader: "tunnel-proof", "X-Alma-Client": "ios/1.2"}, true},
		{"the phone's web requests", map[string]string{"User-Agent": "Alma/12 CFNetwork/1500.1 Darwin/25.0.0"}, true},
		{"a desktop let in no more", map[string]string{mobilerelay.PhoneProofHeader: "tunnel-proof", "X-Alma-Device": "gone-device-1"}, true},
	} {
		r := httptest.NewRequest(http.MethodGet, "/api/herdr/machine-alma/mac2/api/files-abs", nil)
		for k, v := range c.h {
			r.Header.Set(k, v)
		}
		if c.h[mobilerelay.PhoneProofHeader] != "" && !mobilerelay.FromPhone(r, s.Secret) {
			t.Fatalf("%s: the test's request doesn't look tunnelled", c.name)
		}
		if got := s.herdrSvc.FromPhone(r); got != c.out {
			t.Errorf("%s: kept out = %v, want %v", c.name, got, c.out)
		}
	}
}
