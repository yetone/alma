package devices

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const (
	EgressWSPath           = "/ws/egress"
	DefaultEgressProxyAddr = "127.0.0.1:23015"

	egressFrameOpen    byte = 1
	egressFrameOpenOK  byte = 2
	egressFrameOpenErr byte = 3
	egressFrameData    byte = 4
	egressFrameClose   byte = 5

	egressMaxChunk = 32 * 1024
)

var ErrPrivateBlocked = errors.New("已拦截内网或 VPN 地址请求")

var (
	_, cgnatCIDR, _    = net.ParseCIDR("100.64.0.0/10")
	_, reservedCIDR, _ = net.ParseCIDR("240.0.0.0/4")
)

// IsPrivateOrVPNIP reports whether ip points at a local, private, CGNAT/VPN, or
// reserved address that should not be reached through desktop egress routing.
func IsPrivateOrVPNIP(ip net.IP) bool {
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
	if cgnatCIDR != nil && cgnatCIDR.Contains(ip) {
		return true
	}
	if reservedCIDR != nil && reservedCIDR.Contains(ip) {
		return true
	}
	return false
}

// IsPrivateOrVPNHost rejects private/VPN literals and internal host suffixes.
func IsPrivateOrVPNHost(host string) bool {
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
		return IsPrivateOrVPNIP(ip)
	}
	return false
}

func encodeEgressFrame(typ byte, streamID uint32, payload []byte) []byte {
	buf := make([]byte, 5+len(payload))
	buf[0] = typ
	binary.BigEndian.PutUint32(buf[1:5], streamID)
	copy(buf[5:], payload)
	return buf
}

func decodeEgressFrame(raw []byte) (typ byte, streamID uint32, payload []byte, ok bool) {
	if len(raw) < 5 {
		return 0, 0, nil, false
	}
	return raw[0], binary.BigEndian.Uint32(raw[1:5]), raw[5:], true
}

type egressSession struct {
	deviceID string
	ws       *websocket.Conn
	writeMu  sync.Mutex
	ctx      context.Context
	cancel   context.CancelFunc

	nextID  atomic.Uint32
	mu      sync.Mutex
	streams map[uint32]*egressStream
	closed  bool
}

func newEgressSession(parent context.Context, deviceID string, ws *websocket.Conn) *egressSession {
	ctx, cancel := context.WithCancel(parent)
	return &egressSession{
		deviceID: deviceID,
		ws:       ws,
		ctx:      ctx,
		cancel:   cancel,
		streams:  make(map[uint32]*egressStream),
	}
}

func (s *egressSession) sendFrame(typ byte, streamID uint32, payload []byte) error {
	frame := encodeEgressFrame(typ, streamID, payload)
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	wctx, cancel := context.WithTimeout(s.ctx, 15*time.Second)
	defer cancel()
	return s.ws.Write(wctx, websocket.MessageBinary, frame)
}

func (s *egressSession) close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	streams := make([]*egressStream, 0, len(s.streams))
	for _, st := range s.streams {
		streams = append(streams, st)
	}
	s.streams = make(map[uint32]*egressStream)
	s.mu.Unlock()
	s.cancel()
	_ = s.ws.Close(websocket.StatusNormalClosure, "egress closed")
	for _, st := range streams {
		st.remoteClose("tunnel closed")
	}
}

func (s *egressSession) openStream(ctx context.Context, addr string) (*egressStream, error) {
	id := s.nextID.Add(1)
	st := &egressStream{
		sess:    s,
		id:      id,
		openCh:  make(chan error, 1),
		readCh:  make(chan []byte, 64),
		closeCh: make(chan struct{}),
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, errors.New("egress tunnel closed")
	}
	s.streams[id] = st
	s.mu.Unlock()

	if err := s.sendFrame(egressFrameOpen, id, []byte(addr)); err != nil {
		s.dropStream(id)
		return nil, err
	}

	select {
	case err := <-st.openCh:
		if err != nil {
			s.dropStream(id)
			return nil, err
		}
		return st, nil
	case <-ctx.Done():
		s.dropStream(id)
		_ = s.sendFrame(egressFrameClose, id, nil)
		return nil, ctx.Err()
	case <-s.ctx.Done():
		s.dropStream(id)
		return nil, errors.New("egress tunnel closed")
	}
}

func (s *egressSession) dropStream(id uint32) {
	s.mu.Lock()
	delete(s.streams, id)
	s.mu.Unlock()
}

func (s *egressSession) readLoop() {
	defer s.close()
	for {
		msgType, raw, err := s.ws.Read(s.ctx)
		if err != nil {
			return
		}
		if msgType != websocket.MessageBinary {
			continue
		}
		typ, id, payload, ok := decodeEgressFrame(raw)
		if !ok {
			continue
		}
		s.mu.Lock()
		st := s.streams[id]
		s.mu.Unlock()
		if st == nil {
			continue
		}
		switch typ {
		case egressFrameOpenOK:
			select {
			case st.openCh <- nil:
			default:
			}
		case egressFrameOpenErr:
			msg := strings.TrimSpace(string(payload))
			var oerr error
			if msg == "PRIVATE_BLOCKED" {
				oerr = ErrPrivateBlocked
			} else if msg == "" {
				oerr = errors.New("remote egress dial failed")
			} else {
				oerr = errors.New(msg)
			}
			select {
			case st.openCh <- oerr:
			default:
			}
		case egressFrameData:
			if len(payload) == 0 {
				continue
			}
			cp := make([]byte, len(payload))
			copy(cp, payload)
			select {
			case st.readCh <- cp:
			case <-st.closeCh:
			}
		case egressFrameClose:
			s.dropStream(id)
			st.remoteClose("remote closed")
		}
	}
}

type egressStream struct {
	sess      *egressSession
	id        uint32
	openCh    chan error
	readCh    chan []byte
	closeCh   chan struct{}
	closeOnce sync.Once
	mu        sync.Mutex
	rem       []byte
	readErr   error
}

func (st *egressStream) remoteClose(reason string) {
	st.closeOnce.Do(func() {
		st.mu.Lock()
		if st.readErr == nil {
			st.readErr = io.EOF
			_ = reason
		}
		st.mu.Unlock()
		close(st.closeCh)
	})
}

func (st *egressStream) Read(p []byte) (int, error) {
	st.mu.Lock()
	if len(st.rem) > 0 {
		n := copy(p, st.rem)
		st.rem = st.rem[n:]
		st.mu.Unlock()
		return n, nil
	}
	st.mu.Unlock()

	select {
	case data := <-st.readCh:
		n := copy(p, data)
		if n < len(data) {
			st.mu.Lock()
			st.rem = data[n:]
			st.mu.Unlock()
		}
		return n, nil
	case <-st.closeCh:
		select {
		case data := <-st.readCh:
			n := copy(p, data)
			if n < len(data) {
				st.mu.Lock()
				st.rem = data[n:]
				st.mu.Unlock()
			}
			return n, nil
		default:
			return 0, io.EOF
		}
	}
}

func (st *egressStream) Write(p []byte) (int, error) {
	total := 0
	for len(p) > 0 {
		chunk := p
		if len(chunk) > egressMaxChunk {
			chunk = p[:egressMaxChunk]
		}
		if err := st.sess.sendFrame(egressFrameData, st.id, chunk); err != nil {
			return total, err
		}
		total += len(chunk)
		p = p[len(chunk):]
	}
	return total, nil
}

func (st *egressStream) Close() error {
	first := false
	st.closeOnce.Do(func() {
		first = true
		close(st.closeCh)
	})
	st.sess.dropStream(st.id)
	if first {
		_ = st.sess.sendFrame(egressFrameClose, st.id, nil)
	}
	return nil
}

type dummyAddr string

func (a dummyAddr) Network() string { return "egress" }
func (a dummyAddr) String() string  { return string(a) }

func (st *egressStream) LocalAddr() net.Addr              { return dummyAddr("egress-local") }
func (st *egressStream) RemoteAddr() net.Addr             { return dummyAddr("egress-remote") }
func (st *egressStream) SetDeadline(time.Time) error      { return nil }
func (st *egressStream) SetReadDeadline(time.Time) error  { return nil }
func (st *egressStream) SetWriteDeadline(time.Time) error { return nil }

// ServeEgressWS upgrades a routing-enabled desktop device into the multiplexed
// binary egress tunnel.
type accountEgressProxy struct {
	ln   net.Listener
	srv  *http.Server
	addr string
}

func (h *Hub) ServeEgressWS(w http.ResponseWriter, r *http.Request) {
	deviceID := strings.TrimSpace(r.URL.Query().Get("deviceId"))
	if deviceID == "" {
		http.Error(w, "missing deviceId", http.StatusBadRequest)
		return
	}
	dev, err := h.GetDevice(deviceID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if reqAcc := h.accountIDFrom(r); reqAcc != "" && dev.AccountID != "" && dev.AccountID != reqAcc {
		http.Error(w, "device belongs to another account", http.StatusForbidden)
		return
	}
	if !dev.RouteTraffic {
		http.Error(w, "traffic routing is not enabled for this device", http.StatusForbidden)
		return
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	ws.SetReadLimit(4 << 20)

	sess := newEgressSession(r.Context(), deviceID, ws)
	acct := strings.TrimSpace(dev.AccountID)
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		sess.close()
		return
	}
	var prev *egressSession
	if acct != "" {
		if h.egressByAccount == nil {
			h.egressByAccount = make(map[string]*egressSession)
		}
		prev = h.egressByAccount[acct]
		h.egressByAccount[acct] = sess
	} else {
		prev = h.egress
		h.egress = sess
	}
	h.mu.Unlock()
	if prev != nil {
		prev.close()
	}
	h.broadcastDevices()

	sess.readLoop()

	h.mu.Lock()
	if acct != "" {
		if h.egressByAccount[acct] == sess {
			delete(h.egressByAccount, acct)
		}
	} else if h.egress == sess {
		h.egress = nil
	}
	h.mu.Unlock()
	h.broadcastDevices()
}

// EgressProxyAddr returns the bound host:port of the loopback HTTP/CONNECT proxy.
func (h *Hub) EgressProxyAddr() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.egressProxyAddr
}

func (h *Hub) activeEgressSession() *egressSession {
	return h.activeEgressSessionForAccount("")
}

func (h *Hub) activeEgressSessionForAccount(accountID string) *egressSession {
	h.mu.Lock()
	defer h.mu.Unlock()
	if accountID != "" {
		return h.egressByAccount[accountID]
	}
	return h.egress
}

func (h *Hub) noteEgressBlocked() {
	h.mu.Lock()
	h.egressBlockedCount++
	h.mu.Unlock()
	h.broadcastDevices()
}

func (h *Hub) dialEgressTarget(ctx context.Context, network, addr string) (net.Conn, error) {
	return h.dialEgressTargetForAccount(ctx, "", network, addr)
}

func (h *Hub) dialEgressTargetForAccount(ctx context.Context, accountID, network, addr string) (net.Conn, error) {
	sess := h.activeEgressSessionForAccount(accountID)
	if sess == nil {
		return (&net.Dialer{Timeout: 15 * time.Second}).DialContext(ctx, network, addr)
	}
	if !h.allowPrivateForTest {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			host = addr
		}
		if IsPrivateOrVPNHost(host) {
			h.noteEgressBlocked()
			return nil, ErrPrivateBlocked
		}
	}
	st, err := sess.openStream(ctx, addr)
	if err != nil {
		if errors.Is(err, ErrPrivateBlocked) {
			h.noteEgressBlocked()
		}
		return nil, err
	}
	return st, nil
}

// EnsureAccountEgressProxy starts (or reuses) a dedicated loopback HTTP/CONNECT
// proxy bound strictly to accountID's egress WebSocket session.
func (h *Hub) EnsureAccountEgressProxy(accountID string) (string, error) {
	acct := strings.TrimSpace(accountID)
	if acct == "" {
		if addr := h.EgressProxyAddr(); addr != "" {
			return "http://" + addr, nil
		}
		return "", nil
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return "", errors.New("devices hub closed")
	}
	if ex := h.acctProxies[acct]; ex != nil && ex.addr != "" {
		addr := ex.addr
		h.mu.Unlock()
		return "http://" + addr, nil
	}
	h.mu.Unlock()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return h.dialEgressTargetForAccount(ctx, acct, network, addr)
		},
		MaxIdleConns:          32,
		IdleConnTimeout:       60 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		DisableCompression:    false,
	}
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodConnect {
				h.handleEgressConnectForAccount(w, r, acct)
				return
			}
			h.handleEgressHTTP(w, r, tr)
		}),
	}
	addr := ln.Addr().String()
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		_ = srv.Close()
		_ = ln.Close()
		return "", errors.New("devices hub closed")
	}
	if ex := h.acctProxies[acct]; ex != nil && ex.addr != "" {
		existing := ex.addr
		h.mu.Unlock()
		_ = srv.Close()
		_ = ln.Close()
		return "http://" + existing, nil
	}
	if h.acctProxies == nil {
		h.acctProxies = make(map[string]*accountEgressProxy)
	}
	h.acctProxies[acct] = &accountEgressProxy{ln: ln, srv: srv, addr: addr}
	h.mu.Unlock()
	go func() { _ = srv.Serve(ln) }()
	return "http://" + addr, nil
}

// StartEgressProxy binds a loopback HTTP + HTTPS CONNECT proxy. When no device
// has traffic routing active, requests pass through directly.
func (h *Hub) StartEgressProxy(addr string) error {
	if strings.TrimSpace(addr) == "" {
		addr = DefaultEgressProxyAddr
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	tr := &http.Transport{
		DialContext:           h.dialEgressTarget,
		MaxIdleConns:          64,
		IdleConnTimeout:       60 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		DisableCompression:    false,
	}
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodConnect {
				h.handleEgressConnect(w, r)
				return
			}
			h.handleEgressHTTP(w, r, tr)
		}),
	}
	h.mu.Lock()
	h.egressProxyLn = ln
	h.egressProxySrv = srv
	h.egressProxyAddr = ln.Addr().String()
	h.mu.Unlock()
	go func() { _ = srv.Serve(ln) }()
	return nil
}

func (h *Hub) handleEgressConnect(w http.ResponseWriter, r *http.Request) {
	h.handleEgressConnectForAccount(w, r, "")
}

func (h *Hub) handleEgressConnectForAccount(w http.ResponseWriter, r *http.Request, accountID string) {
	target := r.Host
	if !strings.Contains(target, ":") {
		target += ":443"
	}
	upstream, err := h.dialEgressTargetForAccount(r.Context(), accountID, "tcp", target)
	if err != nil {
		if errors.Is(err, ErrPrivateBlocked) {
			http.Error(w, ErrPrivateBlocked.Error(), http.StatusForbidden)
			return
		}
		http.Error(w, fmt.Sprintf("egress connect failed: %v", err), http.StatusBadGateway)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = upstream.Close()
		http.Error(w, "hijack unavailable", http.StatusInternalServerError)
		return
	}
	clientConn, brw, err := hj.Hijack()
	if err != nil {
		_ = upstream.Close()
		return
	}
	_, _ = brw.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
	_ = brw.Flush()
	go func() {
		_, _ = io.Copy(upstream, clientConn)
		_ = upstream.Close()
	}()
	_, _ = io.Copy(clientConn, bufio.NewReader(upstream))
	_ = clientConn.Close()
	_ = upstream.Close()
}

func (h *Hub) handleEgressHTTP(w http.ResponseWriter, r *http.Request, tr *http.Transport) {
	outReq := r.Clone(r.Context())
	outReq.RequestURI = ""
	if outReq.URL.Scheme == "" {
		outReq.URL.Scheme = "http"
	}
	if outReq.URL.Host == "" {
		outReq.URL.Host = r.Host
	}
	outReq.Header.Del("Proxy-Connection")
	outReq.Header.Del("Proxy-Authorization")
	resp, err := tr.RoundTrip(outReq)
	if err != nil {
		if errors.Is(err, ErrPrivateBlocked) {
			http.Error(w, ErrPrivateBlocked.Error(), http.StatusForbidden)
			return
		}
		http.Error(w, fmt.Sprintf("egress proxy error: %v", err), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for k, vals := range resp.Header {
		if strings.EqualFold(k, "Proxy-Connection") {
			continue
		}
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (h *Hub) closeEgress() {
	h.mu.Lock()
	sess := h.egress
	h.egress = nil
	acctSess := make([]*egressSession, 0, len(h.egressByAccount))
	for k, s := range h.egressByAccount {
		acctSess = append(acctSess, s)
		delete(h.egressByAccount, k)
	}
	acctProxies := make([]*accountEgressProxy, 0, len(h.acctProxies))
	for k, p := range h.acctProxies {
		acctProxies = append(acctProxies, p)
		delete(h.acctProxies, k)
	}
	ln := h.egressProxyLn
	h.egressProxyLn = nil
	srv := h.egressProxySrv
	h.egressProxySrv = nil
	h.mu.Unlock()
	if sess != nil {
		sess.close()
	}
	for _, s := range acctSess {
		if s != nil {
			s.close()
		}
	}
	for _, p := range acctProxies {
		if p.srv != nil {
			_ = p.srv.Close()
		}
		if p.ln != nil {
			_ = p.ln.Close()
		}
	}
	if srv != nil {
		_ = srv.Close()
	}
	if ln != nil {
		_ = ln.Close()
	}
}
