package herdr

// Searching the chats' own words (content-search.ts and the service's
// searchChats): what the user and the agent said in each pane's session,
// for the agents lists' search. The text of each session file is kept
// until the file changes, so typing a query reads nothing.

import (
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf16"

	"golang.org/x/text/unicode/norm"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// messageCap is MESSAGE_CAP, in UTF-16 units.
const messageCap = 4000

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// Fold is fold: lower case, without accents, so "cafe" finds "Café".
func Fold(text string) string {
	if isASCII(text) {
		return strings.ToLower(text)
	}
	var b strings.Builder
	for _, r := range norm.NFD.String(text) {
		if !unicode.Is(unicode.M, r) {
			b.WriteRune(r)
		}
	}
	return strings.ToLower(b.String())
}

// u16 is a string as JS sees it, in UTF-16 units.
func u16(s string) []uint16 { return utf16.Encode([]rune(s)) }

// terms is fold(query).split(/\s+/).filter(Boolean).
func terms(query string) []string { return strings.FieldsFunc(Fold(query), jsonx.IsJSSpace) }

// ChatMessages is chatMessages: the user's and the agent's messages,
// oldest first, each on one line.
func ChatMessages(items []*herdrtranscript.Item) []string {
	out := []string{}
	for _, item := range items {
		if item == nil || (item.Kind != "user" && item.Kind != "assistant") || item.Text == "" {
			continue
		}
		line := strings.Join(strings.FieldsFunc(item.Text, jsonx.IsJSSpace), " ")
		if line == "" {
			continue
		}
		if u := u16(line); len(u) > messageCap {
			line = string(utf16.Decode(u[:messageCap]))
		}
		out = append(out, line)
	}
	return out
}

// snippetFromMatch is snippetFromMatch: the text around the first term.
// Folding keeps the length of most text; where it doesn't, the snippet
// starts at the message.
func snippetFromMatch(text, folded, first string, width int) string {
	t := u16(text)
	f := u16(folded)
	at := 0
	if len(f) == len(t) {
		at = indexU16(f, u16(first))
	}
	start := max(0, at-width/3)
	end := min(len(t), start+width)
	out := jsonx.TrimJS(string(utf16.Decode(t[start:end])))
	if start > 0 {
		out = "…" + out
	}
	if end < len(t) {
		out += "…"
	}
	return out
}

func indexU16(hay, needle []uint16) int {
outer:
	for i := 0; i+len(needle) <= len(hay); i++ {
		for j := range needle {
			if hay[i+j] != needle[j] {
				continue outer
			}
		}
		return i
	}
	return -1
}

func hasAll(folded string, ts []string) bool {
	for _, t := range ts {
		if !strings.Contains(folded, t) {
			return false
		}
	}
	return true
}

// FindInMessages is findInMessages: the newest message holding every word
// of the query, as a snippet around the first of them; ok false when no
// message does.
func FindInMessages(messages []string, query string, width int) (string, bool) {
	ts := terms(query)
	if len(ts) == 0 {
		return "", false
	}
	for i := len(messages) - 1; i >= 0; i-- {
		if folded := Fold(messages[i]); hasAll(folded, ts) {
			return snippetFromMatch(messages[i], folded, ts[0], width), true
		}
	}
	return "", false
}

// Said is what a query found in a chat.
type Said struct {
	Snippet string
	// Apart: no one message holds every word, the chat's messages do
	// between them.
	Apart bool
}

// saidObj is a hit as the routes answer it.
func saidObj(key string, id any, snippet any, apart bool) *jsonx.Object {
	o := obj(key, id, "snippet", snippet)
	if apart {
		o.Set("apart", true)
	}
	return o
}

// wordsApart is WordsApart: a query's words gathered from messages that
// don't hold them all. Each is taken from the first message given that has
// it, with the text around it.
type wordsApart struct {
	ts     []string
	width  int
	seen   []bool
	left   int
	pieces []string
}

func newWordsApart(ts []string, width int) *wordsApart {
	return &wordsApart{ts: ts, width: width, seen: make([]bool, len(ts)), left: len(ts)}
}

// add takes the words still missing that text has; folded is its Fold.
func (a *wordsApart) add(text, folded string) {
	for i, t := range a.ts {
		if a.seen[i] || !strings.Contains(folded, t) {
			continue
		}
		a.seen[i] = true
		a.left--
		// Shown already beside another word.
		if slices.ContainsFunc(a.pieces, func(p string) bool { return strings.Contains(Fold(p), t) }) {
			continue
		}
		a.pieces = append(a.pieces, snippetFromMatch(text, folded, t, max(a.width/len(a.ts), 2*len(u16(t)), 24)))
	}
}

// said is the pieces as one snippet, which shows every word; ok false while
// one is missing.
func (a *wordsApart) said() (Said, bool) {
	if a.left > 0 || len(a.pieces) == 0 {
		return Said{}, false
	}
	out := a.pieces[0]
	for _, p := range a.pieces[1:] {
		out = strings.TrimSuffix(out, "…") + " … " + strings.TrimPrefix(p, "…")
	}
	return Said{Snippet: out, Apart: true}, true
}

const maxChatTextFiles = 256

type indexedChat struct {
	mtime    int64
	size     int64
	messages []string
	joined   string // the messages folded, one after another with "\n" between
	ends     []int  // where message i ends in joined
	used     uint64
}

// folded is message i as Fold has it.
func (e *indexedChat) folded(i int) string {
	from := 0
	if i > 0 {
		from = e.ends[i-1] + 1
	}
	return e.joined[from:e.ends[i]]
}

// ChatTextIndex is ChatTextIndex: each session file's messages and their
// folded text, read again only when the file changed. All of it goes once
// nobody has searched for a while: tens of MB with many chats open.
type ChatTextIndex struct {
	mu    sync.Mutex
	seq   uint64
	files map[string]*indexedChat
	idle  *time.Timer
}

// chatTextIdle is how long the texts stay after the last search.
const chatTextIdle = 5 * time.Minute

func (x *ChatTextIndex) drop() {
	x.mu.Lock()
	x.files = nil
	x.mu.Unlock()
}

// usedLocked puts drop off.
func (x *ChatTextIndex) usedLocked() {
	if x.idle == nil {
		x.idle = time.AfterFunc(chatTextIdle, x.drop)
	} else {
		x.idle.Reset(chatTextIdle)
	}
}

func (x *ChatTextIndex) entry(path string, mtime, size int64, read func() ([]*herdrtranscript.Item, error)) (*indexedChat, error) {
	x.mu.Lock()
	x.usedLocked()
	had := x.files[path]
	if had != nil && had.mtime == mtime && had.size == size {
		x.seq++
		had.used = x.seq
		x.mu.Unlock()
		return had, nil
	}
	x.mu.Unlock()
	items, err := read()
	if err != nil {
		return nil, err
	}
	messages := ChatMessages(items)
	next := &indexedChat{mtime: mtime, size: size, messages: messages, ends: make([]int, len(messages))}
	var joined strings.Builder
	for i, m := range messages {
		if i > 0 {
			joined.WriteByte('\n')
		}
		joined.WriteString(Fold(m))
		next.ends[i] = joined.Len()
	}
	next.joined = strings.Clone(joined.String())
	x.mu.Lock()
	if x.files == nil {
		x.files = map[string]*indexedChat{}
	}
	x.seq++
	next.used = x.seq
	x.files[path] = next
	for len(x.files) > maxChatTextFiles {
		var oldest string
		var oldestUsed uint64
		first := true
		for k, v := range x.files {
			if k == path {
				continue
			}
			var u uint64
			if v != nil {
				u = v.used
			}
			if first || u < oldestUsed {
				oldest, oldestUsed, first = k, u, false
			}
		}
		if first {
			break
		}
		delete(x.files, oldest)
	}
	x.mu.Unlock()
	return next, nil
}

// Messages is messages().
func (x *ChatTextIndex) Messages(path string, mtime, size int64, read func() ([]*herdrtranscript.Item, error)) ([]string, error) {
	e, err := x.entry(path, mtime, size, read)
	if err != nil {
		return nil, err
	}
	return e.messages, nil
}

// Find is find(): FindInMessages on the folded text kept. When no message
// has every word but the chat does, it is found by them apart.
func (x *ChatTextIndex) Find(path string, mtime, size int64, read func() ([]*herdrtranscript.Item, error), query string, width int) (Said, bool, error) {
	ts := terms(query)
	if len(ts) == 0 {
		return Said{}, false, nil
	}
	e, err := x.entry(path, mtime, size, read)
	if err != nil {
		return Said{}, false, err
	}
	if !hasAll(e.joined, ts) {
		return Said{}, false, nil
	}
	for i := len(e.messages) - 1; i >= 0; i-- {
		if folded := e.folded(i); hasAll(folded, ts) {
			return Said{Snippet: snippetFromMatch(e.messages[i], folded, ts[0], width)}, true, nil
		}
	}
	apart := newWordsApart(ts, width)
	for i := len(e.messages) - 1; i >= 0 && apart.left > 0; i-- {
		apart.add(e.messages[i], e.folded(i))
	}
	said, ok := apart.said()
	return said, ok, nil
}

// Keep is keep(): forgets the files not among paths, chats closed since.
func (x *ChatTextIndex) Keep(paths map[string]bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for p := range x.files {
		if !paths[p] {
			delete(x.files, p)
		}
	}
}

// ChatHit is ChatContentHit: a chat a query finds by what was said in it.
type ChatHit struct {
	Pane string
	Said
}

// SearchChats is searchChats: this computer's agent chats whose messages
// hold every word of query, at most limit: those with a message that holds
// them all, then those with the words apart. An agy chat, whose format Go
// doesn't read yet, is left out.
func (r *Runtime) SearchChats(query string, limit int) ([]ChatHit, error) {
	hits, apart := []ChatHit{}, []ChatHit{}
	paths := map[string]bool{}
	for _, v := range asAnyList(ccGet(r.snapshot(), "panes")) {
		p := objOf(v)
		if p == nil || !jsonx.Truthy(p.Val("agent")) {
			continue
		}
		pane := jsonx.ToString(p.Val("pane_id"))
		if r.Router.remoteAddress(pane) != "" {
			continue
		}
		found := r.Transcripts.For(pane)
		if found.Code != "" {
			continue
		}
		st, err := os.Stat(found.Path)
		if err != nil {
			continue
		}
		paths[found.Path] = true
		t := found.Reader(r.Images)
		if t == nil {
			continue
		}
		said, ok, err := r.chatText.Find(found.Path, st.ModTime().UnixNano(), st.Size(), func() ([]*herdrtranscript.Item, error) {
			page, err := t.ReadBefore(-1, 300)
			if err != nil {
				return nil, err
			}
			return page.Items, nil
		}, query, 90)
		if err != nil {
			return nil, err
		}
		switch {
		case ok && said.Apart:
			apart = append(apart, ChatHit{pane, said})
		case ok:
			hits = append(hits, ChatHit{pane, said})
		}
		if len(hits) >= limit {
			break
		}
	}
	if len(hits) < limit {
		r.chatText.Keep(paths)
	}
	return append(hits, apart[:min(len(apart), limit-len(hits))]...), nil
}

// searchChats is GET /api/herdr/search: { hits: [{ pane, snippet, apart? }] }.
func (s *Service) searchChats(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	q, ok := paneQuery(r)
	if !ok {
		return httpx.ErrDefer
	}
	query := jsonx.TrimJS(q["q"])
	u := u16(query)
	if len(u) < 2 {
		httpx.JSON(w, r, http.StatusOK, obj("hits", []any{}))
		return nil
	}
	if len(u) > 200 {
		query = string(utf16.Decode(u[:200]))
	}
	hits, err := s.Runtime.SearchChats(query, 60)
	if err != nil {
		httpx.JSON(w, r, http.StatusOK, obj("hits", []any{}, "error", obj("code", "search_failed", "message", err.Error())))
		return nil
	}
	out := make([]any, 0, len(hits))
	for _, h := range hits {
		out = append(out, saidObj("pane", h.Pane, h.Snippet, h.Apart))
	}
	out = append(out, s.Runtime.farHits(r, query)...)
	httpx.JSON(w, r, http.StatusOK, obj("hits", out))
	return nil
}
