package herdr

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/toolgroupsummary"
)

// What waits in a chat there, by what was sent to it from here.
func TestFarQueue(t *testing.T) {
	const up = "/there/uploads/a.png"
	for name, c := range map[string]struct {
		asked       []string
		queue, want string
	}{
		"the owner knows": {[]string{"other"},
			`[{"id":"1","text":"x","editable":true}]`, `[{"id":"1","text":"x","editable":true}]`},
		"an image sent from here": {[]string{up + " look"},
			`[{"id":"1","text":"and"},{"id":"2","text":"[Image #1] look"}]`,
			`[{"id":"1","text":"and","editable":true},{"id":"2","text":"[Image #1] look","editable":true}]`},
		"an image from elsewhere": {[]string{"look"},
			`[{"id":"2","text":"[Image #1] look"}]`, `[{"id":"2","text":"[Image #1] look"}]`},
		"nothing sent from here": {nil,
			`[{"id":"agy-queued-1","text":"a long…","send_keys":["ctrl+s"]}]`, `[{"id":"agy-queued-1","text":"a long…","send_keys":["ctrl+s"]}]`},
		"agy cut a line": {[]string{"a long  line\nof words"},
			`[{"id":"agy-queued-1","text":"a long…"},{"id":"agy-queued-2","text":"short","send_keys":["ctrl+s"]}]`,
			`[{"id":"agy-queued-1","text":"a long  line\nof words","editable":true},{"id":"agy-queued-2","text":"short","send_keys":["ctrl+s"],"editable":true}]`},
		"agy cut one of another's too": {[]string{"a long line of words"},
			`[{"id":"agy-queued-1","text":"a long…"},{"id":"agy-queued-2","text":"else…","send_keys":["ctrl+s"]}]`,
			`[{"id":"agy-queued-1","text":"a long line of words"},{"id":"agy-queued-2","text":"else…","send_keys":["ctrl+s"]}]`},
		"agy is taking them": {[]string{"a long line of words"},
			`[{"id":"agy-queued-1","text":"a long…"}]`, `[{"id":"agy-queued-1","text":"a long line of words"}]`},
		"another agent's note": {[]string{"a long line of words", "<hc from=1> hello there"},
			`[{"id":"agy-queued-1","text":"<hc from=1> hello…"},{"id":"agy-queued-2","text":"a long…","send_keys":["ctrl+s"]}]`,
			`[{"id":"agy-queued-1","text":"<hc from=1> hello there"},{"id":"agy-queued-2","text":"a long line of words","send_keys":["ctrl+s"]}]`},
	} {
		rt := &Runtime{}
		for _, text := range c.asked {
			rt.agyQueue.prompted("hc:box/t1", text, 1)
		}
		q, err := jsonx.Parse([]byte(c.queue))
		if err != nil {
			t.Fatal(err)
		}
		if rt.farQueue("hc:box/t1", q); jsonx.MarshalString(q) != c.want {
			t.Errorf("%s\ngot  %s\nwant %s", name, jsonx.MarshalString(q), c.want)
		}
		// The same in a stream.
		got := string(rt.farChatSays("hc:box/t1", `{"type":"queued","queued":`+c.queue+`}`))
		if got != `{"type":"queued","queued":`+c.want+`}` {
			t.Errorf("%s in a stream: %s", name, got)
		}
	}
	rt := &Runtime{}
	for _, text := range []string{`{"type":"items", "items":[1.50]}`, `{"type":"queued","queued":null}`, `{"type":"queued"`} {
		if got := string(rt.farChatSays("hc:box/t1", text)); got != text {
			t.Error(text, "became", got)
		}
	}
}

// A chat's page is its owner's, mended by what this computer sent.
func TestFarChatPage(t *testing.T) {
	d := newFarDesk(t)
	d.s.Runtime.agyQueue.prompted("hc:box/t1", "/there/uploads/a.png look", 1)
	d.box.says(200, `{"page":{"items":[]},"home":"/Users/there","queued":[{"id":"1","text":"[Image #1] look"}]}`)
	w := d.do(http.MethodGet, "/api/herdr/chat?pane=herdr:hc:box/t1&limit=5", "")
	if !strings.Contains(w.Body.String(), `"home":"/Users/there","queued":[{"id":"1","text":"[Image #1] look","editable":true}]`) {
		t.Fatal(w.Body)
	}
	if asked := d.box.was(); len(asked) != 1 || asked[0].uri != "/api/herdr/chat?limit=5&pane=hc%3At1" {
		t.Fatal(asked)
	}

	// The record is named by its path there only to who can open it.
	d.do(http.MethodGet, "/api/herdr/chat/context?pane=hc:box/t1&files=1", "")
	if asked := d.box.was(); len(asked) != 1 || asked[0].uri != "/api/herdr/chat/context?pane=hc%3At1" {
		t.Fatal(asked)
	}
	d.do(http.MethodGet, "/api/herdr/chat/context?pane=hc:t1&files=1", "")
	if here := d.wasHere(); len(here) != 1 || !strings.Contains(here[0], "files=1") {
		t.Fatal(here)
	}

	// An Alma that runs with another herdr-core than the chat's.
	d.box.says(404, `{"error":{"code":"pane_not_found","message":"no such pane"}}`)
	if d.do(http.MethodGet, "/api/herdr/chat?pane=hc:box/t1", ""); len(d.wasHere()) != 1 {
		t.Fatal("the copy wasn't read")
	}
	if w = d.do(http.MethodPost, "/api/herdr/rewind", `{"pane":"hc:box/t1"}`); w.Code != 404 || len(d.wasHere()) != 0 || !strings.Contains(w.Body.String(), `"no such pane"`) {
		t.Fatal(w.Code, w.Body)
	}
	// One with a chat it can't read says so.
	d.box.says(404, `{"error":{"code":"no_agent_session","message":"x"}}`)
	if w = d.do(http.MethodGet, "/api/herdr/chat?pane=hc:box/t1", ""); w.Code != 404 || len(d.wasHere()) != 0 {
		t.Fatal(w.Code, w.Body)
	}
}

// farCopy has this computer's copy of box's chat hc:box/t1 be file.
func (d *farDesk) farCopy(file string) {
	d.t.Helper()
	rt := d.s.Runtime
	rt.Use, rt.o.Now = &PaneUse{}, func() float64 { return float64(time.Now().UnixMilli()) }
	rt.Images = &herdrtranscript.ImageStore{Dir: d.t.TempDir()}
	rt.Transcripts = NewPaneTranscripts(PaneTranscriptsOptions{
		PaneSession: rt.PaneSession,
		Remote: func(id string) string {
			address, _ := strings.CutPrefix(id, "hc:")
			if !strings.Contains(address, "/") {
				return ""
			}
			return address
		},
		RemoteTranscript: func(string, string, string) (string, string, error) {
			if file == "" {
				return "", "", ErrRemoteUnavailable
			}
			return file, "/Users/copied", nil
		},
		Home:   d.t.TempDir(),
		Getenv: func(string) string { return "" },
	})
	d.s.Transcript = func(_ context.Context, pane string) (string, string, string, string, bool, error) {
		rt.Transcripts.Prepare(pane)
		f := rt.Transcripts.For(pane)
		return f.Path, f.Format, f.SessionID, f.Code, true, nil
	}
	d.s.chat.models = &herdrtranscript.ModelReader{Alive: func(int) bool { return false }, Now: time.Now}
}

const farChatSnapshot = `{"workspaces":[{"workspace_id":"hc:box/w1","label":"app","folder":"/there/app","machine":"box"}],
	"tabs":[{"tab_id":"hc:new-box/t1","workspace_id":"hc:box/w1"}],
	"panes":[{"pane_id":"hc:box/t1","tab_id":"hc:new-box/t1","workspace_id":"hc:box/w1","agent":"claude",
		"agent_session":{"agent":"claude","kind":"id","value":"sess-1"}}]}`

func farChatFile(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "sess-1.jsonl")
	write(t, file, b83Claude)
	return file
}

// The copy's page shortens paths by the home folder of the chat's computer.
func TestFarChatCopyHome(t *testing.T) {
	d := newFarDeskOn(t, farChatSnapshot)
	d.farCopy(farChatFile(t))
	w := httptest.NewRecorder()
	if err := d.s.chatPage(w, httptest.NewRequest(http.MethodGet, "/api/herdr/chat?pane=hc:box/t1", nil), nil, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(w.Body.String(), `"home":"/Users/copied"`) {
		t.Fatal(w.Body)
	}
}

// farTalk is a client's end of a chat stream.
type farTalk struct {
	mu     sync.Mutex
	got    []string
	code   int
	reason string
}

func (c *farTalk) Send(b []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.got = append(c.got, string(b))
}

func (c *farTalk) Close(code int, reason string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.code == 0 {
		c.code, c.reason = code, reason
	}
}

func (c *farTalk) said(what string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, m := range c.got {
		if strings.Contains(m, what) {
			n++
		}
	}
	return n
}

func (c *farTalk) closed() (int, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.code, c.reason
}

// talk has a client follow pane; end is the client leaving, and waits for
// the stream to be done.
func (p *farPair) talk(pane, from string) (c *farTalk, end func()) {
	c = &farTalk{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.s.ServeChat(ctx, pane, from, c)
	}()
	end = func() {
		p.t.Helper()
		cancel()
		select {
		case <-done:
		case <-time.After(40 * time.Second):
			p.t.Fatal("the stream didn't end")
		}
	}
	p.t.Cleanup(end)
	return c, end
}

func (p *farPair) chats() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.socks...)
}

// A chat there is followed there, and what this Alma has to say in it goes
// between.
func TestFarChatStream(t *testing.T) {
	p := newFarPairOn(t, farChatSnapshot)
	p.farCopy("")
	p.s.Runtime.agyQueue.prompted("hc:box/t1", "/there/uploads/a.png look", 1)
	left := make(chan websocket.StatusCode, 2)
	says := make(chan string)
	p.chat = func(c *websocket.Conn, r *http.Request) {
		_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"tick","end":120}`))
		_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"queued","queued":[{"id":"1","text":"[Image #1] look"}]}`))
		over := make(chan struct{})
		go func() {
			for {
				select {
				case <-over:
					return
				case text := <-says:
					switch text {
					case "bye":
						_ = c.Close(1000, "session changed")
						return
					case "bye without a code":
						_ = c.Close(websocket.StatusNoStatusRcvd, "")
						return
					}
					_ = c.Write(r.Context(), websocket.MessageText, []byte(text))
				}
			}
		}()
		_, _, err := c.Read(r.Context())
		close(over)
		left <- websocket.CloseStatus(err)
	}
	c, end := p.talk("herdr:hc:box/t1", "120")
	farUntil(t, "no queue", func() bool { return c.said(`"queued"`) == 1 })
	if c.said(`{"type":"tick","end":120}`) != 1 || c.said(`"editable":true`) != 1 {
		t.Fatal(c.got)
	}
	if u, _ := url.Parse(p.chats()[0]); u.Path != "/ws/herdr/chat" || u.Query().Encode() != "from=120&pane=hc%3At1" {
		t.Fatal(p.chats())
	}
	if !p.s.Runtime.Use.Viewed("hc:box/t1") {
		t.Fatal("the chat isn't on a client")
	}
	p.s.BroadcastStepSummary("hc:box/t1", "sess-1", "seg", &toolgroupsummary.SummaryText{En: "Looked"})
	p.s.BroadcastStepSummary("hc:box/t2", "sess-2", "other", &toolgroupsummary.SummaryText{En: "Looked"})
	farUntil(t, "no summary", func() bool { return c.said(`"seg"`) == 1 })
	if c.said(`"other"`) != 0 {
		t.Fatal(c.got)
	}
	says <- `{"type":"items","items":[],"end":130}`
	farUntil(t, "no items", func() bool { return c.said(`"end":130`) == 1 })

	// The client leaves.
	end()
	select {
	case code := <-left:
		if code != websocket.StatusGoingAway {
			t.Fatal(code)
		}
	case <-time.After(40 * time.Second):
		t.Fatal("box still follows")
	}
	if p.s.Runtime.Use.Viewed("hc:box/t1") || len(p.s.chatStreams) != 0 {
		t.Fatal("the stream is still there")
	}

	// The owner ends it.
	c, _ = p.talk("hc:box/t1", "")
	farUntil(t, "no tick", func() bool { return c.said(`"tick"`) == 1 })
	says <- "bye"
	farUntil(t, "not ended", func() bool { code, _ := c.closed(); return code != 0 })
	if code, reason := c.closed(); code != 1000 || reason != "session changed" {
		t.Fatal(code, reason)
	}

	// Without a code, which can't be sent on. The client gets one it opens
	// the stream again for.
	c, _ = p.talk("hc:box/t1", "")
	farUntil(t, "no tick", func() bool { return c.said(`"tick"`) == 1 })
	says <- "bye without a code"
	farUntil(t, "not ended", func() bool { code, _ := c.closed(); return code != 0 })
	if code, _ := c.closed(); code != int(websocket.StatusServiceRestart) {
		t.Fatal(code)
	}
}

// A chat its owner can't read is that, and one it doesn't list is read from
// the copy.
func TestFarChatStreamRefused(t *testing.T) {
	p := newFarPairOn(t, farChatSnapshot)
	p.farCopy(farChatFile(t))
	reason := "no_agent_session"
	p.chat = func(c *websocket.Conn, _ *http.Request) { _ = c.Close(4404, reason) }
	c, _ := p.talk("hc:box/t1", "")
	farUntil(t, "not ended", func() bool { code, _ := c.closed(); return code != 0 })
	if code, why := c.closed(); code != 4404 || why != reason || len(c.got) != 0 {
		t.Fatal(code, why, c.got)
	}
	p.set(func() { reason = farUnseen })
	c, _ = p.talk("hc:box/t1", "")
	farUntil(t, "the copy isn't followed", func() bool { return c.said(`"tick"`) == 1 })
	if code, _ := c.closed(); code != 0 {
		t.Fatal(code)
	}
	// Closed while it is followed: the client has the owner's chat, which the
	// copy may be behind. It opens the stream again.
	p.set(func() {
		p.chat = func(c *websocket.Conn, r *http.Request) {
			_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"tick","end":9999}`))
			_ = c.Close(4404, farUnseen)
		}
	})
	c, _ = p.talk("hc:box/t1", "")
	farUntil(t, "not ended", func() bool { code, _ := c.closed(); return code != 0 })
	if code, why := c.closed(); code != 4404 || why != farUnseen || c.said(`"tick"`) != 1 {
		t.Fatal(code, why, c.got)
	}
}

// While the owner can't be asked the copy is followed, and the owner again
// from where the copy was once it can.
func TestFarChatStreamBack(t *testing.T) {
	was := farChatAgain
	farChatAgain = 20 * time.Millisecond
	t.Cleanup(func() { farChatAgain = was })
	p := newFarPairOn(t, farChatSnapshot)
	file := farChatFile(t)
	size := sizeOf(t, file)
	p.farCopy(file)
	p.chat = func(c *websocket.Conn, r *http.Request) {
		_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"tick","end":9999}`))
		_, _, _ = c.Read(r.Context())
	}
	p.box.set(func() { p.box.down = true })
	c, _ := p.talk("hc:box/t1", size)
	farUntil(t, "the copy isn't followed", func() bool { return c.said(`"end":`+size) >= 1 })
	if len(p.chats()) != 0 {
		t.Fatal(p.chats())
	}
	// It answers, but the line breaks when the stream is opened: once more.
	broke := false
	p.box.set(func() {
		p.box.down, p.box.at = false, p.box.at.Add(farAlmaRetryMost)
		p.box.loses = func(line string) bool {
			if broke || !strings.Contains(line, farSocketsPath+"open") {
				return false
			}
			broke, p.box.at = true, p.box.at.Add(farAlmaRetryMost)
			return true
		}
	})
	farUntil(t, "the owner isn't followed", func() bool { return c.said(`"end":9999`) == 1 })
	p.box.set(func() {
		if !broke {
			t.Error("the line never broke")
		}
	})
	for _, uri := range p.chats() {
		if u, _ := url.Parse(uri); u.Query().Get("from") != size {
			t.Fatal(p.chats())
		}
	}
	if code, _ := c.closed(); code != 0 {
		t.Fatal(code)
	}
}

// A chat whose Alma there is too old to be followed is shown from the copy, at
// once, and followed there when that Alma has been updated.
func TestFarChatStreamOld(t *testing.T) {
	was := farChatAgain
	farChatAgain = 20 * time.Millisecond
	t.Cleanup(func() { farChatAgain = was })
	p := newFarPairOn(t, farChatSnapshot)
	file := farChatFile(t)
	size := sizeOf(t, file)
	p.farCopy(file)
	p.chat = func(c *websocket.Conn, r *http.Request) {
		_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"tick","end":9999}`))
		_, _, _ = c.Read(r.Context())
	}
	var now string
	p.box.set(func() { now, p.box.health = p.box.health, farOldHealth })
	c, _ := p.talk("hc:box/t1", "")
	farUntil(t, "the copy isn't followed", func() bool { return c.said(`"end":`+size) >= 1 })
	asked := func() (n int) { p.box.set(func() { n = p.box.execs }); return n }
	for before := asked(); asked() < before+3; time.Sleep(time.Millisecond) { // it was looked at again
	}
	if len(p.chats()) != 0 || c.said(`"end":9999`) != 0 {
		t.Fatal(p.chats())
	}
	p.box.set(func() { p.box.health = now })
	farUntil(t, "the owner isn't followed", func() bool { return c.said(`"end":9999`) == 1 })
	for _, uri := range p.chats() {
		if u, _ := url.Parse(uri); u.Query().Get("from") != size {
			t.Fatal(p.chats())
		}
	}
}

// The last lines of many chats are asked for once of each computer.
func TestFarChatLast(t *testing.T) {
	d := newFarDesk(t)
	copied := 0
	d.farCopy("")
	d.s.Transcript = func(_ context.Context, pane string) (string, string, string, string, bool, error) {
		if pane != "hc:t1" {
			copied++
		}
		return "", "", "", "pane_not_found", true, nil
	}
	ask := func() string {
		w := httptest.NewRecorder()
		body := `{"panes":["hc:t1","hc:box/t1","herdr:hc:box/t9","hc:box/t1"]}`
		r := httptest.NewRequest(http.MethodPost, "/api/herdr/chat/last", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if err := d.s.chatLast(w, r, []byte(body), false); err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(w.Body.String())
	}
	d.box.says(200, `{"last":{"hc:t1":{"id":"a","time":"2026-12-01T10:00:00.000Z"},"hc:t9":null}}`)
	if got := ask(); got != `{"last":{"hc:t1":null,"hc:box/t1":{"id":"a","time":"2026-12-01T10:00:00.000Z"},"herdr:hc:box/t9":null}}` {
		t.Fatal(got)
	}
	if asked := d.box.was(); copied != 0 || len(asked) != 1 || asked[0].method != http.MethodPost || asked[0].uri != "/api/herdr/chat/last" || asked[0].body != `{"panes":["hc:t1","hc:t9"]}` {
		t.Fatal(copied, asked)
	}
	// One it leaves out, and all of them once it is away, are the copy's.
	d.box.says(200, `{"last":{"hc:t9":null}}`)
	if ask(); copied != 1 {
		t.Fatal(copied)
	}
	d.box.set(func() { d.box.down = true })
	if ask(); copied != 3 {
		t.Fatal(copied)
	}
}

// A picture this computer hasn't got is the one that has it's.
func TestFarImage(t *testing.T) {
	d := newFarDesk(t)
	png := []byte("\x89PNG\r\n\x1a\n and more")
	name := func(b []byte) string {
		sum := sha256.Sum256(b)
		return hex.EncodeToString(sum[:])[:32] + ".png"
	}
	reg := router.New("")
	reg.Handle(http.MethodGet, "/api/herdr/image/:name", Group, false, d.s.image)
	get := func(name string, head ...string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r := d.request("/api/herdr/image/"+name, head...)
		if err := reg.Lookup(r).Handler(w, r, nil, false); err != nil {
			t.Error(err)
		}
		return w
	}
	d.box.says(200, string(png))
	for _, n := range []string{name(png), name([]byte(base64.StdEncoding.EncodeToString(png))), name([]byte(base64.RawStdEncoding.EncodeToString(png)))} {
		if w := get(n, farAsker, "1"); w.Code != 404 || len(d.box.was()) != 0 {
			t.Fatal("another computer's question was asked on", w.Code)
		}
		for range 2 {
			if w := get(n); w.Code != 200 || w.Body.String() != string(png) {
				t.Fatal(w.Code, w.Body)
			}
		}
		if asked := d.box.was(); len(asked) != 1 || asked[0].uri != "/api/herdr/image/"+n {
			t.Fatal(asked)
		}
	}
	// Bytes that aren't the ones named.
	if w := get(name([]byte("other"))); w.Code != 404 {
		t.Fatal(w.Code)
	}
	d.box.was()
	// One nobody has isn't asked for with every look.
	d.box.says(404, "")
	for range 3 {
		if w := get(name([]byte("none"))); w.Code != 404 {
			t.Fatal(w.Code)
		}
	}
	if asked := d.box.was(); len(asked) != 1 {
		t.Fatal(asked)
	}
	// One that a computer couldn't say about is looked for again soon.
	d.box.says(500, "")
	if w := get(name([]byte("unsure"))); w.Code != 404 {
		t.Fatal(w.Code)
	}
	until := func(b []byte) time.Duration { return time.Until(d.s.farImages.missed[name(b)]) }
	if none, unsure := until([]byte("none")), until([]byte("unsure")); unsure > farImageRetry || none <= farImageRetry {
		t.Fatal(none, unsure)
	}
	d.box.was()
	// One looked at twice at once is asked for once.
	big := []byte("\x89PNG\r\n\x1a\n big")
	came, let := make(chan struct{}, 2), make(chan struct{})
	d.box.set(func() {
		d.box.answer = func(w http.ResponseWriter, _ *http.Request) {
			came <- struct{}{}
			<-let
			_, _ = w.Write(big)
		}
	})
	codes := make(chan int, 2)
	look := func() { codes <- get(name(big)).Code }
	go look()
	select {
	case <-came:
	case <-time.After(40 * time.Second):
		t.Fatal("not asked")
	}
	go look()
	select {
	case <-came: // asked again, which was() has below
	case <-time.After(300 * time.Millisecond):
	}
	close(let)
	if a, b := <-codes, <-codes; a != 200 || b != 200 {
		t.Fatal(a, b)
	}
	if asked := d.box.was(); len(asked) != 1 {
		t.Fatal(asked)
	}
	kept, err := os.ReadDir(filepath.Join(d.s.dir(), "images"))
	if err != nil || len(kept) != 4 {
		t.Fatal(kept, err)
	}
}
