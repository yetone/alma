package app

// A remote chat's in-app browser browses through its computer (Discord:
// _hyvex_a). With another computer's chat on the Alma side, the browser
// panel is that chat's, and its pages are the ones that computer's work
// is about: its LAN's NAS and router, its intranet, a site that only
// answers its network. Loaded from here they never answer (a bare "EOF"
// from the local proxy forwarder). So its tabs use a session of their own
// whose proxy (ho_remote_net.go's, on 127.0.0.1) carries every connection
// over the computer's herdr tunnel to the host's /ws/net-tunnel, which
// dials it from there.
//
// Loopback hosts stay this computer's: the web engines reach them
// directly, whatever the proxy.

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"

	"github.com/egoist/mygo"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// rcNetOpenFn opens the host's /ws/net-tunnel?to=addr on the computer id
// (hdmRemote's tunnel, or the machine "host/name" of its mesh); tests
// replace it.
var rcNetOpenFn = func(id, addr string, h herdr.RemoteSocketHandlers) (hoNetSocket, error) {
	if strings.Contains(id, "/") {
		return hdFarNetSocket(id, addr, h) // a machine of its mesh (hd_far.go)
	}
	s, err := hdmRemote().OpenNetSocket(id, addr, h)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// rcNetDeadSocket is a socket that never opened.
type rcNetDeadSocket struct{}

func (rcNetDeadSocket) Send(bool, []byte) error { return net.ErrClosed }
func (rcNetDeadSocket) Close(int, string)       {}

// rcNetOpen is hoNetOpen through the computer id's tunnel.
func rcNetOpen(id string) hoNetOpen {
	return func(path string, h herdr.RemoteSocketHandlers) hoNetSocket {
		u, _ := url.Parse(path)
		addr := ""
		if u != nil {
			addr = u.Query().Get("to")
		}
		s, err := rcNetOpenFn(id, addr, h)
		if err != nil {
			go h.OnClose(4000, "Not connected to the remote computer: "+err.Error())
			return rcNetDeadSocket{}
		}
		return s
	}
}

// rcNetProxyFor is the proxy that browses through the computer id, one for
// the app's run (WebView2 starts a browser per distinct proxy).
func rcNetProxyFor(id string) (*hoNetProxy, error) {
	if id == "" || id == herdr.LocalHostID {
		return nil, errors.New("not a remote computer")
	}
	key := "computer:" + id
	hoNetProxies.Lock()
	defer hoNetProxies.Unlock()
	if px := hoNetProxies.m[key]; px != nil {
		return px, nil
	}
	open := rcNetOpen(id)
	px, err := hoStartNetProxy(func(ctx context.Context, addr string) (net.Conn, error) {
		return hoNetDial(ctx, open, addr)
	})
	if err != nil {
		return nil, err
	}
	hoNetProxies.m[key] = px
	return px, nil
}

// rcNetSessionName is the browser session of a remote chat's tabs in the
// environment envID ("" = the default one): its own cookies and storage,
// apart from this computer's, since its proxy is fixed once it shows a page.
func rcNetSessionName(host, envID string) string {
	name := "alma-browser-remote-" + strings.ReplaceAll(host, "/", "-machine-")
	if envID != "" {
		name += "-env-" + envID
	}
	return name
}

// rcNetApply points sess at the computer's proxy, before its first page.
// Off the UI thread (SetProxy waits on the main thread).
func rcNetApply(sess *mygo.Session, host string) error {
	px, err := rcNetProxyFor(host)
	if err != nil {
		return err
	}
	return sess.SetProxy(mygo.Proxy{Mode: mygo.ProxyFixed, Scheme: "http", Host: "127.0.0.1", Port: px.Port()})
}
