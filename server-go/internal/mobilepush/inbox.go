package mobilepush

import (
	"context"
	"log"
	"strconv"
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// Gone is a conversation (lead.md's ref) that left the inbox at At, Unix ms:
// what the phones were told of it until then comes off them.
type Gone struct {
	Ref string
	At  int64
}

// goneMax is how many one push names.
const goneMax = 40

// Inbox tells the phones that follow it (Prefs.Inbox) how many conversations
// wait for the user, and which stopped waiting: nothing is shown and nothing
// rings, the number on the icon and the notifications already there follow. A
// phone with no notifications (`off`) has neither. far: how many of them live
// on which other computer, `<core>:<n>` each. Whether it was sent.
func (s *Sender) Inbox(ctx context.Context, count int, far string, gone []Gone) bool {
	db := s.DB()
	if db == nil {
		return false
	}
	devs, err := devices(ctx, db)
	if err != nil {
		log.Printf("[MobilePush] inbox: %v", err)
		return false
	}
	if len(gone) > goneMax {
		gone = gone[len(gone)-goneMax:]
	}
	var refs strings.Builder
	for i, g := range gone {
		if i > 0 {
			refs.WriteByte(' ')
		}
		refs.WriteString(g.Ref + "@" + strconv.FormatInt(g.At, 10))
	}
	mac := ""
	if s.PairingKey != nil {
		mac = s.PairingKey()
	}
	var notes []any
	for _, d := range devs {
		p := d.prefs()
		// Android's icon has no number of its own.
		if p.Inbox == "" || p.Level == "off" || d.platform == "android" && len(gone) == 0 {
			continue
		}
		// No threadId: a build that doesn't know the kind leaves it alone.
		alma := jsonx.NewRecord(5)
		alma.Set("kind", "inbox")
		alma.Set("count", strconv.Itoa(count))
		if far != "" {
			alma.Set("far", far)
		}
		if refs.Len() > 0 {
			alma.Set("gone", refs.String())
		}
		if mac != "" {
			alma.Set("mac", mac)
		}
		payload := jsonx.NewRecord(2)
		if d.platform == "android" {
			payload.Set("data", alma)
		} else {
			aps := jsonx.NewRecord(2)
			if p.Inbox == "count" {
				aps.Set("badge", float64(count))
			}
			aps.Set("content-available", float64(1))
			payload.Set("aps", aps)
			payload.Set("alma", alma)
		}
		n := jsonx.NewRecord(6)
		n.Set("token", d.token)
		n.Set("environment", d.environment)
		if d.platform == "android" {
			n.Set("platform", "android")
		}
		// The next one says all this one did.
		n.Set("collapseId", "inbox")
		n.Set("priority", float64(5))
		n.Set("payload", payload)
		notes = append(notes, n)
	}
	return s.sendFrame(notes) != nil
}

// reminderBody is how much waits, in the phone's language.
func reminderBody(decide, review int, lang string) string {
	d, r := strconv.Itoa(decide), strconv.Itoa(review)
	switch lang {
	case "zh":
		d, r = d+" 件等你决定", r+" 件等你看"
	case "ja":
		d, r = "あなたの判断待ち "+d+" 件", "未読 "+r+" 件"
	case "ko":
		d, r = "결정 필요 "+d+"개", "읽을 항목 "+r+"개"
	default:
		d, r = d+" waiting for you", r+" to read"
	}
	switch {
	case review == 0:
		return d
	case decide == 0:
		return r
	}
	return d + " · " + r
}

// Reminder is the inbox's daily reminder, to the phones that have an inbox.
// The user set its time: it isn't held for a summary, and only a phone with
// no notifications at all doesn't get it. Whether it was sent.
func (s *Sender) Reminder(ctx context.Context, decide, review int) bool {
	db := s.DB()
	if db == nil || decide+review == 0 {
		return false
	}
	devs, err := devices(ctx, db)
	if err != nil {
		log.Printf("[MobilePush] inbox reminder: %v", err)
		return false
	}
	var notes []any
	for _, d := range devs {
		p := d.prefs()
		if p.Inbox == "" || p.Level == "off" {
			continue
		}
		title := "Inbox"
		switch p.Lang {
		case "zh":
			title = "收件箱"
		case "ja":
			title = "受信箱"
		}
		// No threadId: a build that doesn't know the kind opens as it was.
		notes = append(notes, s.build(d, Content{Title: title, Body: reminderBody(decide, review, p.Lang), Kind: "reminder"}, !p.Sound, false))
	}
	return s.sendFrame(notes) != nil
}

// Told is the conversations a push frame speaks of, by the ref the inbox
// knows them by. A legion's news is not of the chat it opens.
func Told(frame *jsonx.Object) []string {
	list, _ := frame.Val("notifications").([]any)
	var out []string
	seen := map[string]bool{}
	for _, v := range list {
		n, ok := jsonx.AsObject(v)
		if !ok {
			continue
		}
		payload, ok := jsonx.AsObject(n.Val("payload"))
		if !ok {
			continue
		}
		data, ok := jsonx.AsObject(payload.Val("alma"))
		if !ok {
			if data, ok = jsonx.AsObject(payload.Val("data")); !ok {
				continue
			}
		}
		ref := ""
		if pane, _ := data.Val("paneId").(string); pane != "" {
			ref = "herdr:" + pane
		} else if id, _ := data.Val("threadId").(string); id != "" && (data.Val("kind") == "question" || data.Val("kind") == "reply") {
			ref = "alma:" + id
		}
		if ref != "" && data.Val("kind") != "legion" && data.Val("digest") == nil && !seen[ref] {
			seen[ref] = true
			out = append(out, ref)
		}
	}
	return out
}
