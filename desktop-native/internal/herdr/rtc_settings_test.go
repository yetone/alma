package herdr

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

// The host learns the viewer's address from the viewer's own check, as it
// does when that beats the candidate on its way through the relay. pion held
// such a pair back for a whole second.
func TestVideoConnectsWithoutWaitingForTimers(t *testing.T) {
	best := time.Hour
	for range 10 { // a busy machine is slow, not always
		if d := connectOnPeersCheck(t, rtcSettings(false)); d < best {
			best = d
		}
		if best < 800*time.Millisecond {
			return
		}
	}
	t.Fatalf("connected after %v at best, want under 800ms", best)
}

func connectOnPeersCheck(t *testing.T, se webrtc.SettingEngine) time.Duration {
	t.Helper()
	se.SetIncludeLoopbackCandidate(true)
	api := webrtc.NewAPI(webrtc.WithSettingEngine(se))
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	host, err := api.NewPeerConnection(webrtc.Configuration{})
	must(err)
	defer host.Close()
	viewer, err := api.NewPeerConnection(webrtc.Configuration{})
	must(err)
	defer viewer.Close()
	up := make(chan struct{}, 4)
	host.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		if s == webrtc.PeerConnectionStateConnected {
			up <- struct{}{}
		}
	})
	_, err = host.CreateDataChannel("input", nil)
	must(err)
	offer, err := host.CreateOffer(nil)
	must(err)
	gathered := webrtc.GatheringCompletePromise(host)
	must(host.SetLocalDescription(offer))
	<-gathered
	must(viewer.SetRemoteDescription(*host.LocalDescription()))
	answer, err := viewer.CreateAnswer(nil)
	must(err)
	start := time.Now()
	must(viewer.SetLocalDescription(answer))
	must(host.SetRemoteDescription(answer)) // without the viewer's candidates
	select {
	case <-up:
	case <-time.After(15 * time.Second):
		t.Fatal("never connected")
	}
	return time.Since(start)
}

// Both ends take the settings: either one's timers hold the picture back.
func TestBothVideoEndsTakeRTCSettings(t *testing.T) {
	for file, call := range map[string]string{
		"rtc_peer.go":   "se := rtcSettings(false)",
		"z4_rtcsend.go": "se := rtcSettings(relayOnly)",
	} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if s := string(b); !strings.Contains(s, call) || strings.Contains(s, "webrtc.SettingEngine{}") {
			t.Errorf("%s doesn't use %s", file, call)
		}
	}
}
