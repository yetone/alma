package herdrtranscript

import (
	"strconv"
	"strings"
)

// nicobailon/pi-subagents has one tool call per launch, but one Pi session
// per child. Keep the original call and row ids for the first child, and
// use SingleResult.index (launch order, not result order) for the others.
type piChild struct {
	call, run, childRun, file string
	index, count              int
	// Explicit child evidence outranks the workflow's dispatch outcome.
	ownStatus bool
}

func piField(v any, key string) string {
	s, _ := get(v, key).(string)
	return s
}

func piChildID(id string, index int) string {
	if index == 0 {
		return id
	}
	return id + ":pi:" + strconv.Itoa(index)
}

func piTasks(args any) []any {
	if tasks, ok := isArr(get(args, "tasks")); ok {
		return tasks
	}
	if piField(args, "agent") != "" && piField(args, "task") != "" {
		return []any{args}
	}
	return nil
}

func (p *parser) piLaunch(call, row, at string, args any) bool {
	tasks := piTasks(args)
	if call == "" || len(tasks) == 0 {
		return false
	}
	for i, task := range tasks {
		// Pi can repeat a launch after the result supplied its run id.
		if p.find(piChildID(call, i)) == nil {
			p.piCard(piChild{call: call, index: i, count: len(tasks)}, row, at, task)
		}
	}
	return true
}

func (p *parser) piCard(child piChild, row, at string, task any) *Item {
	id := piChildID(child.call, child.index)
	it := p.call(id)
	if it == nil {
		it = &Item{ID: piChildID(row, child.index), Kind: "tool", Time: at, Tool: newTool("id", id, "name", "Agent", "done", false)}
		p.local[id] = it
		p.push(it)
	}
	it.piChild = &child
	tool := it.Tool
	kind := piOr(get(task, "agent"), get(tool.Input(), "subagent_type"))
	prompt := piOr(get(task, "task"), get(tool.Input(), "prompt"))
	title := piOr(get(task, "label"), get(tool.Input(), "description"), get(task, "description"), get(task, "taskInfo"), prompt, kind)
	tool.set("input", trimInput(obj("subagent_type", kind, "description", title, "prompt", prompt)))
	tool.set("summary", get(tool.Input(), "description"))
	return it
}

// structured-workflow-scripts assigns task-1, task-2, ... in launch order.
// workflowDetailsResults flattens single runs whose local indices are all
// zero. For older parallel runs use unique indices, else keep array order.
func piChildrenByIndex(rows []any, count int) []any {
	out := make([]any, count)
	for i, r := range rows {
		key := piField(r, "workflowKey")
		if n, err := strconv.Atoi(strings.TrimPrefix(key, "task-")); strings.HasPrefix(key, "task-") && err == nil && n > 0 && n <= count {
			i = n - 1
		} else if idx, ok := get(r, "index").(float64); ok && idx >= 0 && idx < float64(count) && idx == float64(int(idx)) {
			i = int(idx)
		}
		if out[i] != nil {
			clear(out)
			copy(out, rows)
			break
		}
		out[i] = r
	}
	return out
}

func piTerminal(status string) (done, failed bool) {
	switch status {
	case "complete", "completed":
		return true, false
	case "failed", "stopped", "rejected", "partial", "paused", "cancelled", "error":
		return true, true
	}
	return false, false
}

// A successful async tool result acknowledges the launch. Only the run's
// own status or notification ends it. A parallel call may have mixed results.
func (p *parser) piResult(call, row, at string, args, details any, text string, failed, nested bool) {
	run := piField(details, "asyncId")
	background := run != "" || nested
	if run == "" {
		run = piField(details, "runId")
	}
	var status any
	if background && !failed && !p.t.noJobs {
		status = piRunStatus(p.t.Path, call, run)
		if run == "" {
			run = piField(status, "runId")
		}
	}
	// Once the per-call index expires there is no way to pair a script's
	// acknowledgement with a run. Let its persisted notification supply the
	// card instead of leaving a second, permanently running copy.
	if nested && !failed && run == "" {
		return
	}
	steps, _ := isArr(get(status, "steps"))
	results, _ := isArr(get(details, "results"))
	tasks := piTasks(args)
	count := max(len(tasks), len(steps), len(results))
	if first := p.call(call); first != nil {
		if first.piChild == nil {
			return
		}
		count = max(count, first.piChild.count)
		row, at = first.ID, first.Time
	} else if is(details, "mode", "management") {
		return
	} else if run != "" {
		count = max(count, 1)
	}
	byIndex := piChildrenByIndex(results, count)
	steps = piChildrenByIndex(steps, count)
	for i := 0; i < count; i++ {
		child := piChild{call: call, run: run, index: i, count: count}
		step := steps[i]
		task := step
		if i < len(tasks) {
			task = tasks[i]
		}
		child.file, child.childRun = piField(step, "sessionFile"), piField(step, "runId")
		r := byIndex[i]
		if r != nil {
			task = r
			child.file, child.childRun = piField(r, "sessionFile"), piField(r, "runId")
		}
		it := p.piCard(child, row, at, task)
		// A detach receipt uses exitCode -2, even though the child keeps
		// running until its foreground completion notification.
		if get(r, "detached") == true || background && !failed {
			it.Tool.set("background", true)
			it.piSettle(status, step)
			continue
		}
		output, bad := text, failed
		if r != nil {
			if code, ok := get(r, "exitCode").(float64); ok {
				bad = code != 0
			}
			bad = bad || truthy(get(r, "error")) || truthy(get(r, "timedOut")) || truthy(get(r, "interrupted"))
			if s, ok := piOr(get(r, "finalOutput"), get(r, "error")).(string); ok || count > 1 {
				output = s
			}
		}
		setResult(it.Tool, output, nil, orFalsy(bad))
	}
	if count > 0 {
		p.piReplayEarly(p.call(call))
	}
}

func (it *Item) piSettle(status, step any) bool {
	// A completed workflow may have only dispatched its children.
	state := piField(step, "status")
	if state == "" {
		if it.piChild.ownStatus {
			return false
		}
		state = piField(status, "state")
	} else {
		it.piChild.ownStatus = true
	}
	done, bad := piTerminal(state)
	if done {
		setResult(it.Tool, piField(step, "error"), nil, orFalsy(bad))
	}
	return done
}

// RefreshPiSubagents reads each watched run once. Codemode can acknowledge
// a launch before the status file lists the children. The first step fills
// in that card and the rest get the same ids as a fresh transcript read.
func RefreshPiSubagents(parent string, items []*Item) (updates []*Item, err error) {
	defer guard(&err)
	p := (&Transcript{Path: parent, Format: Pi}).newParser(nil)
	for _, it := range items {
		if it.piChild != nil && it.Tool.Background() && !it.Tool.Done() {
			p.local[it.Tool.ID()] = it
		}
	}
	seen := map[string]bool{}
	for _, it := range items {
		ch := it.piChild
		if ch == nil || ch.run == "" || seen[ch.run] || it.Tool.Done() {
			continue
		}
		seen[ch.run] = true
		status := piRunStatus(parent, ch.call, ch.run)
		if status == nil {
			continue
		}
		steps, _ := isArr(get(status, "steps"))
		count := max(ch.count, len(steps))
		row := strings.TrimSuffix(it.ID, piChildID("", ch.index))
		for i, step := range piChildrenByIndex(steps, count) {
			current := p.local[piChildID(ch.call, i)]
			if current == nil && i < ch.count {
				continue // already completed and no longer watched
			}
			child := piChild{call: ch.call, run: ch.run, index: i, count: count}
			var kind, title string
			if current != nil {
				child = *current.piChild
				child.count = count
				kind, title = piField(current.Tool.Input(), "subagent_type"), current.Tool.Summary()
			}
			if id := piField(step, "runId"); id != "" {
				child.childRun = id
			}
			next := p.piCard(child, row, it.Time, step)
			next.Tool.set("background", true)
			if next.piSettle(status, step) || current == nil || title != next.Tool.Summary() || kind != piField(next.Tool.Input(), "subagent_type") {
				updates = append(updates, next)
			}
		}
	}
	return updates, nil
}

// Codemode persists compact (sometimes truncated) argument previews, not
// the script's nested results. Never infer launches from JavaScript or text.
func (p *parser) piCodemode(details any, at string, outer *Item) {
	calls, _ := isArr(get(details, "calls"))
	for _, c := range calls {
		id := piField(c, "id")
		if !is(c, "name", "subagent") || id == "" || strings.HasSuffix(id, "/?") {
			continue
		}
		args := get(c, "args")
		if raw, ok := args.(string); ok {
			args, _ = parseJSONString(raw)
		}
		_, failed := piTerminal(piField(c, "status"))
		p.piResult(id, "pi-subagent:"+id, at, args, get(c, "details"), piField(c, "error"), failed, true)
		if !failed && outer != nil && p.find(id) == nil && len(outer.piMissing) < piIndexLimit {
			outer.piMissing = append(outer.piMissing, piIndexCall{id: id, at: at, args: args, left: 5})
		}
	}
}

const piIndexLimit = 32

type piIndexCall struct {
	id, at string
	args   any
	left   int
}

// PiIndexWatch is local to an open stream. A missing index is invisible
// and retried for five agent checks, even if the parent stays quiet.
type PiIndexWatch map[string]piIndexCall

func (w *PiIndexWatch) Add(it *Item) {
	for _, call := range it.piMissing {
		if *w == nil {
			*w = make(PiIndexWatch)
		}
		if _, ok := (*w)[call.id]; !ok && len(*w) < piIndexLimit {
			(*w)[call.id] = call
		}
	}
}

func (w PiIndexWatch) Retry(t *Transcript, tools map[string]*Item) (updates []*Item, err error) {
	defer guard(&err)
	p := t.newParser(tools)
	for id, call := range w {
		delete(w, id)
		if p.find(id) != nil {
			continue
		}
		status := piRunStatus(t.Path, id, "")
		run := piField(status, "runId")
		if run == "" {
			call.left--
			if call.left > 0 {
				w[id] = call
			}
			continue
		}
		if len(p.piMatches(run)) == 0 {
			p.piResult(id, "pi-subagent:"+id, call.at, call.args, obj("asyncId", run), "", false, true)
		}
	}
	return p.done(), nil
}

func (p *parser) piMatches(run string) []*Item {
	var matches []*Item
	for _, items := range []map[string]*Item{p.tools, p.local} {
		for _, it := range items {
			if ch := it.piChild; ch != nil && (ch.run == run || ch.childRun == run) {
				matches = append(matches, it)
			}
		}
	}
	return matches
}

// Do not pair by agent or prompt. Hold an unmatched completion on a
// pending launch until the receipt names the run, even across ReadFrom.
func (p *parser) piDeferNotice(notice any) bool {
	for _, items := range []map[string]*Item{p.tools, p.local} {
		for _, it := range items {
			if it.Tool == nil || it.Tool.Done() {
				continue
			}
			ch := it.piChild
			if it.Tool.Name() == "codemode" || ch != nil && ch.index == 0 && ch.run == "" && !it.Tool.Background() {
				it.piEarly = append(it.piEarly, notice)
				return true
			}
		}
	}
	return false
}

func (p *parser) piReplayEarly(it *Item) {
	if len(it.piEarly) != 0 {
		early := it.piEarly
		it.piEarly = nil
		p.piNotify(obj("customType", "subagent-notify", "details", obj("runs", early)), it.Time)
	}
}

func (p *parser) piNotify(msg any, at string) {
	if !is(msg, "customType", "subagent-notify") {
		return
	}
	runs, _ := isArr(get(get(msg, "details"), "runs"))
	for _, notice := range runs {
		run := piField(notice, "runId")
		done, failed := piTerminal(piField(notice, "status"))
		if run == "" || !done {
			continue
		}
		children, _ := isArr(get(notice, "childRuns"))
		if len(children) == 0 {
			children, _ = isArr(get(notice, "childOutputs"))
		}
		matches := p.piMatches(run)
		if len(matches) == 0 && p.piDeferNotice(notice) {
			continue
		}
		if len(matches) == 0 {
			// Notifications can outlive Codemode's index or be the only
			// record of an RPC spawn. Keep stable ids across replays.
			id := "pi-run:" + run
			args := obj("tasks", []any{notice})
			if len(children) > 0 {
				args.Set("tasks", piChildrenByIndex(children, len(children)))
			}
			p.piResult(id, id, at, args, obj("asyncId", run), "", false, false)
			matches = p.piMatches(run)
		}
		// A short parallel run can notify before even the first status
		// refresh. Grow the original launch in place, using the same ids
		// and task order as the poller, before applying child outcomes.
		if len(matches) > 0 && len(children) > matches[0].piChild.count && matches[0].piChild.run == run {
			first := matches[0]
			launch := *first.piChild
			row := strings.TrimSuffix(first.ID, piChildID("", launch.index))
			matches = nil
			for i, task := range piChildrenByIndex(children, len(children)) {
				ch := piChild{call: launch.call, run: run, index: i, count: len(children)}
				if current := p.find(piChildID(launch.call, i)); current != nil && current.piChild != nil {
					ch = *current.piChild
					ch.count = len(children)
				}
				it := p.piCard(ch, row, first.Time, task)
				it.Tool.set("background", true)
				matches = append(matches, it)
			}
		}
		byID := map[string]any{}
		for _, child := range children {
			if id := piField(child, "runId"); id != "" && id != "unavailable" {
				byID[id] = child
			}
		}
		children = piChildrenByIndex(children, max(len(children), len(matches)))
		for _, it := range matches {
			ch := *it.piChild
			bad := failed
			child := byID[ch.childRun]
			if child == nil && ch.index < len(children) && ch.run == run {
				child = children[ch.index]
			}
			if child != nil {
				if id := piField(child, "runId"); id != "" && id != "unavailable" {
					ch.childRun = id
					it.piChild = &ch
				}
				if done, childFailed := piTerminal(piField(child, "status")); done {
					bad = childFailed
					if !ch.ownStatus && it.Tool.Done() && it.Tool.IsError() != bad {
						p.call(it.Tool.ID())
						it.Tool.set("is_error", orFalsy(bad))
					}
					ch.ownStatus = true
					it.piChild = &ch
				} else if is(child, "status", "running") || is(child, "status", "pending") {
					if !ch.ownStatus && it.Tool.Done() {
						p.call(it.Tool.ID())
						it.Tool.set("done", false)
						it.Tool.set("is_error", undef)
					}
					ch.ownStatus = true
					it.piChild = &ch
					continue
				}
			}
			if ch.count == 1 && is(notice, "sessionLabel", "Session file") {
				ch.file = piField(notice, "sessionValue")
				it.piChild = &ch
			}
			if !it.Tool.Done() {
				p.call(it.Tool.ID())
				setResult(it.Tool, piField(notice, "error"), nil, orFalsy(bad))
			}
		}
	}
}
