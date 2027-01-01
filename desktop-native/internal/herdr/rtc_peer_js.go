package herdr

import "errors"

// The browser build has no WebRTC media path (pion's js build has no
// tracks or media engine): an offer is declined, and the host goes on
// streaming the screen over its WebSocket, as for a peer without WebRTC.

type rtcPeer struct{}

type rtcICEServer struct{}

func rtcIceServers(any) []rtcICEServer { return nil }

func rtcAnswer(string, []rtcICEServer, *rtcFrames, func(any), func(), func(), func(), bool, bool, *liveSound) (*rtcPeer, error) {
	return nil, errors.New("WebRTC video is not available in the browser")
}

func (p *rtcPeer) isClosed() bool              { return true }
func (p *rtcPeer) addICE(any)                  {}
func (p *rtcPeer) isHEVC() bool                { return false }
func (p *rtcPeer) input(_ []byte, _ bool) bool { return false }
func (p *rtcPeer) close()                      {}
