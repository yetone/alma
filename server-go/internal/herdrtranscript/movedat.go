package herdrtranscript

import (
	"bytes"
	"errors"
	"os"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	// movedChunk is ClaudeMovedAt's first read from the end; each further
	// one doubles, up to movedChunkMax (or the line it is in the middle of).
	movedChunk    = 64 << 10
	movedChunkMax = 4 << 20
	// movedMost is how far back it looks: a session's file runs to
	// gigabytes, and the hub waits for this.
	movedMost = 64 << 20
	// movedAhead is how far past now a line's time may be (another
	// machine's clock); one later still is damaged.
	movedAhead = 5 * 60_000
)

var errMovedFar = errors.New("herdrtranscript: no message near the end of the file")

// ClaudeMovedAt is claudeMovedAt (transcript.ts): when a Claude Code
// session last moved (ms), the time of the last message in its file, the
// user's or the assistant's. Not the file's last write: Claude Code sets
// that to now every hour while the session sits open (so another's cleanup
// of old files leaves it be), and adds records of its own (a recap, what the
// session cost) with nothing said. A session with no message is dated by its
// first record, which none of that moves; 0 when no record has a time.
func ClaudeMovedAt(path string, now float64) (float64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	pos, err := size(f)
	if err != nil {
		return 0, err
	}
	var rest []byte // the end of the line the last read began in
	var head []byte
	for chunk, end := int64(movedChunk), pos; pos > 0; chunk = min(chunk*2, movedChunkMax) {
		if end-pos >= movedMost {
			return 0, errMovedFar
		}
		n := min(max(chunk, int64(len(rest))), pos)
		buf, err := readAt(f, pos-n, n)
		if err != nil {
			return 0, err
		}
		pos -= n
		buf = append(buf, rest...)
		head = buf
		for {
			i := bytes.LastIndexByte(buf, '\n')
			if i < 0 && pos > 0 {
				break
			}
			if at := claudeMessageAt(buf[i+1:], now); at > 0 {
				return at, nil
			}
			if i < 0 {
				break
			}
			buf = buf[:i]
		}
		rest = buf
	}
	// head is the file's beginning now.
	for line := range bytes.Lines(head) {
		if e, err := jsonx.Parse([]byte(jsonx.DecodeUTF8(line))); err == nil {
			if at := movedTime(e, now); at > 0 {
				return at, nil
			}
		}
	}
	return 0, nil
}

// movedTime is a line's timestamp (ms), 0 for none or an impossible one.
func movedTime(e any, now float64) float64 {
	s, _ := get(e, "timestamp").(string)
	if at, ok := parseISODate(s); ok && at <= now+movedAhead {
		return at
	}
	return 0
}

// claudeMessageAt is when the message a line holds was sent, 0 when it
// holds none: what Claude Code writes in the user's or the assistant's name
// (meta lines, tool results, commands it runs itself, notifications, its
// "<synthetic>" replies) is not one.
func claudeMessageAt(line []byte, now float64) (at float64) {
	if !bytes.Contains(line, assistantWord) && !claudeMayHoldUser(line) {
		return 0
	}
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(unsureT); !ok {
				panic(r)
			}
			at = 0
		}
	}()
	e, err := jsonx.Parse([]byte(jsonx.DecodeUTF8(line)))
	if err != nil || truthy(get(e, "isSidechain")) || truthy(get(e, "isMeta")) {
		return 0
	}
	said := false
	switch message := get(e, "message"); get(e, "type") {
	case "assistant":
		said = !is(message, "model", "<synthetic>") && len(blocksOf(get(message, "content"))) > 0
	case "user":
		said = !truthy(get(e, "isCompactSummary")) && !truthy(get(e, "isVisibleInTranscriptOnly")) && userSaid(get(message, "content"))
	case "attachment": // sent while Claude was working (queuedItem)
		a := get(e, "attachment")
		origin, mode := get(a, "origin"), get(a, "commandMode")
		said = is(a, "type", "queued_command") && (!truthy(origin) || is(origin, "kind", "human")) &&
			(!truthy(mode) || mode == "prompt") && !isMachineMessage(contentText(get(a, "prompt"))) && userSaid(get(a, "prompt"))
	}
	if !said {
		return 0
	}
	return movedTime(e, now)
}

// userSaid is whether content is shown as a message of the user's.
func userSaid(content any) bool {
	var images []Image
	for _, b := range blocksOf(content) {
		if is(b, "type", "image") {
			images = []Image{{}}
		}
	}
	for _, it := range userItems("", "", contentText(content), images) {
		if it.Kind == "user" {
			return true
		}
	}
	return false
}
