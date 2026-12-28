package threads

import (
	"database/sql"
	"testing"

	"github.com/yetone/alma/server-go/internal/genreg"
	"github.com/yetone/alma/server-go/internal/wshub"
)

// TestG408ParkedHubIsGoBeforeClientsClose: when Node is parked and the
// bridge drops, Go's hub already serves /ws/threads by the time the bridged
// clients are closed, so one that redials at once (Go's cron socket) is
// opened by Go instead of waking the Node just parked. A drop while Node is
// wanted (a crash) still leaves the hub Node's.
func TestG408ParkedHubIsGoBeforeClientsClose(t *testing.T) {
	t.Setenv("ALMA_GO_TURN_BEGIN", "1")
	for _, parked := range []bool{true, false} {
		log := &ctlLog{}
		svc := New(func() string { return "" }, "s3cret", nil, nil, nil)
		db := idleStopDB(t)
		svc.EnableControls(&Controls{Gen: &genreg.Registry{}, Bridge: &ctlBridge{log: log}, Runner: &ctlRunner{log: log}, DB: func() *sql.DB { return db }})
		svc.LocalHub = func() bool { return parked }
		svc.onUpstreamUp()
		if svc.LocalOpen() {
			t.Fatal("local while the bridge is up")
		}
		var atClose []bool
		svc.closeBridged = func(*wshub.Channel) { atClose = append(atClose, svc.LocalOpen()) }
		svc.Channel.OnUpstreamDown()
		if len(atClose) != 1 {
			t.Fatalf("clients closed %d times", len(atClose))
		}
		if atClose[0] != parked {
			t.Fatalf("parked %v: a client redialling on the close is served by Go = %v", parked, atClose[0])
		}
	}
}
