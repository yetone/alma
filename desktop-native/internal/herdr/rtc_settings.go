//go:build !js

package herdr

import (
	"time"

	"github.com/pion/webrtc/v4"
)

const (
	// rtcDirectWait is how long the side that picks the path holds back a
	// direct one that isn't a plain local address: long enough for the
	// local network's own pair to answer first. pion waits 500 ms for an
	// address a STUN server told and a whole second for one learned from the
	// other side's own check, and that is how an address on the local
	// network is learned too when the check beats the candidate here.
	rtcDirectWait = 150 * time.Millisecond

	// rtcDTLSRetry is the first wait before a handshake message goes out
	// again (it doubles each time). pion's second made one lost packet a
	// second without a picture; browsers start at 50–400 ms.
	rtcDTLSRetry = 300 * time.Millisecond
)

// rtcSettings is what both ends of a video connection change in pion so the
// first picture doesn't wait for timers. A TURN relay keeps pion's 2 s: the
// path picked stays for the whole session, so a direct one gets its chance;
// unless the relay is all there is to pick (relayOnly).
func rtcSettings(relayOnly bool) webrtc.SettingEngine {
	se := webrtc.SettingEngine{}
	se.SetSrflxAcceptanceMinWait(rtcDirectWait)
	se.SetPrflxAcceptanceMinWait(rtcDirectWait)
	if relayOnly {
		se.SetRelayAcceptanceMinWait(0)
	}
	se.SetDTLSRetransmissionInterval(rtcDTLSRetry)
	// The cookie round trip proves the sender's address, which ICE has done
	// already: DTLS only runs over a pair whose checks passed.
	se.SetDTLSInsecureSkipHelloVerify(true)
	return se
}
