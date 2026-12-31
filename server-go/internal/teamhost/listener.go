package teamhost

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/proxy"
	"github.com/yetone/alma/server-go/internal/team"
)

var (
	errClosed = errors.New("teamhost: closed")
	errNoNode = errors.New("teamhost: Node is not reachable")
)

// SecretHeader carries the bridge secret to Node's listener app.
const SecretHeader = "X-Alma-Go-Secret"

// wsMaxPayload is ws's default maxPayload (100 MiB).
const wsMaxPayload = 100 << 20

// listenerGen numbers listeners, so a late presence report of a stopped
// one never lands on its successor's mirror in Node.
var listenerGen atomic.Int64

// listener is TeamHostListener's socket half: one per startHost.
type listener struct {
	rt    *Runtime
	gen   int64
	port  int
	ln    net.Listener
	srv   *http.Server
	proxy *httputil.ReverseProxy
	done  chan struct{} // closed by stop

	mu      sync.Mutex
	backend string        // Node's listener app ("" while Go hosts alone, G283)
	adopted chan struct{} // closed once backend is set
	socks   []*memberSock
	stopped bool

	presenceMu sync.Mutex
}

func startListener(rt *Runtime, port int, backend string) (*listener, error) {
	host := rt.cfg.ListenHost
	if host == "" {
		host = "0.0.0.0"
	}
	ln, err := net.Listen("tcp4", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	l := &listener{rt: rt, gen: listenerGen.Add(1), port: port, backend: backend, ln: ln, done: make(chan struct{}), adopted: make(chan struct{})}
	if backend != "" {
		close(l.adopted)
	}
	l.proxy = &httputil.ReverseProxy{
		Rewrite:       l.rewrite,
		FlushInterval: -1,
		Transport:     proxy.NewTransport(),
		ErrorHandler:  l.proxyError,
		ErrorLog:      log.New(log.Writer(), "[team-host proxy] ", log.LstdFlags),
	}
	// Node's http server: keep-alive sockets idle out after 5 s, headers
	// within 60 s.
	l.srv = &http.Server{Handler: l, IdleTimeout: 5 * time.Second, ReadHeaderTimeout: 60 * time.Second}
	go func() { _ = l.srv.Serve(ln) }()
	return l, nil
}

// stop is TeamHostListener.stop(): 1001 to every member socket, then the
// server and its connections close.
func (l *listener) stop() {
	l.mu.Lock()
	if !l.stopped {
		close(l.done)
	}
	l.stopped = true
	socks := l.socks
	l.socks = nil
	l.mu.Unlock()
	for _, s := range socks {
		s.enqueueClose(websocket.StatusGoingAway, "host stopping")
	}
	_ = l.srv.Close()
}

func (l *listener) memberIDs() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	seen := map[string]bool{}
	var out []string
	for _, s := range l.socks {
		if !seen[s.id] {
			seen[s.id] = true
			out = append(out, s.id)
		}
	}
	return out
}

func (l *listener) broadcast(raw []byte, revoke map[string]bool) {
	l.mu.Lock()
	socks := append([]*memberSock(nil), l.socks...)
	l.mu.Unlock()
	for _, s := range socks {
		if revoke[s.id] {
			s.enqueueClose(4001, "revoked")
			continue
		}
		s.enqueue(raw)
	}
}

func (l *listener) disconnect(id string) {
	l.mu.Lock()
	socks := append([]*memberSock(nil), l.socks...)
	l.mu.Unlock()
	for _, s := range socks {
		if s.id == id {
			s.enqueueClose(4001, "revoked")
		}
	}
}

func (l *listener) remove(s *memberSock) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, x := range l.socks {
		if x == s {
			l.socks = append(l.socks[:i:i], l.socks[i+1:]...)
			return
		}
	}
}

// reportPresence sends Node the connected ids (Node runs membersChanged
// and answers once its broadcast has reached us) and returns the team name.
func (l *listener) reportPresence() (string, error) {
	l.presenceMu.Lock()
	defer l.presenceMu.Unlock()
	ids := []any{}
	for _, id := range l.memberIDs() {
		ids = append(ids, id)
	}
	b := jsonx.NewObject()
	b.Set("op", "presence")
	b.Set("gen", float64(l.gen))
	b.Set("ids", ids)
	out, err := l.rt.call(context.Background(), b)
	if err != nil {
		return "", err
	}
	name, ok := out.Val("teamName").(string)
	if !ok {
		return "", errNoNode
	}
	return name, nil
}

// ---- HTTP -------------------------------------------------------------------

func (l *listener) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w = httpx.WithoutSendFile(w)
	r.Header.Del(SecretHeader) // only Go sets it, on the way to Node
	if isUpgrade(r) {
		l.upgrade(w, r)
		return
	}
	if l.serveNative(w, r) {
		return
	}
	if !l.awaitBackend(r.Context(), "team host request "+r.Method+" "+rawPath(r)) { // G283
		if r.Context().Err() == nil {
			l.proxyError(w, r, errNoNode)
		}
		return
	}
	l.proxy.ServeHTTP(w, r)
}

func (l *listener) rewrite(pr *httputil.ProxyRequest) {
	pr.Out.URL.Scheme = "http"
	pr.Out.URL.Host = l.backendAddr()
	pr.Out.Host = pr.In.Host
	for _, k := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto"} {
		if v, ok := pr.In.Header[k]; ok {
			pr.Out.Header[k] = v
		}
	}
	pr.Out.Header.Set(SecretHeader, l.rt.cfg.Secret)
}

func (l *listener) proxyError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, context.Canceled) || r.Context().Err() != nil {
		return
	}
	log.Printf("[team-host] %s %s: %v", r.Method, r.URL.RequestURI(), err)
	listenerCommon(w.Header())
	o := jsonx.NewObject()
	o.Set("error", "Alma server unavailable: "+err.Error())
	team.SendBody(w, r, http.StatusBadGateway, "application/json; charset=utf-8", jsonx.Marshal(o))
}

// listenerCommon is the listener app's own middleware: x-powered-by is
// disabled, and every response carries the CORS headers.
func listenerCommon(h http.Header) {
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
	h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
}

func sendJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	listenerCommon(w.Header())
	team.SendBody(w, r, status, "application/json; charset=utf-8", jsonx.Marshal(v))
}

func sendError(w http.ResponseWriter, r *http.Request, status int, msg string) {
	o := jsonx.NewObject()
	o.Set("error", msg)
	sendJSON(w, r, status, o)
}

// noContentETag is the ETag res.sendStatus(204) sets (on "No Content")
// before it strips the body headers.
var noContentETag = httpx.ETag([]byte("No Content"))

// hasBody is type-is's hasBody: express.json reads (and may refuse) it.
func hasBody(r *http.Request) bool {
	return r.ContentLength != 0 || len(r.TransferEncoding) > 0
}

// rawPath is the request target's path as sent ("" for absolute-form).
func rawPath(r *http.Request) string {
	p := r.RequestURI
	if i := strings.IndexByte(p, '?'); i >= 0 {
		p = p[:i]
	}
	if !strings.HasPrefix(p, "/") {
		return ""
	}
	return p
}

// segment is the single path segment after prefix (and before suffix).
func segment(p, prefix, suffix string) (string, bool) {
	if !strings.HasPrefix(p, prefix) || !strings.HasSuffix(p, suffix) || len(p) < len(prefix)+len(suffix) {
		return "", false
	}
	s := p[len(prefix) : len(p)-len(suffix)]
	if s == "" || strings.Contains(s, "/") {
		return "", false
	}
	return s, true
}

// serveNative answers what Go reproduces; false (nothing written) sends
// the request on to Node's listener app.
func (l *listener) serveNative(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodPost {
		switch rawPath(r) {
		case "/api/team/join":
			return l.join(w, r)
		case "/api/team/me":
			return l.updateMe(w, r)
		}
		if id, ok := segment(rawPath(r), "/api/team/channels/", "/submit"); ok {
			return l.submit(w, r, id)
		}
	}
	if hasBody(r) {
		return false
	}
	if r.Method == http.MethodOptions {
		listenerCommon(w.Header())
		w.Header().Set("ETag", noContentETag)
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	if r.Method != http.MethodGet {
		return false
	}
	p := rawPath(r)
	switch p {
	case "/", "/invite":
		return l.invite(w, r)
	case "/api/team/ping":
		return l.ping(w, r)
	case "/api/team/me":
		return l.member(w, r, "me", nil)
	case "/api/team/members":
		return l.member(w, r, "members", nil)
	case "/api/team/search":
		return l.member(w, r, "search", map[string]string{"query": r.URL.RawQuery})
	case "/api/team/channels":
		return l.member(w, r, "channels", nil)
	case "/api/team/policy":
		return l.member(w, r, "policy", nil)
	}
	if id, ok := segment(p, "/api/team/channels/", "/messages"); ok {
		return l.member(w, r, "messages", map[string]string{"id": id})
	}
	if name, ok := segment(p, "/api/team/files/", ""); ok {
		if team.FileDeferred(r) {
			return false
		}
		return l.member(w, r, "file", map[string]string{"name": name})
	}
	if l.rt.goReads() && noRoute(p) {
		// The listener app's last middleware.
		sendError(w, r, 404, "Not found")
		return true
	}
	return false
}

// noRoute: no listener route can match p under Express's rules (paths
// match case-insensitively, with an optional trailing slash, on the raw
// path): it is outside /api/team, /, /invite and /ws, with no escape.
func noRoute(p string) bool {
	if p == "" || strings.ContainsAny(p, "%\\") || strings.Trim(p, "/") == "" {
		return false
	}
	lp := strings.ToLower(p)
	for _, pre := range []string{"/api", "/invite", "/ws"} {
		if strings.HasPrefix(lp, pre) {
			return false
		}
	}
	return !strings.HasPrefix(lp, "//")
}

func (l *listener) teamName(r *http.Request) (string, bool) {
	if l.rt.goReads() {
		if name, err := l.rt.teamName(r.Context()); err == nil {
			return name, true
		}
	}
	b := jsonx.NewObject()
	b.Set("op", "view")
	b.Set("what", "name")
	out, err := l.rt.call(r.Context(), b)
	if err != nil {
		return "", false
	}
	name, ok := out.Val("teamName").(string)
	return name, ok
}

func (l *listener) invite(w http.ResponseWriter, r *http.Request) bool {
	name, ok := l.teamName(r)
	if !ok {
		return false
	}
	h := w.Header()
	listenerCommon(h)
	h.Set("Cache-Control", "no-store")
	team.SendBody(w, r, 200, "text/html; charset=utf-8", []byte(invitePage(name)))
	return true
}

func (l *listener) ping(w http.ResponseWriter, r *http.Request) bool {
	name, ok := l.teamName(r)
	if !ok {
		return false
	}
	o := jsonx.NewObject()
	o.Set("ok", true)
	o.Set("team", name)
	o.Set("version", float64(1))
	sendJSON(w, r, 200, o)
	return true
}

// member is an authed read: one bridge call authenticates the bearer
// token, touches the member and reads the view (readTeamListenerForGo).
func (l *listener) member(w http.ResponseWriter, r *http.Request, what string, args map[string]string) bool {
	if (l.rt.goReads() && (what == "me" || what == "members" || what == "policy" || what == "file") || l.rt.viewInGo(what)) && l.memberGo(w, r, what, args) {
		return true
	}
	b := jsonx.NewObject()
	b.Set("op", "view")
	b.Set("what", what)
	if v := r.Header.Values("Authorization"); len(v) > 0 {
		b.Set("authorization", v[0])
	} else {
		b.Set("authorization", nil)
	}
	for k, v := range args {
		b.Set(k, v)
	}
	out, err := l.rt.call(r.Context(), b)
	if err != nil || out.Val("defer") == true {
		return false
	}
	m, has := out.Get("member")
	if !has {
		return false
	}
	if m == nil {
		sendError(w, r, 401, "Unauthorized")
		return true
	}
	if e, ok := jsonx.AsObject(out.Val("error")); ok {
		status, ok1 := e.Val("status").(float64)
		msg, ok2 := e.Val("message").(string)
		// Only the routes with a try/catch answer an error; the rest
		// throw into Express's final handler (Node's turn).
		if !ok1 || !ok2 || (what != "search" && what != "messages") || status != float64(int(status)) || status < 400 || status > 599 {
			return false
		}
		sendError(w, r, int(status), msg)
		return true
	}
	v, ok := out.Get("value")
	switch what {
	case "me":
		o := jsonx.NewObject()
		o.Set("member", m)
		copyKey(o, "teamName", out)
		sendJSON(w, r, 200, o)
		return true
	case "file":
		if !ok {
			return false
		}
		if v == nil {
			sendError(w, r, 404, "Not found")
			return true
		}
		file, isStr := v.(string)
		if !isStr {
			return false
		}
		return team.SendFile(w, r, file, listenerCommon) == nil
	}
	if !ok {
		return false
	}
	if what == "members" {
		sendJSON(w, r, 200, v)
		return true
	}
	key := map[string]string{"search": "results", "channels": "channels", "policy": "policy", "messages": "messages"}[what]
	o := jsonx.NewObject()
	o.Set(key, v)
	sendJSON(w, r, 200, o)
	return true
}

// smallJSONLimit is the listener's express.json limit for everything but
// a submission (256kb).
const smallJSONLimit = 256 * 1024

// postBody is `req.body ?? {}` after the listener's express.json: {} for
// a request without a body, the object of a JSON one. ok=false (another
// type, invalid JSON, an array, over 256kb) leaves the request to Node,
// with the body still readable for the proxy.
func postBody(r *http.Request) (*jsonx.Object, bool) {
	if !hasBody(r) {
		return jsonx.NewObject(), true
	}
	body, over, err := httpx.ReadBody(r, smallJSONLimit)
	if err != nil {
		return nil, false
	}
	return httpx.JSONBody(r, body, over)
}

// sendOpError answers an op's thrown error as sendError(res, err) does.
// A status res.status() would refuse is not reproduced: the write already
// ran, so it is a plain 500 rather than a second try in Node.
func sendOpError(w http.ResponseWriter, r *http.Request, ev any) {
	e, isObj := jsonx.AsObject(ev)
	var status float64
	if isObj {
		status, _ = e.Val("status").(float64)
	}
	if status != float64(int(status)) || status < 100 || status > 999 {
		sendError(w, r, 500, "Internal Server Error")
		return
	}
	o := jsonx.NewObject()
	o.Set("error", e.Val("message"))
	sendJSON(w, r, int(status), o)
}

// join is POST /api/team/join: an invite redeemed by someone who has no
// token yet. Node redeems it (op join), the writer of the team tables.
func (l *listener) join(w http.ResponseWriter, r *http.Request) bool {
	b, ok := postBody(r)
	if !ok {
		return false
	}
	code, isStr := b.Val("code").(string)
	if !isStr || code == "" {
		sendError(w, r, 400, "code required")
		return true
	}
	in := jsonx.NewObject()
	in.Set("op", "join")
	in.Set("code", code)
	if name, isStr := b.Val("name").(string); isStr {
		in.Set("name", name)
	}
	copyKey(in, "avatar", b)
	if l.rt.goWrites() && l.joinGo(w, r, b, code) {
		return true
	}
	out, err := l.rt.call(r.Context(), in)
	if err != nil {
		return false
	}
	if ev, has := out.Get("error"); has {
		sendOpError(w, r, ev)
		return true
	}
	v, has := out.Get("value")
	if !has {
		return false
	}
	sendJSON(w, r, 200, v)
	return true
}

// updateMe is POST /api/team/me behind auth: a member's own name and
// avatar. Express parses the body before auth runs, so a body Node would
// refuse goes to Node whatever the token.
func (l *listener) updateMe(w http.ResponseWriter, r *http.Request) bool {
	b, ok := postBody(r)
	if !ok {
		return false
	}
	in := jsonx.NewObject()
	in.Set("op", "me")
	if v := r.Header.Values("Authorization"); len(v) > 0 {
		in.Set("authorization", v[0])
	} else {
		in.Set("authorization", nil)
	}
	if name, isStr := b.Val("name").(string); isStr && jsonx.TrimJS(name) != "" {
		v, ok := team.TrimSlice(name, 64)
		if !ok {
			return false
		}
		in.Set("name", v)
	}
	copyKey(in, "avatar", b)
	if l.rt.goWrites() {
		patch := jsonx.NewObject()
		copyKey(patch, "name", in)
		if v, has := b.Get("avatar"); has {
			patch.Set("avatar", cleanAvatar(v))
		}
		if l.updateMeGo(w, r, patch) {
			return true
		}
	}
	out, err := l.rt.call(r.Context(), in)
	if err != nil {
		return false
	}
	m, has := out.Get("member")
	if !has {
		return false
	}
	if m == nil {
		sendError(w, r, 401, "Unauthorized")
		return true
	}
	if ev, has := out.Get("error"); has {
		sendOpError(w, r, ev)
		return true
	}
	v, has := out.Get("value")
	if !has {
		return false
	}
	sendJSON(w, r, 200, v)
	return true
}

func copyKey(to *jsonx.Object, k string, from *jsonx.Object) {
	if v, ok := from.Get(k); ok {
		to.Set(k, v)
	}
}

// ---- /ws/team ---------------------------------------------------------------

// isUpgrade is when Node's http server emits 'upgrade': Connection names
// upgrade and an Upgrade header is present.
func isUpgrade(r *http.Request) bool {
	if r.Header.Get("Upgrade") == "" {
		return false
	}
	for _, v := range r.Header.Values("Connection") {
		for _, t := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(t), "upgrade") {
				return true
			}
		}
	}
	return false
}

// wsPathname is `new URL(req.url, 'http://team').pathname`: dot
// segments (also percent-encoded ones) resolve and backslashes are
// slashes; other escapes stay as sent.
func wsPathname(r *http.Request) string {
	p := rawPath(r)
	if p == "" {
		p = r.URL.EscapedPath()
	}
	p = strings.ReplaceAll(p, "\\", "/")
	segs := strings.Split(p, "/")[1:]
	var out []string
	for i, seg := range segs {
		last := i == len(segs)-1
		switch strings.ToLower(seg) {
		case ".", "%2e":
			if last {
				out = append(out, "")
			}
		case "..", ".%2e", "%2e.", "%2e%2e":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
			if last {
				out = append(out, "")
			}
		default:
			out = append(out, seg)
		}
	}
	return "/" + strings.Join(out, "/")
}

// destroy is socket.destroy() after writing prefix.
func destroy(w http.ResponseWriter, prefix string) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		panic(http.ErrAbortHandler)
	}
	c, _, err := hj.Hijack()
	if err != nil {
		return
	}
	if prefix != "" {
		_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		_, _ = c.Write([]byte(prefix))
	}
	_ = c.Close()
}

// firstProtocol is ws's default handleProtocols: the first one offered.
func firstProtocol(r *http.Request) []string {
	h := r.Header.Get("Sec-WebSocket-Protocol")
	if h == "" {
		return nil
	}
	first, _, _ := strings.Cut(h, ",")
	if first = strings.TrimSpace(first); first == "" {
		return nil
	}
	return []string{first}
}

func (l *listener) upgrade(w http.ResponseWriter, r *http.Request) {
	if wsPathname(r) != "/ws/team" {
		destroy(w, "")
		return
	}
	member, ok, err := l.wsAuth(r)
	if err != nil {
		destroy(w, "")
		return
	}
	if !ok {
		destroy(w, "HTTP/1.1 401 Unauthorized\r\n\r\n")
		return
	}
	id, _ := member.Val("id").(string)
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		Subprotocols:       firstProtocol(r),
		InsecureSkipVerify: true, // ws checks no Origin
		CompressionMode:    websocket.CompressionDisabled,
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(wsMaxPayload)
	s := newMemberSock(id, conn)
	l.mu.Lock()
	if l.stopped {
		l.mu.Unlock()
		_ = conn.Close(websocket.StatusGoingAway, "host stopping")
		return
	}
	l.socks = append(l.socks, s)
	l.mu.Unlock()
	go s.write()

	// sockets.set → membersChanged() (its broadcast reaches this socket
	// too) → team_hello.
	name, err := l.reportPresence()
	if err == nil {
		data := jsonx.NewObject()
		data.Set("member", member)
		data.Set("teamName", name)
		hello := jsonx.NewObject()
		hello.Set("type", "team_hello")
		hello.Set("data", data)
		hello.Set("team", true)
		s.enqueue(jsonx.Marshal(hello))
	} else {
		s.enqueueClose(websocket.StatusInternalError, "")
	}
	s.read()
	l.remove(s)
	_, _ = l.reportPresence()
}

// ---- one member socket ----------------------------------------------------

type sockItem struct {
	data   []byte
	close  bool
	code   websocket.StatusCode
	reason string
}

// memberSock is one member's /ws/team: an ordered writer (ws.send queues
// without bound) and a reader that sees the close.
type memberSock struct {
	id   string
	conn *websocket.Conn

	mu      sync.Mutex
	queue   []sockItem
	closing bool // readyState !== OPEN
	wake    chan struct{}
	done    chan struct{}
	ctx     context.Context
	cancel  context.CancelFunc
}

func newMemberSock(id string, conn *websocket.Conn) *memberSock {
	ctx, cancel := context.WithCancel(context.Background())
	return &memberSock{id: id, conn: conn, wake: make(chan struct{}, 1), done: make(chan struct{}), ctx: ctx, cancel: cancel}
}

// enqueue is ws.send(raw), skipped once the socket is not open.
func (s *memberSock) enqueue(data []byte) {
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return
	}
	s.queue = append(s.queue, sockItem{data: data})
	s.mu.Unlock()
	s.signal()
}

// enqueueClose is ws.close(code, reason): after what is already queued.
func (s *memberSock) enqueueClose(code websocket.StatusCode, reason string) {
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return
	}
	s.closing = true
	s.queue = append(s.queue, sockItem{close: true, code: code, reason: reason})
	s.mu.Unlock()
	s.signal()
}

func (s *memberSock) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *memberSock) write() {
	for {
		select {
		case <-s.wake:
		case <-s.done:
			return
		}
		for {
			s.mu.Lock()
			if len(s.queue) == 0 {
				s.mu.Unlock()
				break
			}
			it := s.queue[0]
			s.queue = s.queue[1:]
			s.mu.Unlock()
			if it.close {
				_ = s.conn.Close(it.code, it.reason)
				return
			}
			if err := s.conn.Write(s.ctx, websocket.MessageText, it.data); err != nil {
				_ = s.conn.CloseNow()
				return
			}
		}
	}
}

// read drains the socket (members send nothing the host reads) until it
// closes.
func (s *memberSock) read() {
	for {
		if _, _, err := s.conn.Read(context.Background()); err != nil {
			break
		}
	}
	s.mu.Lock()
	s.closing = true
	s.mu.Unlock()
	s.cancel()
	close(s.done)
}
