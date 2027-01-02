package ui

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/internal/text"
)

type editKind uint8

const (
	editKey editKind = iota
	editInsert
	editCompose
	editCommand
)

type editEvent struct {
	kind  editKind
	mods  Modifiers
	key   Key
	text  string
	caret int
	// replace makes an insertion or a composition take the runes from to
	// to instead of the selection, as an input method asked.
	replace  bool
	from, to int
}

// editor is the state of a text input: the text, the caret, the selection,
// the composition of an input method, undo history and what the last frame
// laid out.
type editor struct {
	buf       buffer
	graphemes graphemes
	editorSelection
	compose            string
	composeCaret       int
	composeSelected    TextInputRange
	compositionActive  bool // one undo transaction for preedit and its commit
	client             *widgetTextInput
	value              *string
	nativeDirty        bool
	nativeValue        string // bound value before the next widget build publishes input
	document           *TextBuffer
	published          TextSnapshot
	bufferDirty        bool
	nativeBufferBefore TextSnapshot
	queue              []editEvent
	multiline          bool
	readOnly           bool   // selectable text: selected and copied, not edited
	source             string // the text of selectable text
	password           bool
	// onPaste sees a paste before it is inserted (OnPaste).
	onPaste func(text string) bool
	// onTextKey sees a key before the editor takes it (OnTextKey).
	onTextKey func(k TextKey) bool
	// onTextCommit adjusts text the user typed or committed (OnTextCommit). (alma patch)
	onTextCommit func(TextCommit) (string, int)
	// keying is set while onTextKey runs, as the TextKey numbered keySeq
	// is valid.
	keying bool
	keySeq uint64
	// leaveEmptyBackspace leaves Backspace to shortcuts while the text is
	// empty, as a token field's input does to take out a token.
	leaveEmptyBackspace bool
	// shown are the options the build before set, of the input the user
	// typed in, which its edits apply by (see withShown).
	shown editorOptions
	// lines are a text area's least and most lines (Lines), as high as its
	// wrapped text between them; zero for the paragraphs, at least three.
	lines       [2]int
	placeholder string
	// Placeholder color is paint-only and reset by each widget build.
	placeholderColor    Color
	placeholderColorSet bool
	// caretWidth is paint-only, in DIPs, and reset by each widget build.
	caretWidth float32
	// plainSelection keeps selected text in its own color instead of the
	// theme's SelectionText; paint-only, reset by each widget build.
	plainSelection bool
	// ranges style runs of the text (TextRanges): as given until apart is
	// set, then merged into runs apart, sorted by Start (sortRanges).
	ranges []TextRange
	apart  bool
	// boxes are the TextBoxes of the frame (textinput_boxes.go).
	boxes []TextBox
	merge rangeMerge
	// paintStyles, paintSpans, paintEnds and painted hold what rangeSpans returns to
	// paint a text, used again for the next: painting keeps none.
	paintStyles []text.Span
	paintSpans  []Span
	paintEnds   []int
	painted     spanPaint
	// layout is what the last frame laid out of a single-line input or a
	// selectable text; area lays out a text area (textarea.go).
	layout           *text.Layout
	layoutVersion    uint64
	layoutGeneration uint64
	layoutCompose    string
	layoutPassword   bool
	area             *area
	// display maps runes of the text to runes of the layout, which shows
	// bullets for passwords and holds the composition.
	scrollX          float32
	originX, originY float32 // content box, relative to the element
	desiredX         float32
	hasDesired       bool
	undo, redo       []undoStep
	lastEdit         time.Time
	// now is the time, the engine's (engine.now), for what depends on it.
	now       func() time.Time
	coalesce  bool
	dragging  bool
	dragUnit  int // 1 rune, 2 word, 3 line
	dragStart [2]int
	// dragScrollAt is when a drag past a text area's edge last scrolled it
	// (scrollEditorDrag), zero while none does. (alma patch)
	dragScrollAt time.Time
	pressMods    Modifiers
	contentW     float32
}

func newEditor(now func() time.Time) *editor { return &editor{now: now} }

func (ed *editor) String() string { return ed.buf.string() }

// edit replaces the runes from a to z with s, and tells the area.
func (ed *editor) edit(a, z int, s string) {
	first, old, after := ed.buf.replace(a, z, s)
	if ed.area != nil {
		ed.area.edited(&ed.buf, first, old, after)
	}
}

// editorOptions are the options of a text input that its fluent methods
// set in each build and its edits follow.
type editorOptions struct {
	readOnly, password bool
	onPaste            func(text string) bool
	onTextKey          func(k TextKey) bool
	onTextCommit       func(TextCommit) (string, int) // alma patch
}

// rebuild starts a build of the input: what the build before set becomes
// the options its pending edits apply by, and this build's start from
// the defaults.
func (ed *editor) rebuild() {
	ed.shown = editorOptions{ed.readOnly, ed.password, ed.onPaste, ed.onTextKey, ed.onTextCommit}
	ed.readOnly, ed.password, ed.lines, ed.onPaste, ed.onTextKey, ed.onTextCommit = false, false, [2]int{}, nil, nil, nil
	ed.placeholderColorSet = false
	ed.caretWidth = 1
	ed.plainSelection = false
}

// withShown runs fn, which applies the user's edits, with the options of
// the build the user typed in: input reaches an input as its constructor
// returns, before this build's ReadOnly or OnPaste, and follows what the
// user saw.
func (ed *editor) withShown(fn func()) {
	now := editorOptions{ed.readOnly, ed.password, ed.onPaste, ed.onTextKey, ed.onTextCommit}
	o := ed.shown
	ed.readOnly, ed.password, ed.onPaste, ed.onTextKey, ed.onTextCommit = o.readOnly, o.password, o.onPaste, o.onTextKey, o.onTextCommit
	fn()
	ed.readOnly, ed.password, ed.onPaste, ed.onTextKey, ed.onTextCommit = now.readOnly, now.password, now.onPaste, now.onTextKey, now.onTextCommit
}

func (ed *editor) insert(s string) { ed.insertText(s, false) }

// insertText inserts s, as insert; with commit, text the user typed or an
// input method committed, onTextCommit may adjust it and the caret.
func (ed *editor) insertText(s string, commit bool) {
	if ed.readOnly {
		return
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	a, b := ed.selection()
	ranges := ed.selectedRanges()
	ed.record(a == b && utf8.RuneCountInString(s) == 1)
	adjust := commit && !ed.password && ed.onTextCommit != nil
	if len(ranges) == 0 {
		start := ed.caret
		out, caret := s, utf8.RuneCountInString(s)
		if adjust {
			out, caret = ed.adjustCommit(start, start, s)
		}
		ed.replace(start, start, out)
		if adjust {
			ed.placeCaret(start, caret)
		}
	} else if len(ranges) == 1 {
		r := ranges[0]
		out, caret := s, utf8.RuneCountInString(s)
		if adjust {
			out, caret = ed.adjustCommit(r.Start, r.End, s)
		}
		ed.replace(r.Start, r.End, out)
		if adjust {
			ed.placeCaret(r.Start, caret)
		}
	} else {
		// A visual selection in mixed-direction text can be several
		// discontiguous ranges. The caret and the hook see the contiguous
		// cluster the text is inserted into, not the unselected gaps.
		start, end := ranges[0].Start, ranges[0].End
		for _, r := range ranges[1:] {
			if r.Start > end {
				break
			}
			end = max(end, r.End)
		}
		out, caret := s, utf8.RuneCountInString(s)
		if adjust {
			out, caret = ed.adjustCommit(start, end, s)
		}
		for i := len(ranges) - 1; i >= 0; i-- {
			r := ranges[i]
			insert := ""
			if i == 0 {
				insert = out
			}
			ed.replace(r.Start, r.End, insert)
		}
		if adjust {
			ed.placeCaret(start, caret)
		}
	}
	ed.hasDesired = false
}

// adjustCommit asks onTextCommit for the text replacing start..end and
// where the caret goes after it, in runes from start.
func (ed *editor) adjustCommit(start, end int, s string) (string, int) {
	n := utf8.RuneCountInString(s)
	if ed.onTextCommit == nil {
		return s, n
	}
	out, caret := ed.onTextCommit(TextCommit{Text: ed.buf.string(), Start: start, End: end, Insert: s})
	m := utf8.RuneCountInString(out)
	if caret < 0 || caret > m {
		caret = m
	}
	return out, caret
}

// placeCaret puts the caret caret runes after start, where a commit left
// it, and records that after the undo step so redo puts it there too.
func (ed *editor) placeCaret(start, caret int) {
	ed.caret = start + caret
	ed.anchor = ed.caret
	ed.visualSelection, ed.selected = false, nil
	if n := len(ed.undo); n > 0 {
		ed.undo[n-1].caretAfter, ed.undo[n-1].anchorAfter = ed.caret, ed.anchor
		ed.undo[n-1].selectionAfter = ed.editorSelection.clone()
	}
}

func (ed *editor) deleteRange(a, b int) {
	if a == b || ed.readOnly {
		return
	}
	ed.record(false)
	ed.replace(a, b, "")
	ed.hasDesired = false
}

func (ed *editor) commitCompose() { ed.commitComposeText(false) }

// commitComposeText puts the composition into the text. With commit, it
// is the user's final commit, which onTextCommit may adjust; an input
// method's intermediate commit leaves the text as composed.
func (ed *editor) commitComposeText(commit bool) {
	if ed.compose != "" {
		s := ed.compose
		ed.compose = ""
		start := ed.caret
		adjust := commit && !ed.readOnly && !ed.password && ed.onTextCommit != nil
		out, caret := s, utf8.RuneCountInString(s)
		if adjust {
			out, caret = ed.adjustCommit(start, start, s)
		}
		ed.replace(start, start, out)
		if adjust {
			ed.placeCaret(start, caret)
		}
		if ed.client != nil {
			ed.client.publish()
		}
	}
	ed.composeCaret, ed.composeSelected = 0, TextInputRange{}
	ed.compositionActive = false
}

// process applies the input queued for the editor.
func (ed *editor) process(c *context, e *node) {
	st := e.st
	// The queue is taken first: a command may draw a nested frame, as GTK's
	// clipboard read does, which must not apply the same input again.
	queue := ed.queue
	ed.queue = nil
	for _, ev := range queue {
		if ev.replace {
			ed.anchor, ed.caret = min(ev.from, ed.buf.n), min(ev.to, ed.buf.n)
		}
		switch ev.kind {
		case editKey:
			// An Enter that comes while an input method composes is the
			// input method's: it commits the candidate, as the browser's
			// isComposing Enter does, without submitting the input or
			// breaking the line.
			composing := ed.compose != ""
			ed.commitComposeText(true)
			if composing && ev.key == KeyEnter && ev.mods == 0 {
				c.rt.consumed = true
				break
			}
			ed.key(c, st, ev)
		case editInsert:
			ed.compose = ""
			ed.insert(ev.text)
		case editCompose:
			if ed.readOnly {
				break
			}
			if ed.area != nil {
				ed.area.reveal = true
			}
			ed.compose = ev.text
			ed.composeCaret = max(0, min(ev.caret, utf8.RuneCountInString(ev.text)))
			if ev.text != "" {
				a, b := ed.selection()
				if a != b {
					ed.deleteRange(a, b)
				}
			}
		case editCommand:
			ed.commitComposeText(true)
			ed.command(c, ev.text)
		}
	}
	clear(queue)
	if ed.queue == nil {
		ed.queue = queue[:0]
	}
	if ed.dragging && st.pressed {
		rt := c.rt
		x, y := st.local(rt.pointerX, rt.pointerY)
		ed.drag(st, x, y)
	}
}
