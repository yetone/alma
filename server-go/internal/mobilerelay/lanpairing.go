package mobilerelay

import (
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lazyre"
)

var pairingLocalName = lazyre.New(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.local$`)

// mobilePresenceRecent is MOBILE_PRESENCE_RECENT_WINDOW_MS (lazyidle.go).
const mobilePresenceRecent = 45 * time.Second

// pairingHosts limits the QR candidate list to physical adapters (up to 4)
// and omits .local/VM fallbacks when no physical IPv4 is available.
func pairingHosts(hostname string, adapters []lanAdapter) []string {
	primary, aliases, _ := scanLanAdapters(adapters)
	if len(primary) == 0 {
		return nil
	}
	const qrLimit = 4
	if len(primary) >= qrLimit {
		return primary[:qrLimit]
	}
	hosts := []string{}
	if local := localHostName(hostname); local != "" && pairingLocalName.MatchString(local) {
		hosts = append(hosts, local)
	}
	hosts = mergeHosts(append(hosts, primary...), aliases)
	if len(hosts) > qrLimit {
		return hosts[:qrLimit]
	}
	return hosts
}

// The live field stays inside the bridge.
func (s *Syncer) AddLanPairing(live *jsonx.Object) {
	live.Delete("lanPairing")
	if err := s.lanError(); err != "" {
		live.Set("lanError", err)
	} else {
		live.Set("lanError", nil)
	}
	port := s.current().Port()
	if port == 0 {
		return
	}
	if hosts := pairingHosts(lanHostname(), lanAdapters()); len(hosts) > 0 {
		pairing := jsonx.NewRecord(2)
		pairing.Set("port", float64(port))
		pairing.Set("hosts", strSlice(hosts))
		live.Set("lanPairing", pairing)
	}
}

// MergeLanPhones folds authenticated LAN-direct connections into live.phones.
func (s *Syncer) MergeLanPhones(live *jsonx.Object) {
	if live == nil {
		return
	}
	active, lastSeen := s.current().PhoneActivity()
	if active == 0 && lastSeen == 0 {
		return
	}
	ph, ok := jsonx.AsObject(live.Val("phones"))
	if !ok || ph == nil {
		return
	}
	existing, _ := ph.Val("lastSeenAt").(float64)
	if float64(lastSeen) > existing {
		ph.Set("lastSeenAt", float64(lastSeen))
	}
	if active > 0 || (ph.Val("connectedNow") != true && lastSeen > 0 && time.Now().UnixMilli()-lastSeen < mobilePresenceRecent.Milliseconds()) {
		ph.Set("connectedNow", true)
	}
}
