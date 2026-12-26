package herdr

import (
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/yetone/alma/desktop-native/internal/lazyre"
)

// What's sent from here shows the moment it's sent (iOS's AgentChatModel
// send/sent/unsend): a pending user item, until the transcript or the
// queue has the message. A new chat's first message would otherwise wait
// behind "No conversation yet" until the agent wrote its transcript.

// ChatSentLinger is how long a message the Mac took stays shown when
// neither the transcript nor the queue ever has it (a pane with no
// transcript). A var for tests.
var ChatSentLinger = 20 * time.Second

var chatSendSeq atomic.Int64

// Send shows text as sent; the id is for Sent or Unsend.
func (s *ChatStore) Send(text string) string {
	id := "sending:" + strconv.FormatInt(chatSendSeq.Add(1), 10)
	s.set(func(st *ChatState) {
		if n := len(st.Items); n > 0 {
			if s.sentAfter == nil {
				s.sentAfter = map[string]string{}
			}
			s.sentAfter[id] = st.Items[n-1].ID
		}
		st.Sending = append(slices.Clone(st.Sending), ChatItem{ID: id, Kind: KindUser, Text: text, Time: time.Now()})
		st.AppendCount++
	})
	return id
}

// Sent: the Mac took it. It stays until the transcript or the queue shows
// it, or ChatSentLinger in case neither ever does.
func (s *ChatStore) Sent(id string) {
	time.AfterFunc(ChatSentLinger, func() { s.Unsend(id) })
}

// Unsend: the Mac didn't take it.
func (s *ChatStore) Unsend(id string) {
	s.mu.Lock()
	has := slices.ContainsFunc(s.state.Sending, func(it ChatItem) bool { return it.ID == id })
	s.mu.Unlock()
	if !has {
		return
	}
	s.set(func(st *ChatState) {
		delete(s.sentAfter, id)
		st.Sending = slices.DeleteFunc(slices.Clone(st.Sending), func(it ChatItem) bool { return it.ID == id })
	})
}

// newUserTexts is the text of each user item in fresh the store doesn't
// have yet. Under s.mu, before fresh goes in.
func (s *ChatStore) newUserTexts(fresh []ChatItem) []string {
	var out []string
	for _, it := range fresh {
		if _, ok := s.index[it.ID]; !ok && it.Kind == KindUser && !it.OnTerminal {
			out = append(out, it.Text)
		}
	}
	return out
}

// newQueuedTexts is the text of each queued message in fresh that old
// didn't have.
func newQueuedTexts(old, fresh []QueuedMessage) []string {
	var out []string
	for _, q := range fresh {
		if !slices.ContainsFunc(old, func(o QueuedMessage) bool { return o.ID == q.ID }) {
			out = append(out, q.Text)
		}
	}
	return out
}

// arrivedLocked: those messages are here, so the ones shown for them go.
// The transcript may have reworded one (a paste, a path), so failing a
// match the oldest goes. Under s.mu.
func (s *ChatStore) arrivedLocked(st *ChatState, texts []string) {
	for _, t := range texts {
		if len(st.Sending) == 0 {
			return
		}
		key := chatSendKey(t)
		i := slices.IndexFunc(st.Sending, func(it ChatItem) bool { return chatSendKey(it.Text) == key })
		if i < 0 {
			i = 0
		}
		delete(s.sentAfter, st.Sending[i].ID)
		st.Sending = slices.Delete(slices.Clone(st.Sending), i, i+1)
	}
}

// saidLocked: a whole page came in; a message shown as sent goes when the
// page has a user item of the same words after what the chat held when it
// was sent (anywhere in the page when it held nothing, or the page starts
// past it), each item standing for one, as on the phones. Under s.mu.
func (s *ChatStore) saidLocked(st *ChatState) {
	if len(st.Sending) == 0 {
		return
	}
	used := map[int]bool{}
	st.Sending = slices.DeleteFunc(slices.Clone(st.Sending), func(it ChatItem) bool {
		from := 0
		if after, ok := s.sentAfter[it.ID]; ok {
			from = slices.IndexFunc(st.Items, func(o ChatItem) bool { return o.ID == after }) + 1
		}
		key := chatSendKey(it.Text)
		for i := from; i < len(st.Items); i++ {
			if o := &st.Items[i]; o.Kind == KindUser && !used[i] && chatSendKey(o.Text) == key {
				used[i] = true
				delete(s.sentAfter, it.ID)
				return true
			}
		}
		return false
	})
}

var (
	chatPastedRe  = lazyre.New(`</?pasted_content[^>]*>`)
	chatPictureRe = lazyre.New(`\[Image #\d+\]`)
)

// chatSendKey is text as compared, however the agent wrote it down: Claude
// Code puts a paste in <pasted_content> tags, and a message of only pictures
// has [Image #1] where each path stood. Whitespace runs are one space.
func chatSendKey(text string) string {
	text = chatPastedRe.ReplaceAllString(text, "")
	if strings.Contains(text, "uploads") {
		text = reUploadImage.ReplaceAllString(text, " [Image] ")
	}
	text = chatPictureRe.ReplaceAllString(text, " [Image] ")
	return strings.Join(strings.Fields(text), " ")
}
