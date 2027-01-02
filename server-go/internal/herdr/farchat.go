package herdr

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// What another computer's chat says is asked of its own Alma: the page, what
// comes after it, and the pictures in it. This computer's copy of the
// session file (transcriptfor.go) holds less, no subagents, no reply still
// being written, no setting of the agent's, and some agents have none. It
// serves where that Alma can't be asked.

// farChatAgain is how often a stream from the copy looks whether the chat's
// own Alma answers. A var for the tests.
var farChatAgain = 30 * time.Second

const (
	// farLastWait bounds how long one computer holds up the last lines of
	// the others' chats.
	farLastWait = 10 * time.Second

	farImageMost  = 50 << 20
	farImageGone  = time.Minute     // no computer has it
	farImageRetry = 5 * time.Second // one that may have it didn't answer
)

// farUnseen is an Alma's error for a chat it doesn't list: it runs with
// another herdr-core than the one the chat is in.
const farUnseen = "pane_not_found"

// farPageMends is what this computer knows better of a chat page.
func (s *Service) farPageMends(pane string, page *jsonx.Object) {
	s.Runtime.farQueue(pane, page.Val("queued"))
}

// farQueue mends the messages waiting in a chat there, as its own Alma tells
// them, by what was sent to it from here: an image's path, and the end of a
// line that agy cut. That says which can be taken back here (queue_take.go).
func (rt *Runtime) farQueue(pane string, queued any) {
	q := objsIn(queued)
	asked := rt.agyQueue.askedOf(pane)
	if len(q) == 0 || len(asked) == 0 || slices.ContainsFunc(q, func(m *jsonx.Object) bool { return m.Val("editable") == true }) {
		return
	}
	texts := make([]string, len(q))
	for i, m := range q {
		texts[i] = strOf(m.Val("text"))
	}
	if strings.HasPrefix(strOf(q[0].Val("id")), "codex-queued-") {
		return // none can be taken back, and the chat there has it whole
	}
	ok := false
	if strings.HasPrefix(strOf(q[0].Val("id")), "agy-queued-") {
		// Without the key they are on their way in, or there is a draft.
		ok = q[len(q)-1].Has("send_keys")
		used := make([]bool, len(asked))
		for i, text := range texts {
			row := text
			if start, cut := strings.CutSuffix(text, "…"); cut {
				row = start + "..."
			}
			whole, is := agyQueuedText(row, asked, used)
			if is {
				q[i].Set("text", whole)
			}
			ok = ok && is && !strings.HasPrefix(whole, "<hc")
		}
	} else {
		_, ok = imagesNamed(texts, asked)
	}
	if ok {
		for _, m := range q {
			m.Set("editable", true)
		}
	}
}

// farChat is a chat stream of the computer the chat is on.
type farChat struct {
	ln *farSocketLine
	id string
	h  *farSocketHere
}

// farChatOn is the computer a chat is on and its id there, "" for one of
// this computer.
func (s *Service) farChatOn(pane string) (machine, own string) {
	if s.Runtime.Router == nil {
		return "", ""
	}
	address := s.Runtime.Router.elsewhere(normalizePaneRef(pane))
	if address == "" {
		return "", ""
	}
	machine = MachineOf(address)
	return machine, coreID(strings.TrimPrefix(address, machine+"/"))
}

// farChatOpen follows the chat own on machine from there on.
func (s *Service) farChatOpen(ctx context.Context, machine, own, from string) (*farChat, *FarError) {
	ln := s.Runtime.farSockets().line(machine)
	if e := ln.far.held(machine); e != nil {
		return nil, e
	}
	q := url.Values{"pane": {own}}
	if from != "" {
		q.Set("from", from)
	}
	f := &farChat{ln: ln, id: farTag()}
	h, e := ln.open(ctx, f.id, "/ws/herdr/chat?"+q.Encode())
	if e != nil {
		return nil, e
	}
	f.h = h
	ln.ask()
	return f, nil
}

// relay gives the stream on to conn until either side ends it. false: that
// Alma doesn't know the chat, and nothing was sent.
func (f *farChat) relay(ctx context.Context, s *Service, pane string, conn ChatConn) bool {
	defer f.ln.drop(f.id)
	pane = normalizePaneRef(pane)
	r := s.Runtime
	// For what this Alma itself has to say in the stream (step_summaries.go).
	c := &ChatStream{s: s, r: r, pane: pane, send: func(m *jsonx.Object) { conn.Send(jsonx.Marshal(m)) }}
	if at, _ := c.paneSessionNow(); at != nil {
		c.sessionID, _ = at.(string)
	}
	c.release = r.Use.Viewing(pane)
	s.registerChatStream(c)
	defer c.Stop()
	said := false
	end := func(last farFrame) bool {
		if !said && last.Close == 4404 && last.Reason == farUnseen {
			return false
		}
		switch code := websocket.StatusCode(last.Close); code {
		case 0, websocket.StatusNoStatusRcvd, websocket.StatusAbnormalClosure, websocket.StatusTLSHandshake:
			// These can't be sent on. The client opens the stream again.
			conn.Close(int(websocket.StatusServiceRestart), "The other computer went away")
		default:
			conn.Close(last.Close, last.Reason)
		}
		return true
	}
	for {
		select {
		case <-ctx.Done():
			f.ln.put(farFrame{ID: f.id, Close: int(websocket.StatusGoingAway)})
			return true
		case m := <-f.h.in:
			if m.Close != 0 {
				return end(m)
			}
			if m.Text == nil {
				continue
			}
			said = true
			msg := s.Runtime.farChatSays(pane, *m.Text)
			c.mu.Lock()
			if !c.stopped {
				conn.Send(msg)
			}
			c.mu.Unlock()
		case <-f.h.done:
			return end(f.h.end)
		}
	}
}

// farChatSays is a message of the chat's own Alma as a client here gets it.
func (rt *Runtime) farChatSays(pane, text string) []byte {
	if strings.HasPrefix(text, `{"type":"queued"`) {
		if v, err := jsonx.Parse([]byte(text)); err == nil {
			if o := objOf(v); o != nil {
				rt.farQueue(pane, o.Val("queued"))
				return jsonx.Marshal(o)
			}
		}
	}
	return []byte(text)
}

// farChatBack tells back once machine's Alma answers. An older one may have
// been updated meanwhile: whether its chats can be followed is asked then.
func (s *Service) farChatBack(ctx context.Context, machine string, back chan<- struct{}) {
	t := time.NewTicker(farChatAgain)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		a, e := s.Runtime.farAlmas().Ask(ctx, machine, FarRequest{Method: http.MethodGet, Path: "/api/health", Polled: true})
		if e != nil {
			continue
		}
		a.Body.Close()
		if a.Status == http.StatusOK {
			select {
			case back <- struct{}{}:
			case <-ctx.Done():
			}
			return
		}
	}
}

// farLasts is the last lines of the chats among panes that are on other
// computers, by this computer's ids, as each one's own Alma has them. A chat
// whose Alma can't be asked isn't in it.
func (s *Service) farLasts(ctx context.Context, panes []string) map[string]any {
	if s.Runtime == nil || s.Runtime.Router == nil {
		return nil
	}
	by := map[string][]string{} // by computer, this computer's ids
	owns := map[string]string{}
	for _, pane := range panes {
		if machine, own := s.farChatOn(pane); machine != "" && owns[pane] == "" {
			by[machine], owns[pane] = append(by[machine], pane), own
		}
	}
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		out = map[string]any{}
	)
	for machine, panes := range by {
		wg.Go(func() {
			ask := make([]string, len(panes))
			for i, pane := range panes {
				ask[i] = owns[pane]
			}
			body, err := json.Marshal(map[string]any{"panes": ask})
			if err != nil {
				return
			}
			a, e := s.Runtime.farAlmas().Ask(ctx, machine, FarRequest{
				Method: http.MethodPost, Path: "/api/herdr/chat/last", Body: body, Polled: true, Timeout: farLastWait,
				Header: http.Header{"Content-Type": {"application/json"}},
			})
			if e != nil {
				return
			}
			o := a.JSON()
			if a.Status != http.StatusOK || o == nil {
				return
			}
			last := objOf(o.Val("last"))
			mu.Lock()
			defer mu.Unlock()
			for i, pane := range panes {
				if last != nil && last.Has(ask[i]) {
					out[pane] = last.Val(ask[i])
				}
			}
		})
	}
	wg.Wait()
	return out
}

// farImages is the pictures of other computers' chats that were looked for.
type farImages struct {
	mu     sync.Mutex
	asking map[string]chan struct{}
	missed map[string]time.Time // until when
}

// farImage puts a picture this computer hasn't got in file, from the
// computer that has it. A chat's page names its pictures by what is in
// them, and nothing says which computer the page came from.
func (s *Service) farImage(ctx context.Context, name, file string) bool {
	if s.Runtime == nil {
		return false
	}
	f := &s.farImages
	for {
		f.mu.Lock()
		if time.Now().Before(f.missed[name]) {
			f.mu.Unlock()
			return false
		}
		wait := f.asking[name]
		if wait == nil {
			break
		}
		f.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return false
		}
		if _, err := os.Stat(file); err == nil {
			return true
		}
	}
	done := make(chan struct{})
	if f.asking == nil {
		f.asking, f.missed = map[string]chan struct{}{}, map[string]time.Time{}
	}
	f.asking[name] = done
	f.mu.Unlock()

	// Not the client's context: it may have scrolled on, and come back.
	got, sure := s.farImageFrom(context.WithoutCancel(ctx), name, file)

	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.asking, name)
	close(done)
	now := time.Now()
	for k, until := range f.missed {
		if now.After(until) {
			delete(f.missed, k)
		}
	}
	if !got {
		f.missed[name] = now.Add(farImageRetry)
		if sure {
			f.missed[name] = now.Add(farImageGone)
		}
	}
	return got
}

// farImageFrom asks every computer at once; sure is whether all of them said
// they haven't got it.
func (s *Service) farImageFrom(ctx context.Context, name, file string) (got, sure bool) {
	machines := s.Runtime.farMerges().machines(ctx)
	type said struct {
		b    []byte
		sure bool
	}
	all := make(chan said, len(machines))
	for _, machine := range machines {
		go func() {
			a, e := s.Runtime.farAlmas().Ask(ctx, machine, FarRequest{Method: http.MethodGet, Path: "/api/herdr/image/" + name, Polled: true})
			if e != nil {
				all <- said{}
				return
			}
			defer a.Body.Close()
			if a.Status != http.StatusOK {
				all <- said{sure: a.Status == http.StatusNotFound}
				return
			}
			b, err := io.ReadAll(io.LimitReader(a.Body, farImageMost+1))
			if err != nil || !farImageIs(name, b) {
				b = nil
			}
			all <- said{b: b}
		}()
	}
	sure = true
	for range machines {
		a := <-all
		if a.b != nil && farImageKeep(file, a.b) == nil {
			return true, true
		}
		sure = sure && a.sure
	}
	return false, sure
}

// farImageIs is whether b is the picture that has the name: one is named by
// its bytes, or by their base64 in the transcript (ImageStore).
func farImageIs(name string, b []byte) bool {
	want, _, _ := strings.Cut(name, ".")
	if len(b) == 0 || len(b) > farImageMost {
		return false
	}
	is := func(b []byte) bool {
		sum := sha256.Sum256(b)
		return hex.EncodeToString(sum[:])[:32] == want
	}
	return is(b) || is([]byte(base64.StdEncoding.EncodeToString(b))) || is([]byte(base64.RawStdEncoding.EncodeToString(b)))
}

// farImageKeep writes b as file, whole or not at all.
func farImageKeep(file string, b []byte) error {
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	t, err := os.CreateTemp(dir, ".far-*")
	if err != nil {
		return err
	}
	_, err = t.Write(b)
	err = cmp.Or(err, t.Close())
	if err == nil {
		err = os.Rename(t.Name(), file)
	}
	if err != nil {
		_ = os.Remove(t.Name())
	}
	return err
}
