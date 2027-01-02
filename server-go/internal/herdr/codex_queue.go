package herdr

import (
	"hash/fnv"
	"slices"
	"strconv"
	"strings"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lazyre"
)

// Codex takes a message sent while it works in at its next step: at once
// while it thinks, and only when the command is over while one runs. Until
// then the message is on its screen alone, over its input box, three rows of
// each:
//
//	• Messages to be submitted after next tool call (press esc to interrupt and send immediately)
//	  ↳ look at the tests too
//	  ↳ and then
//	    run
//	    the linter
//	    …
//
//	• Queued follow-up inputs
//	  ↳ open a PR when it is done
//	    ⇧← edit last queued message
//
//	────────
//	› Ask Codex to do anything
//	────────
//
// The rollout has nothing of it, so a chat that read only the rollout lost
// the message while a long command ran (alma-releases#1168).

var (
	codexQueueHead = lazyre.New(`^• (?:Messages to be submitted|Queued follow-up)\b`)
	codexQueueItem = lazyre.New(`^ {2}↳ (.*)$`)
	codexQueueRest = lazyre.New(`^ {4}(\S.*)$`)
	codexQueueHint = lazyre.New(`\bedit last queued message$`)
)

// codexQueuedLoose is how many letters of a message have to be on the
// screen for it to be told by a part of its rows.
const codexQueuedLoose = 12

// CodexQueuedOn is the messages a Codex screen shows waiting, oldest first;
// ok is false when the screen can't say (a question or a picker has the
// input box's place). One cut short ends in "…", or is one of asked, the
// messages sent from Alma. There is no key that sends them: Esc does, and
// stops what Codex is at.
func CodexQueuedOn(screen string, asked []string) (q []herdrtranscript.QueuedMessage, ok bool) {
	rows := codexRows(screen)
	_, i, _, ok := codexBox(rows)
	if !ok {
		return nil, false
	}
	var waiting [][]string
	for {
		for i--; i >= 0 && rows[i] == ""; {
			i--
		}
		end := i + 1
		for i >= 0 && rows[i] != "" && !codexQueueHead.MatchString(rows[i]) {
			i--
		}
		if i < 0 || rows[i] == "" {
			break
		}
		waiting = append(codexQueueSection(rows[i+1:end]), waiting...)
	}
	used := make([]bool, len(asked))
	same := map[string]int{}
	for _, item := range waiting {
		start := codexQueuedStart(item[0])
		q = append(q, herdrtranscript.QueuedMessage{
			ID:   "codex-queued-" + strconv.Itoa(same[start]) + "-" + start,
			Text: codexQueuedText(item, asked, used),
		})
		same[start]++
	}
	return q, true
}

// codexQueueSection is the messages under one heading, each by its rows.
func codexQueueSection(rows []string) (out [][]string) {
	if n := len(rows); n > 0 && codexQueueHint.MatchString(rows[n-1]) {
		rows = rows[:n-1]
	}
	for _, row := range rows {
		if m := codexQueueItem.FindStringSubmatch(row); m != nil {
			out = append(out, []string{m[1]})
		} else if m := codexQueueRest.FindStringSubmatch(row); m != nil && len(out) > 0 {
			out[len(out)-1] = append(out[len(out)-1], m[1])
		}
	}
	return out
}

// codexQueuedStart names a message by how its first row starts: the same
// while it waits, whatever else comes or goes.
func codexQueuedStart(row string) string {
	start := []rune(compactSpace(row))
	if len(start) > 24 {
		start = start[:24]
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(string(start)))
	return strconv.FormatUint(uint64(h.Sum32()), 36)
}

// codexQueuedText is the whole message behind its rows. Codex breaks a line
// at the screen's width, and cuts a long link there, so the rows are looked
// for in what was sent with the spaces left out.
func codexQueuedText(rows, asked []string, used []bool) string {
	shown := slices.Clone(rows)
	cut := len(shown) > 1 && shown[len(shown)-1] == "…"
	if cut {
		shown = shown[:len(shown)-1]
	}
	all := compactSpace(strings.Join(shown, ""))
	is := func(loose bool) int {
		for i, text := range asked {
			if used[i] {
				continue
			}
			sent := compactSpace(text)
			if sent == all || (cut && strings.HasPrefix(sent, all)) || (loose && codexRowsOf(shown, sent)) {
				return i
			}
		}
		return -1
	}
	at := is(false)
	if at < 0 && len([]rune(all)) >= codexQueuedLoose {
		at = is(true)
	}
	if at >= 0 {
		used[at] = true
		return asked[at]
	}
	text := strings.TrimPrefix(strings.Join(shown, " "), string(herdrtranscript.PlainMark))
	if cut {
		text += "…"
	}
	return text
}

// codexRowsOf is whether the rows are of sent: the first its start, and each
// after it further on.
func codexRowsOf(rows []string, sent string) bool {
	for i, row := range rows {
		at := strings.Index(sent, compactSpace(row))
		if at < 0 || (i == 0 && at != 0) {
			return false
		}
		sent = sent[at+len(compactSpace(row)):]
	}
	return true
}

func compactSpace(s string) string {
	return strings.Join(strings.FieldsFunc(s, jsonx.IsJSSpace), "")
}
