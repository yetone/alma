package app

import (
	"context"
	"encoding/binary"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/alma/desktop-native/internal/api"
)

const (
	pixEgressOpen    byte = 1
	pixEgressOpenOK  byte = 2
	pixEgressOpenErr byte = 3
	pixEgressData    byte = 4
	pixEgressClose   byte = 5

	pixEgressMaxChunk = 32 * 1024
)

var (
	_, pixCGNATCIDR, _    = net.ParseCIDR("100.64.0.0/10")
	_, pixReservedCIDR, _ = net.ParseCIDR("240.0.0.0/4")
)

func pixIsPrivateOrVPNIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	}
	if ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsPrivate() {
		return true
	}
	if pixCGNATCIDR != nil && pixCGNATCIDR.Contains(ip) {
		return true
	}
	if pixReservedCIDR != nil && pixReservedCIDR.Contains(ip) {
		return true
	}
	return false
}

func pixIsPrivateOrVPNHost(host string) bool {
	h := strings.TrimSpace(strings.ToLower(strings.Trim(host, "[]")))
	if h == "" || h == "localhost" {
		return true
	}
	for _, suf := range []string{".localhost", ".local", ".internal", ".lan", ".home.arpa", ".ts.net"} {
		if strings.HasSuffix(h, suf) {
			return true
		}
	}
	if ip := net.ParseIP(h); ip != nil {
		return pixIsPrivateOrVPNIP(ip)
	}
	return false
}

func pixEncodeEgressFrame(typ byte, streamID uint32, payload []byte) []byte {
	buf := make([]byte, 5+len(payload))
	buf[0] = typ
	binary.BigEndian.PutUint32(buf[1:5], streamID)
	copy(buf[5:], payload)
	return buf
}

func pixDecodeEgressFrame(raw []byte) (typ byte, streamID uint32, payload []byte, ok bool) {
	if len(raw) < 5 {
		return 0, 0, nil, false
	}
	return raw[0], binary.BigEndian.Uint32(raw[1:5]), raw[5:], true
}

func (a *App) pixEgressSync(client *api.Client) {
	if os.Getenv("PIX_DISABLE_DEVICE_AGENT") == "1" || client == nil {
		a.pixEgressStop()
		return
	}
	localID, _ := a.pixEnsureDeviceIdentity()
	shouldRoute := false
	for i := range a.pixUI.devices.list {
		if a.pixUI.devices.list[i].ID == localID && a.pixUI.devices.list[i].RouteTraffic {
			shouldRoute = true
			break
		}
	}
	if !shouldRoute {
		a.pixEgressStop()
		return
	}
	if a.pixUI.devices.egressCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.pixUI.devices.egressCancel = cancel
	go a.pixEgressWSLoop(ctx, client, localID)
}

func (a *App) pixEgressStop() {
	if a.pixUI.devices.egressCancel != nil {
		a.pixUI.devices.egressCancel()
		a.pixUI.devices.egressCancel = nil
	}
	a.pixUI.devices.egressConnected = false
}

func (a *App) pixEgressWSLoop(ctx context.Context, client *api.Client, deviceID string) {
	backoff := time.Second
	wsPath := "/ws/egress?deviceId=" + url.QueryEscape(deviceID)
	for {
		if ctx.Err() != nil {
			return
		}
		dctx, dcancel := context.WithTimeout(ctx, 10*time.Second)
		ws, _, err := websocket.Dial(dctx, client.WSURL(wsPath), nil)
		dcancel()
		if err != nil {
			a.update(func() { a.pixUI.devices.egressConnected = false })
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, 8*time.Second)
			continue
		}
		backoff = time.Second
		ws.SetReadLimit(4 << 20)
		a.update(func() { a.pixUI.devices.egressConnected = true })

		var writeMu sync.Mutex
		sendFrame := func(typ byte, streamID uint32, payload []byte) error {
			frame := pixEncodeEgressFrame(typ, streamID, payload)
			writeMu.Lock()
			defer writeMu.Unlock()
			wctx, wcancel := context.WithTimeout(ctx, 15*time.Second)
			defer wcancel()
			return ws.Write(wctx, websocket.MessageBinary, frame)
		}
		var mu sync.Mutex
		conns := map[uint32]net.Conn{}
		closeAll := func() {
			mu.Lock()
			for id, c := range conns {
				_ = c.Close()
				delete(conns, id)
			}
			mu.Unlock()
		}

		for {
			mt, raw, rerr := ws.Read(ctx)
			if rerr != nil {
				break
			}
			if mt != websocket.MessageBinary {
				continue
			}
			typ, id, payload, ok := pixDecodeEgressFrame(raw)
			if !ok {
				continue
			}
			switch typ {
			case pixEgressOpen:
				target := string(payload)
				go func(streamID uint32, addr string) {
					host, port, serr := net.SplitHostPort(addr)
					if serr != nil {
						_ = sendFrame(pixEgressOpenErr, streamID, []byte("invalid target address"))
						return
					}
					if pixIsPrivateOrVPNHost(host) {
						_ = sendFrame(pixEgressOpenErr, streamID, []byte("PRIVATE_BLOCKED"))
						return
					}
					rctx, rcancel := context.WithTimeout(ctx, 10*time.Second)
					addrs, lerr := net.DefaultResolver.LookupIPAddr(rctx, host)
					rcancel()
					if lerr != nil || len(addrs) == 0 {
						_ = sendFrame(pixEgressOpenErr, streamID, []byte("dns lookup failed"))
						return
					}
					var publicIP net.IP
					for _, aip := range addrs {
						if pixIsPrivateOrVPNIP(aip.IP) {
							_ = sendFrame(pixEgressOpenErr, streamID, []byte("PRIVATE_BLOCKED"))
							return
						}
						if publicIP == nil {
							publicIP = aip.IP
						}
					}
					c, derr := (&net.Dialer{Timeout: 15 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(publicIP.String(), port))
					if derr != nil {
						_ = sendFrame(pixEgressOpenErr, streamID, []byte(derr.Error()))
						return
					}
					mu.Lock()
					conns[streamID] = c
					mu.Unlock()
					if err := sendFrame(pixEgressOpenOK, streamID, nil); err != nil {
						mu.Lock()
						delete(conns, streamID)
						mu.Unlock()
						_ = c.Close()
						return
					}
					buf := make([]byte, pixEgressMaxChunk)
					for {
						n, err := c.Read(buf)
						if n > 0 {
							if werr := sendFrame(pixEgressData, streamID, buf[:n]); werr != nil {
								break
							}
						}
						if err != nil {
							break
						}
					}
					mu.Lock()
					delete(conns, streamID)
					mu.Unlock()
					_ = c.Close()
					_ = sendFrame(pixEgressClose, streamID, nil)
				}(id, target)
			case pixEgressData:
				mu.Lock()
				c := conns[id]
				mu.Unlock()
				if c != nil && len(payload) > 0 {
					_, _ = c.Write(payload)
				}
			case pixEgressClose:
				mu.Lock()
				c := conns[id]
				delete(conns, id)
				mu.Unlock()
				if c != nil {
					_ = c.Close()
				}
			}
		}
		closeAll()
		_ = ws.Close(websocket.StatusNormalClosure, "")
		a.update(func() { a.pixUI.devices.egressConnected = false })
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
	}
}

func (a *App) pixSetDeviceRouteTraffic(id string, on bool) {
	client := a.client
	if client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		dev, err := client.PixDeviceSetRouteTraffic(ctx, id, on)
		a.update(func() {
			if err != nil {
				a.pixUI.devices.err = err.Error()
				return
			}
			if dev != nil {
				for i := range a.pixUI.devices.list {
					if a.pixUI.devices.list[i].ID == dev.ID {
						a.pixUI.devices.list[i] = *dev
					} else if on {
						a.pixUI.devices.list[i].RouteTraffic = false
						a.pixUI.devices.list[i].EgressConnected = false
					}
				}
				if on {
					a.pixUI.devices.computer.RoutingDeviceID = dev.ID
					a.pixUI.devices.computer.RoutingDeviceName = dev.Name
				} else if a.pixUI.devices.computer.RoutingDeviceID == dev.ID {
					a.pixUI.devices.computer.RoutingDeviceID = ""
					a.pixUI.devices.computer.RoutingDeviceName = ""
				}
				a.pixUI.devices.computer.EgressBlockedCount = 0
			}
			a.pixEgressSync(client)
		})
	}()
}

func (a *App) pixRoutingDevice() *api.PixDevice {
	for i := range a.pixUI.devices.list {
		if a.pixUI.devices.list[i].RouteTraffic {
			return &a.pixUI.devices.list[i]
		}
	}
	return nil
}
