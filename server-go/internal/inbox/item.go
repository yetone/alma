package inbox

import (
	"sort"
	"strconv"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The two groups. Decide leaves only when it is answered, turned down, or
// the agent moved on; Review leaves when it is read.
const (
	Decide = "decide"
	Review = "review"
	// Read is of what left the inbox: it is in no list of what waits.
	Read = "read"
)

// Ask is one thing asked, by the thread that asks it: Ref is the chat's own
// key, or that of a thread it leads. From is then the names on the way to it,
// the thread's own last: a lead over several projects' leads has them all in
// one row.
type Ask struct {
	ID, Ref string
	Kind    string // question, approval, legion, run; "" for a screen's
	From    []string
	At      int64
	Expired bool
	View    any // lead.Ask.JSON, nil for a screen that couldn't be read
	// ReadOnly is one that can't be answered from here.
	ReadOnly bool
}

// Card is a board's card an agent has finished, which waits to be accepted.
type Card struct {
	ID, BoardID, Board, Title string
	At                        int64
}

// Sign names the card as it is: finished once more, it is news.
func (c *Card) Sign() string { return "card:" + c.ID + "@" + strconv.FormatInt(c.At, 10) }

// PR is a pull request that waits for the user. Need says for what: fail (its
// checks failed), conflict, changes (a reviewer asked for some), review, merge
// (approved). Head is its last commit.
type PR struct {
	Number                 float64
	URL, Title, Need, Head string
}

// Sign names the pull request as it is: with another commit, or needing
// something else, it is news.
func (p *PR) Sign() string { return "pr:" + p.URL + "@" + p.Need + ":" + p.Head }

// Item is one conversation in the inbox.
type Item struct {
	Key, Group string
	Source     string // alma, bot, herdr, board
	// Kind says what it is there for: question, approval, screen, expired,
	// legion, run; reply, failed, card, pr.
	Kind                  string
	Title, Project, Agent string
	Preview               string
	At                    int64
	Later                 int64 // hidden until then; 0 for shown
	Lead                  bool
	Asks                  []Ask
	// Card and PR stay after the reply that came with them was read: until the
	// card is accepted, the pull request merged, or the user is done with them
	// here. Seen is that they are all that is left, and were looked at.
	Card *Card
	PR   *PR
	Seen bool
	// ReadAt is when the user was done with one of those that left (Past), Back
	// that it can be put back.
	ReadAt int64
	Back   bool
	// Where it opens.
	ThreadID, Pane, Tab, Workspace string
	BoardID, CardID                string // a card with no chat of its own
	// Mesh is the same for this terminal in the inbox of every computer that
	// lists it, so a client that shows several has the chat once.
	Mesh string
}

// JSON is the item as the clients get it.
func (it *Item) JSON() *jsonx.Object {
	o := jsonx.NewObject()
	o.Set("key", it.Key)
	o.Set("group", it.Group)
	o.Set("source", it.Source)
	o.Set("kind", it.Kind)
	o.Set("title", it.Title)
	o.Set("project", it.Project)
	o.Set("agent", it.Agent)
	o.Set("preview", it.Preview)
	o.Set("at", float64(it.At))
	if it.Later > 0 {
		o.Set("later", float64(it.Later))
	}
	if it.Lead {
		o.Set("lead", true)
	}
	asks := make([]any, len(it.Asks))
	for i, a := range it.Asks {
		x := jsonx.NewObject()
		x.Set("id", a.ID)
		x.Set("ref", a.Ref)
		from := make([]any, len(a.From))
		for i, n := range a.From {
			from[i] = n
		}
		x.Set("from", from)
		x.Set("at", float64(a.At))
		if a.Expired {
			x.Set("expired", true)
		}
		if a.ReadOnly {
			x.Set("readOnly", true)
		}
		x.Set("ask", a.View)
		asks[i] = x
	}
	o.Set("asks", asks)
	if c := it.Card; c != nil {
		x := jsonx.NewObject()
		x.Set("id", c.ID)
		x.Set("boardId", c.BoardID)
		x.Set("board", c.Board)
		x.Set("title", c.Title)
		o.Set("card", x)
	}
	if p := it.PR; p != nil {
		x := jsonx.NewObject()
		x.Set("number", p.Number)
		x.Set("url", p.URL)
		x.Set("title", p.Title)
		x.Set("need", p.Need)
		o.Set("pr", x)
	}
	if it.Seen {
		o.Set("seen", true)
	}
	if it.ReadAt > 0 {
		o.Set("readAt", float64(it.ReadAt))
	}
	if it.Back {
		o.Set("back", true)
	}
	open := jsonx.NewObject()
	for _, kv := range [][2]string{{"threadId", it.ThreadID}, {"pane", it.Pane}, {"tab", it.Tab}, {"workspace", it.Workspace}, {"mesh", it.Mesh}, {"boardId", it.BoardID}, {"cardId", it.CardID}} {
		if kv[1] != "" {
			open.Set(kv[0], kv[1])
		}
	}
	o.Set("open", open)
	return o
}

// Sort puts what has waited longest first among what is to decide, so nothing
// moves while the user works down the list, and the newest first among what is
// to read, with what was looked at already under it.
func Sort(items []Item) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := &items[i], &items[j]
		if a.Group != b.Group {
			return a.Group == Decide
		}
		if a.Seen != b.Seen {
			return b.Seen
		}
		if a.At != b.At {
			return (a.At < b.At) == (a.Group == Decide)
		}
		return a.Key < b.Key
	})
}

// Counts is how many of items are shown in each group, and how many are put
// off. What was seen and only waits to be accepted or merged
// is not counted.
func Counts(items []Item) (decide, review, later int) {
	for i := range items {
		switch {
		case items[i].Later > 0:
			later++
		case items[i].Group == Decide:
			decide++
		case !items[i].Seen:
			review++
		}
	}
	return decide, review, later
}
