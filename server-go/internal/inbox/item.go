package inbox

import (
	"sort"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The two groups. Decide leaves only when it is answered, turned down, or
// the agent moved on; Review leaves when it is read.
const (
	Decide = "decide"
	Review = "review"
)

// Ask is one thing asked, by the thread that asks it: Ref is the chat's own
// key, or that of a thread it leads. From is then the names on the way to it,
// the thread's own last: a lead over several projects' leads has them all in
// one row.
type Ask struct {
	ID, Ref string
	Kind    string // question, approval; "" for a screen's
	From    []string
	At      int64
	Expired bool
	View    any // lead.Ask.JSON, nil for a screen that couldn't be read
	// ReadOnly is one that can't be answered from here.
	ReadOnly bool
}

// Item is one conversation in the inbox.
type Item struct {
	Key, Group string
	Source     string // alma, bot, herdr
	// Kind says what it is there for: question, approval, screen, expired,
	// reply, failed.
	Kind                  string
	Title, Project, Agent string
	Preview               string
	At                    int64
	Later                 int64 // hidden until then; 0 for shown
	Lead                  bool
	Asks                  []Ask
	// Where it opens.
	ThreadID, Pane, Tab, Workspace string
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
	open := jsonx.NewObject()
	for _, kv := range [][2]string{{"threadId", it.ThreadID}, {"pane", it.Pane}, {"tab", it.Tab}, {"workspace", it.Workspace}} {
		if kv[1] != "" {
			open.Set(kv[0], kv[1])
		}
	}
	o.Set("open", open)
	return o
}

// Sort puts what has waited longest first among what is to decide, so nothing
// moves while the user works down the list, and the newest first among what is
// to read.
func Sort(items []Item) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := &items[i], &items[j]
		if a.Group != b.Group {
			return a.Group == Decide
		}
		if a.At != b.At {
			return (a.At < b.At) == (a.Group == Decide)
		}
		return a.Key < b.Key
	})
}

// Counts is how many of items are shown in each group, and how many are put
// off.
func Counts(items []Item) (decide, review, later int) {
	for i := range items {
		switch {
		case items[i].Later > 0:
			later++
		case items[i].Group == Decide:
			decide++
		default:
			review++
		}
	}
	return decide, review, later
}
