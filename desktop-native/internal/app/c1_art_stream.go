package app

// Files the agent is writing, as Chat.tsx feeds them to the dock
// (updateStreamingFile / removeStreamingFile / clearStreamingFiles) and the
// presentation checkpoints it follows (getPresentationToolProgress):
//
//   - a Write tool call whose input carries file_path and some content is
//     a streaming file until its output lands; while the thread generates,
//     the first sight of each path selects it in the Files tab;
//   - the explorer shows it (merged into the tree when it is new) with a
//     spinner and "Writing...", opens its folders until the person folds
//     one, and the preview shows the streamed text with a caret;
//   - a PresentationUpsertSlide output selects the deck it wrote, and the
//     first one in a thread opens the dock on Files with the explorer
//     folded.

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
)

const (
	c1ArtStreamThrottle = 50 * time.Millisecond // STREAMING_UPDATE_THROTTLE_MS
	c1ArtStreamMinChars = 30                    // STREAMING_UPDATE_MIN_CHARS
)

// c1ArtStreamFile is StreamingFile.
type c1ArtStreamFile struct {
	callID    string
	raw       string // input.file_path as the agent wrote it
	path      string // the dock's path for it: workspace-relative, or absolute outside
	content   string
	streaming bool // input-streaming (the input is still arriving)
	ver       int
	at        time.Time // last update, for the throttle
	atLen     int
}

// c1ArtPresProgress is PresentationToolProgress.
type c1ArtPresProgress struct {
	presentationID string
	outputPath     string
	revision       float64
	slideID        string
	slideCount     int
}

type c1ArtWriteInput struct {
	n       int
	path    string
	content string
	ok      bool
}

type c1ArtStream struct {
	threadID string
	dataOf   *api.ThreadWithMessages
	genWas   bool
	wsWas    string
	rescanAt time.Time

	files        []c1ArtStreamFile
	ver          int
	inputs       map[string]c1ArtWriteInput // decoded Write inputs, by call (and input length)
	autoSelected string
	presDone     map[string]bool
	presOpened   bool
	progress     *c1ArtPresProgress

	userCollapsed bool
	wasStreaming  bool

	// the merged tree
	treeOf  []*api.ArtFileNode
	treeSig string
	tree    []*api.ArtFileNode
	sigBuf  strings.Builder

	// the preview
	viewPath string // the view the stream last fed
	viewVer  int
}

func (st *c1ArtStream) reset(threadID string) {
	*st = c1ArtStream{threadID: threadID, ver: st.ver}
}

// c1ArtStreamFrame rescans the thread's last assistant message when it
// changed (setMessages swaps the data pointer on every live write).
func (a *App) c1ArtStreamFrame(c *ui.Context) {
	s := a.artS()
	cs := a.c1Art()
	st := &cs.stream
	if st.threadID != a.current {
		st.reset(a.current)
	}
	var data *api.ThreadWithMessages
	if ts := a.states[a.current]; ts != nil {
		data = ts.data
	}
	gen := a.generating[a.current]
	ws := ""
	if s.threadID == a.current {
		ws = s.wsID
	}
	now := c.Now()
	due := !st.rescanAt.IsZero() && !now.Before(st.rescanAt)
	if data == st.dataOf && gen == st.genWas && ws == st.wsWas && !due {
		if !st.rescanAt.IsZero() {
			c.After(st.rescanAt.Sub(now))
		}
		a.c1ArtStreamExpand(s)
		return
	}
	st.dataOf, st.genWas, st.wsWas, st.rescanAt = data, gen, ws, time.Time{}
	if ws != "" && data != nil {
		a.c1ArtStreamScan(c, s, st, data, gen, now)
	}
	if !gen && len(st.files) > 0 {
		st.files = st.files[:0]
		st.ver++
	}
	if !gen {
		st.autoSelected = ""
		clear(st.inputs)
	}
	a.c1ArtStreamExpand(s)
}

func (a *App) c1ArtStreamScan(c *ui.Context, s *artState, st *c1ArtStream, data *api.ThreadWithMessages, gen bool, now time.Time) {
	var last *api.Message
	for i := len(data.Messages) - 1; i >= 0; i-- {
		if data.Messages[i].Message.Role == "assistant" {
			last = &data.Messages[i]
			break
		}
	}
	if last == nil {
		return
	}
	if st.inputs == nil {
		st.inputs = map[string]c1ArtWriteInput{}
	}
	for i := range last.Message.Parts {
		part := &last.Message.Parts[i]
		if !part.IsTool() {
			continue
		}
		name := part.Tool()
		if pr := c1ArtPresentationProgress(name, part.State, part.Output); pr != nil {
			if st.presDone == nil {
				st.presDone = map[string]bool{}
			}
			if !st.presDone[part.ToolCallID] {
				st.presDone[part.ToolCallID] = true
				st.progress = pr
				st.autoSelected = pr.outputPath
				a.c1ArtStreamSelect(s, pr.outputPath)
				a.c1Art().ppt.revision++ // selectFile's revision bump: the deck refreshes
				if !st.presOpened {
					st.presOpened = true
					a.artOpen(artTabFiles)
					a.artSetExplorerCollapsed(s, true)
				}
			}
			continue
		}
		if name != "Write" {
			continue
		}
		in, ok := st.inputs[part.ToolCallID]
		if !ok || in.n != len(part.Input) {
			in = c1ArtDecodeWrite(part.Input)
			st.inputs[part.ToolCallID] = in
		}
		// file_path may still be arriving: wait for content.
		if !in.ok || in.content == "" {
			continue
		}
		switch part.State {
		case "input-streaming", "input-available":
			if st.autoSelected != in.path && gen {
				st.autoSelected = in.path
				a.c1ArtStreamSelect(s, in.path)
			}
			idx := -1
			for j := range st.files {
				if st.files[j].callID == part.ToolCallID {
					idx = j
					break
				}
			}
			streaming := part.State == "input-streaming"
			if idx >= 0 {
				f := &st.files[idx]
				if part.State != "input-available" && now.Sub(f.at) < c1ArtStreamThrottle && len(in.content)-f.atLen < c1ArtStreamMinChars {
					// Throttled: look again once the window passes.
					if at := f.at.Add(c1ArtStreamThrottle); st.rescanAt.IsZero() || at.Before(st.rescanAt) {
						st.rescanAt = at
						c.After(at.Sub(now))
					}
					continue
				}
				if f.content != in.content || f.streaming != streaming {
					f.content, f.streaming, f.raw = in.content, streaming, in.path
					f.path = a.c1ArtStreamPath(s, in.path)
					st.ver++
					f.ver = st.ver
				}
				f.at, f.atLen = now, len(in.content)
				continue
			}
			st.ver++
			st.files = append(st.files, c1ArtStreamFile{callID: part.ToolCallID, raw: in.path, path: a.c1ArtStreamPath(s, in.path),
				content: in.content, streaming: streaming, ver: st.ver, at: now, atLen: len(in.content)})
		case "output-available", "output-error":
			for j := range st.files {
				if st.files[j].callID == part.ToolCallID {
					st.files = append(st.files[:j], st.files[j+1:]...)
					st.ver++
					break
				}
			}
			delete(st.inputs, part.ToolCallID)
		}
	}
}

func c1ArtDecodeWrite(raw json.RawMessage) c1ArtWriteInput {
	out := c1ArtWriteInput{n: len(raw)}
	var in struct {
		FilePath *string `json:"file_path"`
		Content  any     `json:"content"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &in) != nil || in.FilePath == nil {
		return out
	}
	out.ok = true
	out.path = *in.FilePath
	if s, ok := in.Content.(string); ok {
		out.content = s
	}
	return out
}

// c1ArtPresentationProgress is getPresentationToolProgress.
func c1ArtPresentationProgress(tool, state string, output json.RawMessage) *c1ArtPresProgress {
	if tool != "PresentationUpsertSlide" || state != "output-available" || len(output) == 0 {
		return nil
	}
	var v map[string]any
	if json.Unmarshal(output, &v) != nil {
		// A JSON string holding the object (objectOutput).
		var s string
		if json.Unmarshal(output, &s) != nil || json.Unmarshal([]byte(s), &v) != nil {
			return nil
		}
	}
	pid, ok1 := v["presentation_id"].(string)
	out, ok2 := v["output_path"].(string)
	rev, ok3 := v["revision"].(float64)
	sid, ok4 := v["slide_id"].(string)
	n, ok5 := v["slide_count"].(float64)
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !strings.HasSuffix(strings.ToLower(out), ".pptx") {
		return nil
	}
	return &c1ArtPresProgress{presentationID: pid, outputPath: out, revision: rev, slideID: sid, slideCount: int(n)}
}

// c1ArtStreamPath is the dock's path for a written file.
func (a *App) c1ArtStreamPath(s *artState, raw string) string {
	return c1ArtDockPath(raw, s.wsPath) // c1_art_dockpath.go
}

// c1ArtStreamSelect is selectFile for a file the agent wrote: its folder
// opens in the tree, and its content loads (or, while it streams, the
// stream shows).
func (a *App) c1ArtStreamSelect(s *artState, raw string) {
	path := a.c1ArtStreamPath(s, raw)
	if path == "" {
		return
	}
	st := &s.files
	if st.expanded == nil {
		st.expanded = map[string]bool{}
	}
	if !c1ArtIsAbs(path) {
		for _, d := range artParentDirs(path) {
			st.expanded[d] = true
		}
		st.reveal = path
	}
	a.artSelectFile(s, path)
}

// c1ArtStreamExpand opens the folders of the files being written, until
// the person folds one while they are (the flag resets when they end).
func (a *App) c1ArtStreamExpand(s *artState) {
	st := &a.c1Art().stream
	streaming := len(st.files) > 0
	if st.wasStreaming && !streaming {
		st.userCollapsed = false
	}
	st.wasStreaming = streaming
	if !streaming || st.userCollapsed || s.files.expanded == nil {
		return
	}
	for i := range st.files {
		p := st.files[i].path
		if c1ArtIsAbs(p) {
			continue
		}
		for j := 0; j < len(p); j++ {
			if p[j] == '/' && !s.files.expanded[p[:j]] {
				s.files.expanded[p[:j]] = true
			}
		}
	}
}

// c1ArtUserCollapsed is the explorer's fold while files stream.
func (a *App) c1ArtUserCollapsed() {
	if st := &a.c1Art().stream; len(st.files) > 0 {
		st.userCollapsed = true
	}
}

// c1ArtStreamFileAt is the streaming file the dock shows at path.
func (a *App) c1ArtStreamFileAt(path string) *c1ArtStreamFile {
	st := &a.c1Art().stream
	if path == "" {
		return nil
	}
	for i := len(st.files) - 1; i >= 0; i-- {
		if st.files[i].path == path || st.files[i].raw == path {
			return &st.files[i]
		}
	}
	return nil
}

// c1ArtRowStreaming is the explorer row's streaming state.
func (a *App) c1ArtRowStreaming(path string) bool {
	return len(a.c1Art().stream.files) > 0 && a.c1ArtStreamFileAt(path) != nil
}

// c1ArtViewStreaming is the preview's isStreaming.
func (a *App) c1ArtViewStreaming(v *artFileView) bool {
	f := a.c1ArtStreamFileAt(v.path)
	return f != nil && f.streaming
}

// c1ArtStreamTree is mergeStreamingFilesWithTree: new files the agent is
// writing join the tree where they will land. The tree is copied only
// along the paths that change, and only when the set does.
func (a *App) c1ArtStreamTree(s *artState, nodes []*api.ArtFileNode) []*api.ArtFileNode {
	st := &a.c1Art().stream
	if len(st.files) == 0 {
		return nodes
	}
	b := &st.sigBuf
	b.Reset()
	for i := range st.files {
		p := st.files[i].path
		if c1ArtIsAbs(p) || p == "" || artFindNode(nodes, p) != nil {
			continue
		}
		b.WriteString(p)
		b.WriteByte(0)
	}
	if b.Len() == 0 {
		return nodes
	}
	sig := b.String()
	if st.tree != nil && sig == st.treeSig && c1ArtSameNodes(st.treeOf, nodes) {
		return st.tree
	}
	out := nodes
	for _, p := range strings.Split(strings.TrimSuffix(sig, "\x00"), "\x00") {
		out = c1ArtInsertNode(out, strings.Split(p, "/"), p)
	}
	st.treeOf, st.treeSig, st.tree = nodes, sig, out
	return out
}

func c1ArtSameNodes(a, b []*api.ArtFileNode) bool {
	return len(a) == len(b) && (len(a) == 0 || a[0] == b[0] && a[len(a)-1] == b[len(b)-1])
}

// c1ArtInsertNode is insertNodeAtPath.
func c1ArtInsertNode(tree []*api.ArtFileNode, parts []string, full string) []*api.ArtFileNode {
	if len(parts) == 0 {
		return tree
	}
	cur, rest := parts[0], parts[1:]
	for i, n := range tree {
		if n.Name != cur {
			continue
		}
		if len(rest) > 0 && n.Type == "directory" {
			cp := *n
			cp.Children = c1ArtInsertNode(n.Children, rest, full)
			out := append([]*api.ArtFileNode(nil), tree...)
			out[i] = &cp
			return out
		}
		return tree
	}
	out := append(make([]*api.ArtFileNode, 0, len(tree)+1), tree...)
	if len(rest) == 0 {
		return append(out, &api.ArtFileNode{Name: cur, Path: full, Type: "file"})
	}
	dir := strings.Join(strings.Split(full, "/")[:len(strings.Split(full, "/"))-len(rest)], "/")
	return append(out, &api.ArtFileNode{Name: cur, Path: dir, Type: "directory", Children: c1ArtInsertNode(nil, rest, full)})
}

// c1ArtStreamView puts the streamed text in the preview of a file being
// written, and reloads the file from disk once the write is done.
func (a *App) c1ArtStreamView(s *artState) {
	st := &a.c1Art().stream
	v := &s.files.view
	f := a.c1ArtStreamFileAt(v.path)
	if e := s.files.edit; e != nil {
		if f == nil {
			return
		}
		if e.active() {
			e.changedOnDisk()
			return // keep the user's draft visible while the agent writes
		}
		s.files.edit = nil
	}
	if f == nil {
		if st.viewPath != "" {
			if st.viewPath == v.path {
				v.content = nil // do not start an editor on an unconfirmed stream snapshot
				a.artLoadFile(s, v.path, false)
			}
			st.viewPath, st.viewVer = "", 0
		}
		return
	}
	if artPreviewKind(f.path) != artKindText {
		return
	}
	v.kind = artKindText
	v.missing, v.loading, v.err = false, false, ""
	if st.viewPath != v.path || st.viewVer != f.ver || v.content == nil {
		v.content = &api.ArtFileContent{Content: f.content, Path: v.path}
		st.viewPath, st.viewVer = v.path, f.ver
		if f.streaming {
			a.c1ArtFollow(s, true)
		}
	}
}
