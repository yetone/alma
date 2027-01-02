package herdr

// POST /api/herdr/archive/search {q, ids?}: the archived chats and past
// sessions whose messages hold every word of q, each with a snippet of the
// newest message with them all (X: @nomad223001), or of the words where they
// stand apart. The files are read when asked and nothing of them is kept:
// there are hundreds, some of gigabytes, and a search among them is rare.

import (
	"bytes"
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	// archiveSearchTime is how long one search reads; what it found by
	// then is the answer, with cut.
	archiveSearchTime = 8 * time.Second
	// archiveSearchBytes is the most read of one session, from its end.
	archiveSearchBytes = 1 << 30
	// archiveSnippet is how much of the messages a hit shows.
	archiveSnippet = 90
)

// archiveSearchSlots is how many sessions are read at a time, over all
// searches.
var archiveSearchSlots = make(chan struct{}, 4)

// ArchiveHit is a found chat's id and what was found in it.
type ArchiveHit struct {
	ID string
	Said
}

// SearchArchive looks for the words of query in the chats' messages. The
// hits keep the chats' order; cut is true when something was left unread
// (ctx ended, or a session is larger than archiveSearchBytes).
func (r *Runtime) SearchArchive(ctx context.Context, chats []*jsonx.Object, query string) (hits []ArchiveHit, cut bool) {
	find := newMessageFinder(query)
	if find == nil {
		return nil, false
	}
	found := make([]*ArchiveHit, len(chats))
	var wg sync.WaitGroup
	var unread atomic.Bool
loop:
	for i, chat := range chats {
		select {
		case <-ctx.Done():
			unread.Store(true)
			break loop
		case archiveSearchSlots <- struct{}{}:
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-archiveSearchSlots }()
			said, ok, cut := r.searchArchived(ctx, chat, find)
			if ok {
				found[i] = &ArchiveHit{jsonx.ToString(chat.Val("id")), said}
			} else if cut {
				unread.Store(true)
			}
		}()
	}
	wg.Wait()
	for _, h := range found {
		if h != nil {
			hits = append(hits, *h)
		}
	}
	return hits, unread.Load()
}

// searchArchived reads one chat from its end to the first message with every
// word. Without one, the chat is found if its messages have them between
// them. A chat whose session is gone or can't be read is one without a hit.
func (r *Runtime) searchArchived(ctx context.Context, chat *jsonx.Object, find *messageFinder) (said Said, ok, cut bool) {
	apart := newWordsApart(find.ts, archiveSnippet)
	whole, cut := r.searchArchivedWhole(ctx, chat, find, apart)
	if whole != "" {
		return Said{Snippet: whole}, true, false
	}
	if said, ok = apart.said(); ok {
		return said, true, false
	}
	return Said{}, false, cut
}

// searchArchivedWhole is the chat's newest message with every word, as a
// snippet, "" when none has them; the words of those passed go to apart.
func (r *Runtime) searchArchivedWhole(ctx context.Context, chat *jsonx.Object, find *messageFinder, apart *wordsApart) (snippet string, cut bool) {
	var file PaneTranscript
	if jsonx.Truthy(chat.Val("machine")) {
		// Its copy is brought up to date first, which may take longer than
		// a search does.
		got := make(chan PaneTranscript, 1)
		go func() {
			f, _ := r.archivedTranscript(chat)
			got <- f
		}()
		select {
		case file = <-got:
		case <-ctx.Done():
			return "", true
		}
	} else {
		file, _ = r.archivedTranscript(chat)
	}
	if file.Code != "" || !chatFormat(file.Format) {
		return "", false
	}
	t := (&herdrtranscript.Transcript{Path: file.Path, Format: file.Format}).Words()
	if t.Format == herdrtranscript.Agy {
		// What a line of agy's shows depends on the lines around it.
		if _, err := t.AgyIndexed(herdrtranscript.AgyIndexEntry(t.Path), nil); err != nil {
			return "", false
		}
		for end := int64(-1); ; {
			if ctx.Err() != nil {
				return "", true
			}
			page, err := t.ReadBefore(end, 300)
			if err != nil {
				return "", false
			}
			if snippet = find.newest(page.Items, apart); snippet != "" || page.Start <= 0 || page.Start == end {
				return snippet, false
			}
			end = page.Start
		}
	}
	if file.Packed {
		// Unpacked from its start on: the last message found is the newest.
		// The words apart are the oldest ones, so that few lines are parsed.
		cut, err := herdrtranscript.PackedLines(ctx, t.Path, archiveSearchBytes, func(line []byte) {
			if !t.MayHoldMessage(line) || !find.mayMatch(line, apart) {
				return
			}
			if items, err := t.Parse(line, nil); err == nil {
				if s := find.newest(items, apart); s != "" {
					snippet = s
				}
			}
		})
		return snippet, cut && err == nil
	}
	cut, err := t.LinesBack(ctx, archiveSearchBytes, func(line []byte) bool {
		if !t.MayHoldMessage(line) || !find.mayMatch(line, apart) {
			return true
		}
		items, err := t.Parse(line, nil)
		if err != nil {
			return true
		}
		snippet = find.newest(items, apart)
		return snippet == ""
	})
	return snippet, cut && err == nil
}

// messageFinder looks for one query's words.
type messageFinder struct {
	query string
	ts    []string
	// runs are the stretches of each word a line of JSON holds as they
	// are, once its ASCII letters are lower case.
	runs [][][]byte
	pool sync.Pool
}

// newMessageFinder is nil when query has no words.
func newMessageFinder(query string) *messageFinder {
	ts := terms(query)
	if len(ts) == 0 {
		return nil
	}
	f := &messageFinder{query: query, ts: ts, runs: make([][][]byte, len(ts))}
	for i, t := range ts {
		for _, run := range strings.FieldsFunc(t, func(r rune) bool { return !plainInJSON(r) }) {
			f.runs[i] = append(f.runs[i], []byte(run))
		}
	}
	return f
}

// plainInJSON reports whether a letter of a folded word stands in a JSON
// line as itself: not escaped, and written as no other letter than an
// accented one (see mayMatch). Others only make the check looser.
func plainInJSON(r rune) bool {
	if r < 0x80 {
		return r > ' ' && r < 0x7f && !strings.ContainsRune(`"\/<>&`, r)
	}
	return unicode.Is(unicode.Han, r)
}

// mayMatch reports whether a line could hold every word, or one that apart
// is still without, told from its bytes: false is certain. Most lines are
// passed over here, unparsed.
func (f *messageFinder) mayMatch(line []byte, apart *wordsApart) bool {
	buf, _ := f.pool.Get().(*[]byte)
	if buf == nil {
		buf = new([]byte)
	}
	defer f.pool.Put(buf)
	low := append((*buf)[:0], line...)
	*buf = low
	accents := false
	for i, c := range low {
		switch {
		case c >= 'A' && c <= 'Z':
			low[i] = c + 'a' - 'A'
		case c >= 0xc3 && c <= 0xcd, c == 0xe1, c == 0xe2 && i+1 < len(low) && low[i+1] == 0x84:
			// "Café" is found by "cafe": Latin letters with accents, and
			// the few signs that fold to a plain letter (the Kelvin sign).
			accents = true
		}
	}
	if accents {
		return true
	}
	all := true
	for i, runs := range f.runs {
		holds := !slices.ContainsFunc(runs, func(run []byte) bool { return !bytes.Contains(low, run) })
		if holds && !apart.seen[i] {
			return true
		}
		if all = all && holds; !all && apart.left == 0 {
			return false
		}
	}
	return all
}

// newest is the last of the items' messages with every word, as a snippet;
// "" when none has them. The words of those passed go to apart.
func (f *messageFinder) newest(items []*herdrtranscript.Item, apart *wordsApart) string {
	for i := len(items) - 1; i >= 0; i-- {
		item := items[i]
		if item == nil || (item.Kind != "user" && item.Kind != "assistant") || item.Text == "" {
			continue
		}
		line := strings.Join(strings.FieldsFunc(item.Text, jsonx.IsJSSpace), " ")
		if snippet, ok := FindInMessages([]string{line}, f.query, archiveSnippet); ok {
			return snippet
		}
		if apart.left > 0 {
			apart.add(line, Fold(line))
		}
	}
	return ""
}

func (s *Service) archiveSearch(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
	b, ok := b88Body(r, body, over)
	if !ok {
		return httpx.ErrDefer
	}
	query := trimmedStr(b.Val("q"))
	u := u16(query)
	if len(u) < 2 {
		httpx.JSON(w, r, http.StatusOK, obj("hits", []any{}, "cut", false))
		return nil
	}
	if len(u) > 200 {
		query = string(utf16.Decode(u[:200]))
	}
	rt := s.Runtime
	chats := append(append([]*jsonx.Object{}, rt.Archive.List()...), rt.PastChats()...)
	ids, given := b.Val("ids").([]any)
	if given {
		want := make(map[any]bool, len(ids))
		for _, id := range ids {
			if id, ok := id.(string); ok {
				want[id] = true
			}
		}
		asked := chats[:0]
		for _, c := range chats {
			if want[c.Val("id")] {
				asked = append(asked, c)
			}
		}
		chats = asked
	}
	ctx, done := context.WithTimeout(r.Context(), archiveSearchTime)
	defer done()
	var farHits []any
	var farCut bool
	var far sync.WaitGroup
	if r.Header.Get(farAsker) == "" {
		far.Go(func() { farHits, farCut = rt.farArchiveSearch(r.Context(), query, ids, given) })
	}
	hits, cut := rt.SearchArchive(ctx, chats, query)
	far.Wait()
	out := make([]any, 0, len(hits)+len(farHits))
	for _, h := range hits {
		out = append(out, saidObj("id", h.ID, h.Snippet, h.Apart))
	}
	out, cut = append(out, farHits...), cut || farCut
	httpx.JSON(w, r, http.StatusOK, obj("hits", out, "cut", cut))
	return nil
}
