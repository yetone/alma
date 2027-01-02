package app

// A chat of another computer, whichever way this one reaches it: a paired
// computer's own list behind its tunnel (sel.Remote), or this list with the
// panes of a machine in Herdr Core's mesh among them (`hc machine add`,
// sel.Machine). Both show the same chat of the same computer, so both ask
// that computer's own Alma: its files, git, terminals, previews and browser.
//
// A paired computer's whole API is behind the tunnel's loopback proxy
// (bdRemoteBase). A machine's is behind the Alma server that has the machine
// in its mesh, under FarPrefix (server-go internal/herdr/farprefix.go),
// which carries each request over the line Herdr Core already has. One can be
// behind the other: a paired computer's list has its own machines.
//
// A machine may have no Alma, or one that isn't running. Its dock then only
// lists and reads (hd_machine_files.go), as it always did, and the whole one
// takes over once its Alma answers.

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

const (
	// hdFarPath is the server's route to a machine's own Alma, before the
	// machine's name (herdr.FarPrefix in server-go).
	hdFarPath = "/api/herdr/machine-alma/"
	// hdFarNoneKeep is how long a machine is taken to have no Alma, so that
	// going through its chats doesn't wait for the same answer each time.
	hdFarNoneKeep = time.Minute
	// hdFarAgain is how often a dock that only reads asks for the whole one.
	hdFarAgain = 15 * time.Second
)

// far is whether sel's chat runs on another computer.
func (sel *hdcSel) far() bool { return sel != nil && (sel.Remote || sel.Machine != "") }

// computer is the id of the other computer sel's chat runs on, "" for this
// one: a paired computer's, with "/" and the name of a machine of its mesh
// (host ids have no "/").
func (sel *hdcSel) computer() string {
	switch {
	case !sel.far():
		return ""
	case sel.Machine != "":
		return sel.HostID + "/" + sel.Machine
	}
	return sel.HostID
}

// hdPaneMachine is the machine of the mesh a pane of a list runs on
// ("hc:<machine>/<id>"), "" for the list's own computer.
func hdPaneMachine(pane string) string {
	if addr, ok := strings.CutPrefix(pane, "hc:"); ok {
		if machine, _, ok := strings.Cut(addr, "/"); ok {
			return machine
		}
	}
	return ""
}

// computerName is what that computer is called.
func (sel *hdcSel) computerName() string {
	switch {
	case sel.Machine != "":
		return sel.Machine
	case sel.HostName != "":
		return sel.HostName
	}
	return sel.HostID
}

// home is the home folder paths in sel's chat are against: this computer's
// tells nothing of another one's, where the chat's own folder does.
func (sel *hdcSel) home() string {
	if sel.far() {
		return rcInferHome(sel.Pane.Cwd)
	}
	return hdcHome()
}

// hdFarBase is the base of machine's own Alma API behind the server at via.
func hdFarBase(via, machine string) string {
	return via + hdFarPath + url.PathEscape(machine)
}

// artHdHostClient is the client for the computer whose list sel is in: nil
// for this one (a.client, looked up when used, as it changes on reconnect).
func (a *App) artHdHostClient(s *artState, sel *hdcSel) (*api.Client, error) {
	if !sel.Remote {
		if a.client == nil {
			return nil, errors.New("not connected")
		}
		return nil, nil
	}
	if c := s.hdClients[sel.HostID]; c != nil {
		return c, nil
	}
	base := bdRemoteBase(sel.HostID)
	if base == "" {
		return nil, errors.New("remote unavailable")
	}
	return s.hdClientFor(sel.HostID, base), nil
}

// artHdClient is the client for the computer sel's chat runs on, made once
// for each: nil for this one.
func (a *App) artHdClient(s *artState, sel *hdcSel) (*api.Client, error) {
	c, err := a.artHdHostClient(s, sel)
	if err != nil || sel.Machine == "" {
		return c, err
	}
	if c == nil {
		c = a.client
	}
	id, base := sel.computer(), hdFarBase(c.Base, sel.Machine)
	if m := s.hdClients[id]; m != nil && m.Base == base {
		return m, nil // else this computer's server moved since
	}
	hdFarLines.Store(id, base)
	return s.hdClientFor(id, base), nil
}

func (s *artState) hdClientFor(id, base string) *api.Client {
	c := api.NewClient(base)
	c.Remote = true
	if s.hdClients == nil {
		s.hdClients = map[string]*api.Client{}
	}
	s.hdClients[id] = c
	return c
}

// hdcOwnerURL is the way to an address on the server of the computer sel's
// chat runs on, for its routes outside herdr's (sel.Backend reaches a paired
// computer's herdr routes only); nil when it can't be reached, or not yet
// (hdFarHas).
func (a *App) hdcOwnerURL(sel *hdcSel) func(path string) string {
	c := a.hdcOwner(sel)
	if c == nil {
		return nil
	}
	return func(path string) string { return c.Base + path }
}

// hdcOwner is the client hdcOwnerURL's addresses are asked with.
func (a *App) hdcOwner(sel *hdcSel) *api.Client {
	if !sel.far() {
		return nil
	}
	s := a.artSFor(true)
	c, err := a.artHdClient(s, sel)
	if err != nil || c == nil || !a.hdFarHas(s, sel) {
		return nil
	}
	return c
}

// hdFarNoAlma is whether err says that a machine's own Alma can't be asked
// at all: there is none or it is too old, or the server that has the machine
// predates asking it.
func hdFarNoAlma(err error) bool {
	var he *api.Error
	if !errors.As(err, &he) {
		return false
	}
	switch he.Code {
	case "no_alma", "no_curl", "too_old":
		return true
	}
	switch he.Status {
	case http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return true
	case http.StatusNotFound:
		return he.Message == "Route not found" || strings.HasPrefix(he.Message, "404 ")
	}
	return false
}

// hdFarSeen is what is known of the Alma on a machine.
type hdFarSeen struct {
	has, none bool // neither: it was asked and didn't say
	asking    bool
	at        time.Time
	health    bool      // its /api/health was read: whether it has a desktop
	asked     time.Time // for that, last
}

// due is whether to ask it (hdFarAsk). One that answered something else, as
// a dock does by binding, has not said yet whether it has a desktop.
func (k *hdFarSeen) due() bool {
	switch {
	case k.asking || k.has && k.health:
		return false
	case k.has:
		return time.Since(k.asked) >= hdFarNoneKeep
	}
	return time.Since(k.at) >= hdFarNoneKeep
}

func (s *artState) hdFarOf(sel *hdcSel) *hdFarSeen {
	k := s.hdAlmas[sel.computer()]
	if k == nil {
		if s.hdAlmas == nil {
			s.hdAlmas = map[string]*hdFarSeen{}
		}
		k = &hdFarSeen{}
		s.hdAlmas[sel.computer()] = k
	}
	return k
}

// hdFarNone is whether sel's machine was just seen to have no Alma to ask.
func (s *artState) hdFarNone(sel *hdcSel) bool {
	if sel.Machine == "" {
		return false
	}
	k := s.hdFarOf(sel)
	return k.none && time.Since(k.at) < hdFarNoneKeep
}

// hdFarSaw is what an answer from sel's machine, or its error, says of the
// Alma there.
func (s *artState) hdFarSaw(sel *hdcSel, err error) {
	if sel.Machine == "" {
		return
	}
	k := s.hdFarOf(sel)
	k.at = time.Now()
	if k.has = err == nil; k.has {
		k.none = false
	} else {
		k.none = hdFarNoAlma(err)
	}
}

// hdFarHas is whether the computer sel's chat runs on has an Alma to ask. A
// machine is asked the first time, false until it has answered.
func (a *App) hdFarHas(s *artState, sel *hdcSel) bool {
	if sel.Machine == "" {
		return true
	}
	k := s.hdFarOf(sel)
	if k.due() {
		a.hdFarAsk(s, sel, func() {})
	}
	return k.has
}

// hdFarKnown runs then once it is known whether sel's machine has an Alma to
// ask (hdFarNone): at once unless it was never asked, or not for a while.
func (a *App) hdFarKnown(s *artState, sel *hdcSel, then func()) {
	if sel.Machine == "" || s.hdFarOf(sel).has || s.hdFarNone(sel) {
		then()
		return
	}
	a.hdFarAsk(s, sel, then)
}

func (a *App) hdFarAsk(s *artState, sel *hdcSel, then func()) {
	cl, err := a.artHdClient(s, sel)
	if err != nil || a.ctx == nil {
		then()
		return
	}
	k := s.hdFarOf(sel)
	k.asking, k.asked = true, time.Now()
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
		defer cancel()
		health, err := cl.ArtFetchBytes(ctx, cl.Base+"/api/health", 1<<20)
		a.update(func() {
			k.asking = false
			if err == nil {
				k.health = true
				a.hdFarDisplay(sel.computer(), health)
			}
			s.hdFarSaw(sel, err)
			then()
		})
	}()
}

// artHdReadOnly puts sel's folder on its machine in the dock: its files, the
// chat's own changes and the folder's git, where the machine's own Alma (far
// is the client for it) can't be asked for the whole one.
func (a *App) artHdReadOnly(s *artState, owner string, sel *hdcSel, far *api.Client) {
	s.hdErr = i18n.T("artifactsUi.hdUnavailable", "This chat's folder can't be opened from here.")
	host, err := a.artHdHostClient(s, sel)
	if err != nil {
		return
	}
	was := s.gitWS()
	if s.threadID != owner || s.wsID != "" {
		a.artWorkspaceLeft()
		s.threadID = owner
		s.wsID, s.wsPath, s.wsRemoteHostID = "", "", ""
		s.fileWrites, s.preview = nil, nil
		s.hdWritesSig = 0
	}
	s.client, s.hdSide = far, a.hdcSideOf(s, sel, far)
	a.hdMachBind(s, owner, sel, host)
	if s.gitWS() != was {
		s.git = nil
		s.gitp.leave(a, s)
	}
}

// artHdAskAgain is whether a dock that only reads (artHdReadOnly) is to ask
// for the whole one again.
func (s *artState) artHdAskAgain(owner string) bool {
	return s.hdMach != nil && s.hdMach.owner == owner && time.Since(s.bindTried) >= hdFarAgain
}

// hdcSideOf is the computer sel's paths are on, cl the client for it.
func (a *App) hdcSideOf(s *artState, sel *hdcSel, cl *api.Client) rcSide {
	sd := rcSide{remote: true, cl: cl, host: sel.computer(), name: sel.computerName(), machine: sel.Machine}
	if sel.Machine != "" {
		if c, err := a.artHdHostClient(s, sel); err == nil {
			if sd.via = c; c == nil {
				sd.via = a.client
			}
		}
	}
	return sd
}

// hdFarLines are the bases of the machines asked so far, by computer id, for
// what has no window at hand (rcNetOpenFn).
var hdFarLines sync.Map

// hdFarNetSocket opens /ws/net-tunnel?to=addr on the machine id's own Alma
// ("host/machine"): a connection made from there, as rcNetOpenFn makes one
// from a paired computer.
func hdFarNetSocket(id, addr string, h herdr.RemoteSocketHandlers) (hoNetSocket, error) {
	base, _ := hdFarLines.Load(id)
	b, _ := base.(string)
	if b == "" {
		return nil, errors.New("not connected")
	}
	s := newHdFarSocket()
	go s.run((&api.Client{Base: b}).WSURL("/ws/net-tunnel?to="+url.QueryEscape(addr)), h)
	return s, nil
}

// hdFarQueue is how much a socket holds to be sent before Send waits.
const hdFarQueue = 8 << 20

type hdFarFrame struct {
	text   bool
	data   []byte
	code   int // of a close, the last one; 0 for data
	reason string
}

// hdFarSocket is one such socket. What is sent before it opens waits, and
// what was sent before a Close still goes.
type hdFarSocket struct {
	ctx    context.Context // ends the dial, and a write that is stuck
	cancel context.CancelFunc

	mu      sync.Mutex
	cond    *sync.Cond
	out     []hdFarFrame
	size    int
	open    bool
	closing bool
	dead    bool
}

func newHdFarSocket() *hdFarSocket {
	s := &hdFarSocket{}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.cond = sync.NewCond(&s.mu)
	return s
}

func (s *hdFarSocket) Send(text bool, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.size >= hdFarQueue && !s.closing && !s.dead {
		s.cond.Wait()
	}
	if s.closing || s.dead {
		return net.ErrClosed
	}
	s.out = append(s.out, hdFarFrame{text: text, data: append([]byte(nil), data...)})
	s.size += len(data)
	s.cond.Broadcast()
	return nil
}

func (s *hdFarSocket) Close(code int, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing || s.dead {
		return
	}
	s.closing = true
	if code < 1000 {
		code = int(websocket.StatusNormalClosure)
	}
	s.out = append(s.out, hdFarFrame{code: code, reason: reason})
	s.cond.Broadcast()
	if !s.open {
		s.cancel()
		return
	}
	time.AfterFunc(10*time.Second, s.cancel)
}

// next is the next frame to send, once there is one.
func (s *hdFarSocket) next() (f hdFarFrame, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(s.out) == 0 && !s.dead {
		s.cond.Wait()
	}
	if s.dead {
		return f, false
	}
	f, s.out = s.out[0], s.out[1:]
	s.size -= len(f.data)
	s.cond.Broadcast()
	return f, true
}

func (s *hdFarSocket) die() {
	s.mu.Lock()
	s.dead, s.out = true, nil
	s.cond.Broadcast()
	s.mu.Unlock()
	s.cancel()
}

func (s *hdFarSocket) run(u string, h herdr.RemoteSocketHandlers) {
	defer s.die()
	closed := func(code int, reason string) {
		s.die()
		if h.OnClose != nil {
			h.OnClose(code, reason)
		}
	}
	dial, done := context.WithTimeout(s.ctx, 30*time.Second)
	conn, _, err := websocket.Dial(dial, u, nil)
	done()
	if err != nil {
		closed(4000, err.Error())
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(64 << 20)
	s.mu.Lock()
	s.open = true
	s.mu.Unlock()
	if h.OnOpen != nil {
		h.OnOpen()
	}
	go func() {
		for {
			f, ok := s.next()
			if !ok {
				return
			}
			if f.code != 0 {
				conn.Close(websocket.StatusCode(f.code), f.reason)
				return
			}
			t := websocket.MessageBinary
			if f.text {
				t = websocket.MessageText
			}
			if conn.Write(s.ctx, t, f.data) != nil {
				conn.CloseNow()
				return
			}
		}
	}()
	for {
		t, b, err := conn.Read(s.ctx)
		if err != nil {
			code, reason := 1006, err.Error()
			var ce websocket.CloseError
			if errors.As(err, &ce) {
				code, reason = int(ce.Code), ce.Reason
			}
			closed(code, reason)
			return
		}
		if h.OnMessage != nil {
			h.OnMessage(t == websocket.MessageText, b)
		}
	}
}
