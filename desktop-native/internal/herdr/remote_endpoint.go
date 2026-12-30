package herdr

import (
	"context"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"time"

	"github.com/coder/websocket"
)

// A local endpoint runs a full server on loopback. The desktop owns its
// lifetime. It uses the same remote URLs and access checks as paired hosts.
type LocalEndpoint struct {
	host  RemoteHost
	addr  string
	proxy *httputil.ReverseProxy
}

func (m *RemoteHosts) RegisterLocalEndpoint(host RemoteHost, port int) func() {
	target := &url.URL{Scheme: "http", Host: "127.0.0.1:" + strconv.Itoa(port)}
	h := &LocalEndpoint{host: host, addr: target.Host, proxy: &httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(target)
			for _, key := range []string{"Origin", "Referer", "Cookie"} {
				p.Out.Header.Del(key)
			}
		},
		ModifyResponse: func(res *http.Response) error {
			res.Header.Del("Set-Cookie")
			return nil
		},
	}}
	m.mu.Lock()
	if m.endpoints == nil {
		m.endpoints = make(map[string]*LocalEndpoint)
	}
	m.endpoints[host.ID] = h
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		if m.endpoints[host.ID] == h {
			delete(m.endpoints, host.ID)
		}
		m.mu.Unlock()
	}
}

func (m *RemoteHosts) LocalEndpoint(id string) *LocalEndpoint {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.endpoints[id]
}

type endpointSocket struct{ conn *websocket.Conn }

func (ep *LocalEndpoint) OpenNetSocket(addr string, h RemoteSocketHandlers) (*endpointSocket, error) {
	path := NetTunnelPath + "?to=" + url.QueryEscape(addr)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws://"+ep.addr+path, nil)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(4 << 20)
	go func() {
		defer conn.CloseNow()
		if h.OnOpen != nil {
			h.OnOpen()
		}
		for {
			kind, data, err := conn.Read(context.Background())
			if err != nil {
				if h.OnClose != nil {
					h.OnClose(int(websocket.CloseStatus(err)), err.Error())
				}
				return
			}
			if h.OnMessage != nil {
				h.OnMessage(kind == websocket.MessageText, data)
			}
		}
	}()
	return &endpointSocket{conn}, nil
}

func (s endpointSocket) Send(text bool, data []byte) error {
	kind := websocket.MessageBinary
	if text {
		kind = websocket.MessageText
	}
	return s.conn.Write(context.Background(), kind, data)
}

func (s endpointSocket) Close(code int, reason string) {
	s.conn.Close(websocket.StatusCode(code), reason)
}
