package personal

// GET /api/personal/today (electron/personal/today.ts): one day's (or a few
// days') output of everything that ran on the user's behalf — routines,
// dispatched jobs, routed messages, herdr follow-ups — one row per run, not
// per message, so a phone reads "what happened today" in one request
// instead of scrolling the main conversation back for hundreds of screens.
//
//   - attention: what waits for the user (a pending approval, a failed or
//     waiting run, a followed herdr chat that needs input);
//   - items: what came of the runs that had something to say;
//   - quiet: the runs that ended with nothing to report (HEARTBEAT_OK,
//     "(no output)", skipped), folded away by the clients.
//
// Each row carries what a client needs to go to it: the message in the
// main conversation (messageId, read from chat_messages here when the run
// spoke there itself), else the run's own thread or its herdr chat, plus
// the files that came with it (the message's endResources and the
// file-only messages right after it).

import (
	"context"
	"database/sql"
	"sort"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lazyre"
)

// TodayRange is the window a today read covers, [From, To).
type TodayRange struct {
	From, To time.Time
	// Now decides whether the window is live: pending approvals and
	// blocked herdr chats are listed only in a window that holds it.
	Now time.Time
}

// Live reports whether the window holds now.
func (r TodayRange) Live() bool { return !r.Now.Before(r.From) && r.Now.Before(r.To) }

// ParseTodayRange reads ?date=YYYY-MM-DD&days=N&tz=<minutes east of UTC>:
// days whole days ending with date (default today, 1 day, the server's zone).
func ParseTodayRange(date string, days int, tz *int, now time.Time) (TodayRange, bool) {
	loc := time.Local
	if tz != nil {
		loc = time.FixedZone("client", *tz*60)
	}
	local := now.In(loc)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	if date != "" {
		d, err := time.ParseInLocation("2006-01-02", date, loc)
		if err != nil {
			return TodayRange{}, false
		}
		day = d
	}
	if days < 1 {
		days = 1
	}
	if days > 31 {
		days = 31
	}
	return TodayRange{From: day.AddDate(0, 0, 1-days), To: day.AddDate(0, 0, 1), Now: now}, true
}

const todayISO = "2006-01-02T15:04:05.000Z"

func isoOf(t time.Time) string { return t.UTC().Format(todayISO) }

// TodayResult is the route's answer before the message reads.
type TodayResult struct {
	Attention, Items, Quiet []*jsonx.Object
	Running                 int
}

func str(o *jsonx.Object, k string) string {
	if o == nil {
		return ""
	}
	s, _ := o.Val(k).(string)
	return s
}

// BuildToday sorts runs and approvals (state.json's) into the window's rows.
func BuildToday(runs, approvals []*jsonx.Object, rg TodayRange) TodayResult {
	var res TodayResult
	in := func(iso string) (time.Time, bool) {
		t, err := parseISO(iso)
		if err != nil {
			return time.Time{}, false
		}
		return t, !t.Before(rg.From) && t.Before(rg.To)
	}
	titles := map[string]string{}
	waitingOn := map[string]bool{}
	for _, r := range runs {
		titles[str(r, "id")] = str(r, "title")
	}
	if rg.Live() {
		for _, ap := range approvals {
			if str(ap, "status") != "pending" {
				continue
			}
			waitingOn[str(ap, "runId")] = true
			title := titles[str(ap, "runId")]
			if title == "" {
				title = labelOf(str(ap, "category"))
			}
			sum := str(ap, "summary")
			if sum == "" {
				sum = str(ap, "action")
			}
			o := jsonx.NewObject()
			o.Set("id", "approval:"+str(ap, "id"))
			o.Set("kind", "approval")
			o.Set("title", title)
			o.Set("status", "pending")
			o.Set("summary", FirstLine(sum, 200))
			o.Set("at", str(ap, "createdAt"))
			o.Set("approvalId", str(ap, "id"))
			setStr(o, "messageId", str(ap, "messageId"))
			setStr(o, "runId", str(ap, "runId"))
			setStr(o, "runThreadId", str(ap, "threadId"))
			res.Attention = append(res.Attention, o)
		}
	}
	for _, r := range runs {
		status := str(r, "status")
		if status == "running" {
			if rg.Live() {
				res.Running++
			}
			continue
		}
		at := str(r, "completedAt")
		if at == "" {
			at = str(r, "startedAt")
		}
		if _, ok := in(at); !ok {
			continue
		}
		o := jsonx.NewObject()
		o.Set("id", str(r, "id"))
		o.Set("kind", str(r, "kind"))
		o.Set("title", str(r, "title"))
		o.Set("status", status)
		o.Set("at", at)
		setStr(o, "startedAt", str(r, "startedAt"))
		setStr(o, "messageId", str(r, "reportMessageId"))
		setStr(o, "runThreadId", str(r, "threadId"))
		setStr(o, "jobId", str(r, "jobId"))
		if h, _ := jsonx.AsObject(r.Val("herdr")); h != nil {
			setStr(o, "herdrPaneId", str(h, "paneId"))
			setStr(o, "herdrWorkspaceId", str(h, "workspaceId"))
		}
		summary, title := str(r, "summary"), str(r, "title")
		inbound, _ := jsonx.AsObject(r.Val("inbound"))
		switch {
		case status == "failed":
			e := str(r, "error")
			if e == "" {
				e = summary
			}
			// The error in the reader's words is the client's to say:
			// failure and retries say what it was, summary keeps its own.
			kind, retries, reason := ReadFailure(e)
			setStr(o, "failure", kind)
			if retries > 0 {
				o.Set("retries", retries)
			}
			o.Set("summary", firstLineBut(reason, title, 200))
			res.Attention = append(res.Attention, o)
		case status == "waiting":
			if waitingOn[str(r, "id")] {
				continue // its approval is the row
			}
			s := str(r, "milestone")
			if s == "" {
				s = str(r, "lastStep")
			}
			o.Set("summary", Gist(s, title, 200))
			res.Attention = append(res.Attention, o)
		case status == "skipped", r.Val("stopped") == true, IsQuietRunReply(summary),
			inbound != nil && str(inbound, "action") == "ignore":
			o.Set("summary", Gist(summary, title, 200))
			res.Quiet = append(res.Quiet, o)
		default:
			o.Set("summary", Gist(summary, title, 200))
			res.Items = append(res.Items, o)
		}
	}
	for _, l := range [][]*jsonx.Object{res.Attention, res.Items, res.Quiet} {
		sortNewest(l)
	}
	return res
}

func sortNewest(l []*jsonx.Object) {
	sort.SliceStable(l, func(i, j int) bool {
		ti, _ := parseISO(str(l[i], "at"))
		tj, _ := parseISO(str(l[j], "at"))
		return ti.After(tj)
	})
}

var (
	mdLink       = lazyre.New(`!?\[([^\]]*)\]\([^)]*\)`)
	mdLead       = lazyre.New(`^(?:#{1,6}\s+|>\s*|[-*+•]\s+|\d+[.)]\s+|\[[ xX]\]\s+)+`)
	mdEmphasis   = lazyre.New("\\*\\*|__|`")
	mdRule       = lazyre.New("^(?:-{3,}|\\*{3,}|_{3,}|```.*)$")
	mdTableSplit = lazyre.New(`^\|?[\s:|-]+\|?$`)
)

// FirstLine is a row's summary: the first line with words in it, its
// markdown taken off (headings, quotes, bullets, emphasis, link targets),
// clipped at the end — never in the middle — to max UTF-16 units.
func FirstLine(text string, max int) string { return firstLineBut(text, "", max) }

// firstLineBut is FirstLine past a line that only repeats skip: a report
// that opens with its routine's name as a heading says something after it.
func firstLineBut(text, skip string, max int) string {
	if l := summaryLines(text, skip, 1); len(l) > 0 {
		return Clip(l[0], max)
	}
	return ""
}

// todayMsg is one main-conversation message the rows point at.
type todayMsg struct {
	id, role, at string
	text         bool
	files        []any
}

func parseTodayMsg(id, at string, msg, meta sql.NullString) todayMsg {
	m := todayMsg{id: id, at: at}
	if v, err := jsonx.Parse([]byte(msg.String)); err == nil {
		if o, _ := jsonx.AsObject(v); o != nil {
			m.role = str(o, "role")
			parts, _ := o.Val("parts").([]any)
			for _, p := range parts {
				po, _ := jsonx.AsObject(p)
				if str(po, "type") == "text" && jsonx.TrimJS(str(po, "text")) != "" {
					m.text = true
				}
			}
		}
	}
	if v, err := jsonx.Parse([]byte(meta.String)); err == nil {
		if o, _ := jsonx.AsObject(v); o != nil {
			m.files, _ = o.Val("endResources").([]any)
		}
	}
	return m
}

// readTodayMessages is one conversation's messages in [from, to).
func readTodayMessages(ctx context.Context, db *sql.DB, threadID string, from, to time.Time) ([]todayMsg, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, message, metadata, created_at FROM chat_messages
		WHERE thread_id = ? AND created_at >= ? AND created_at < ? ORDER BY created_at LIMIT 5000`,
		threadID, isoOf(from), isoOf(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []todayMsg
	for rows.Next() {
		var id, at string
		var msg, meta sql.NullString
		if err := rows.Scan(&id, &msg, &meta, &at); err != nil {
			return nil, err
		}
		out = append(out, parseTodayMsg(id, at, msg, meta))
	}
	return out, rows.Err()
}

type locatedTodayMsg struct {
	threadID string
	msg      todayMsg
}

// locateTodayMessages looks up report/approval messages by primary key across
// all threads, so runs reported in a previous main conversation (after the
// user started a new main chat) or in a project reportThreadId still resolve
// their threadId and attachments (GitHub: #1245).
func locateTodayMessages(ctx context.Context, db *sql.DB, ids []string) (map[string]locatedTodayMsg, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	out := make(map[string]locatedTodayMsg, len(ids))
	const chunk = 400
	for start := 0; start < len(ids); start += chunk {
		end := start + chunk
		if end > len(ids) {
			end = len(ids)
		}
		part := ids[start:end]
		args := make([]any, len(part))
		for i, id := range part {
			args[i] = id
		}
		q := `SELECT id, thread_id, message, metadata, created_at FROM chat_messages WHERE id IN (?` + strings.Repeat(",?", len(part)-1) + `)`
		rows, err := db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, tid, at string
			var msg, meta sql.NullString
			if err := rows.Scan(&id, &tid, &msg, &meta, &at); err != nil {
				rows.Close()
				return nil, err
			}
			if tid != "" {
				out[id] = locatedTodayMsg{threadID: tid, msg: parseTodayMsg(id, at, msg, meta)}
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}

// EnrichToday points the rows at the conversation each report or routine
// message actually lives in (the current main conversation, any past main
// conversation after switching main chat, or a run's reportThreadId), and
// attaches the files that came with it (its endResources and those of the
// file-only assistant messages right after it).
func EnrichToday(ctx context.Context, db *sql.DB, mainID string, rg TodayRange, res TodayResult, pastMainIDs ...string) {
	if db == nil {
		return
	}
	// A run's message lands a little after its window ends at midnight.
	from, to := rg.From.Add(-time.Hour), rg.To.Add(time.Hour)
	allRows := make([]*jsonx.Object, 0, len(res.Attention)+len(res.Items)+len(res.Quiet))
	allRows = append(allRows, res.Attention...)
	allRows = append(allRows, res.Items...)
	allRows = append(allRows, res.Quiet...)
	if len(allRows) == 0 {
		return
	}

	loaded := map[string][]todayMsg{}
	loadThread := func(tid string) []todayMsg {
		if tid == "" {
			return nil
		}
		if msgs, ok := loaded[tid]; ok {
			return msgs
		}
		msgs, err := readTodayMessages(ctx, db, tid, from, to)
		if err != nil {
			msgs = nil
		}
		loaded[tid] = msgs
		return msgs
	}
	applyThread := func(tid string, msgs []todayMsg, allowSpokeIn bool) {
		if tid == "" || len(msgs) == 0 {
			return
		}
		index := make(map[string]int, len(msgs))
		for i, m := range msgs {
			index[m.id] = i
		}
		for _, o := range allRows {
			if str(o, "threadId") != "" {
				continue
			}
			id := str(o, "messageId")
			if id == "" && allowSpokeIn && str(o, "runThreadId") == tid && o.Val("kind") == "routine" {
				id = spokeIn(msgs, str(o, "startedAt"), str(o, "at"))
				setStr(o, "messageId", id)
			}
			i, ok := index[id]
			if !ok {
				continue
			}
			o.Set("threadId", tid)
			var files []any
			files = append(files, msgs[i].files...)
			for j := i + 1; j < len(msgs) && msgs[j].role == "assistant" && !msgs[j].text && len(msgs[j].files) > 0; j++ {
				files = append(files, msgs[j].files...)
			}
			if len(files) > 0 {
				o.Set("files", todayFiles(files))
			}
		}
	}

	// Pass 1: current main conversation (common fast path).
	if mainID != "" {
		applyThread(mainID, loadThread(mainID), true)
	}

	// Pass 2: resolve any remaining messageIds across all threads (previous
	// main conversations, project reportThreadIds, or messages created outside
	// the ±1h window).
	var missingIDs []string
	seenID := map[string]bool{}
	for _, o := range allRows {
		if str(o, "threadId") != "" {
			continue
		}
		if id := str(o, "messageId"); id != "" && !seenID[id] {
			seenID[id] = true
			missingIDs = append(missingIDs, id)
		}
	}
	if len(missingIDs) > 0 {
		located, err := locateTodayMessages(ctx, db, missingIDs)
		if err == nil && len(located) > 0 {
			extraThreads := map[string]bool{}
			for _, loc := range located {
				if loc.threadID != mainID {
					extraThreads[loc.threadID] = true
				}
			}
			for tid := range extraThreads {
				applyThread(tid, loadThread(tid), false)
			}
			// Fallback when a located message was created outside [from, to).
			for _, o := range allRows {
				if str(o, "threadId") != "" {
					continue
				}
				loc, ok := located[str(o, "messageId")]
				if !ok {
					continue
				}
				o.Set("threadId", loc.threadID)
				if len(loc.msg.files) > 0 {
					o.Set("files", todayFiles(loc.msg.files))
				}
			}
		}
	}

	// Pass 3: routines that spoke directly in a past main conversation
	// (no reportMessageId; runThreadId points at that old main thread).
	if len(pastMainIDs) > 0 {
		pastSet := make(map[string]bool, len(pastMainIDs))
		for _, id := range pastMainIDs {
			if id != "" && id != mainID {
				pastSet[id] = true
			}
		}
		pastRoutines := map[string]bool{}
		for _, o := range allRows {
			if str(o, "threadId") != "" || str(o, "messageId") != "" || o.Val("kind") != "routine" {
				continue
			}
			if tid := str(o, "runThreadId"); pastSet[tid] {
				pastRoutines[tid] = true
			}
		}
		for tid := range pastRoutines {
			applyThread(tid, loadThread(tid), true)
		}
	}
}

// spokeIn is the last assistant message with words said between start and
// a little after end: a routine run in the main conversation itself.
func spokeIn(msgs []todayMsg, start, end string) string {
	s, err1 := parseISO(start)
	e, err2 := parseISO(end)
	if err1 != nil || err2 != nil {
		return ""
	}
	lo, hi := isoOf(s.Add(-time.Second)), isoOf(e.Add(15*time.Second))
	id := ""
	for _, m := range msgs {
		if m.role == "assistant" && m.text && m.at >= lo && m.at <= hi {
			id = m.id
		}
	}
	return id
}

// todayFiles keeps a resource's path, title and description, at most 6.
func todayFiles(files []any) []any {
	var out []any
	seen := map[string]bool{}
	for _, f := range files {
		fo, _ := jsonx.AsObject(f)
		p := str(fo, "path")
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		o := jsonx.NewObject()
		o.Set("path", p)
		setStr(o, "title", str(fo, "title"))
		setStr(o, "description", str(fo, "description"))
		out = append(out, o)
		if len(out) == 6 {
			break
		}
	}
	return out
}

// TodayRows is BuildToday over the agent's state.
func (a *Agent) TodayRows(rg TodayRange) (TodayResult, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.expireLocked()
	runs := make([]*jsonx.Object, len(a.st.runs))
	for i, r := range a.st.runs {
		runs[i] = r.Clone()
	}
	aps := make([]*jsonx.Object, len(a.st.approvals))
	for i, ap := range a.st.approvals {
		aps[i] = ap.Clone()
	}
	return BuildToday(runs, aps, rg), a.settingsLocked().ThreadID
}

// setStr sets k unless v is empty (an undefined field JSON.stringify drops).
func setStr(o *jsonx.Object, k, v string) {
	if v != "" {
		o.Set(k, v)
	}
}

// BlockedHerdrRows are the followed herdr chats that wait for the user's
// input, as attention rows (only in a live window).
func BlockedHerdrRows(chats []any) []*jsonx.Object {
	var out []*jsonx.Object
	for _, c := range chats {
		co, _ := jsonx.AsObject(c)
		if str(co, "status") != "blocked" {
			continue
		}
		title := "herdr"
		if w := str(co, "workspace"); w != "" {
			title += " · " + w
		}
		sum := str(co, "title")
		if sum == "" {
			sum = str(co, "task")
		}
		at := str(co, "activeAt")
		if at == "" {
			at = str(co, "startedAt")
		}
		o := jsonx.NewObject()
		o.Set("id", "herdr:"+str(co, "paneId"))
		o.Set("kind", "herdr")
		o.Set("title", title)
		o.Set("status", "blocked")
		o.Set("summary", FirstLine(sum, 200))
		o.Set("at", at)
		setStr(o, "herdrPaneId", str(co, "paneId"))
		setStr(o, "herdrWorkspaceId", str(co, "workspaceId"))
		out = append(out, o)
	}
	return out
}
