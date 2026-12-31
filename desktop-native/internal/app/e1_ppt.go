package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- the pick's send (Chat.tsx's pendingElementPick effect) ----

// e1PptSubmit hands a design-mode pick to the chat as Chat.tsx consumes
// pendingElementPickAtom: with a model it is sent through the normal
// submit (queued while a turn runs) and the composer is cleared as
// clearComposerAfterSubmit does; with no model the request (the pick's
// summary) is staged in the composer, focused, with a toast. The pick is
// cleared either way, as submitDesignEdit does. In a herdr chat's dock
// it goes to the pane's agent instead.
func (a *App) e1PptSubmit(st *c1ArtPptState, content, note string) {
	key := a.current
	st.clearPick()
	if x := a.artConv(); x.herdr() {
		x.ask(content) // art_conv.go: to the herdr chat's agent, which picks no Alma model
		return
	}
	if a.pickModel() == "" {
		a.poCancel("chat:"+key, true)
		a.draft[key] = note
		k := key
		a.cmp.caret, a.cmp.caretKey, a.cmp.refFocus = len([]rune(note)), key, &k
		a.showError(i18n.T("artifactsUi.selectModelFirst", "Select a model first, then send your edits."))
		return
	}
	if a.cmpSubmit(key, content) {
		a.poCancel("chat:"+key, true)
		a.draft[key] = ""
	}
}

// ---- the refresh feedback (PptxPreview's isRefreshing) ----

// e1PptRefreshBar is the current thumbnail's progress strip while the
// deck refreshes: h-0.5 bg-primary/15 with a pulsing half-width bar.
func (a *App) e1PptRefreshBar(c *ui.Context, p *theme.Palette, on bool) {
	if !on || !a.c1ArtPpt().refreshing {
		return
	}
	ui.Box(c.Key("e1-rf")).Absolute().Left(0).Right(0).Bottom(0).Height(2).Clip().PassThrough().
		Background(p.Primary.Alpha(0.15)).Children(func() {
		bar := ui.Box(c.Key("e1-rfb")).WidthPercent(50).FillHeight().Background(p.Primary)
		artPaintPulse(bar)
	})
}

// e1PptSlideOpacity is the slide's opacity-90 while the deck refreshes,
// faded over transition-opacity duration-200.
func (a *App) e1PptSlideOpacity(slide ui.Element) float32 {
	v := float32(1)
	if a.c1ArtPpt().refreshing {
		v = 0.9
	}
	return fadeValue(slide, "e1-rf", v, rowDuration)
}

// ---- the message card's hover highlight (previewHighlightAtom) ----

// e1PickP is a picked-elements card item's `p`: the presentation target.
type e1PickP struct {
	PresentationID string         `json:"presentationId"`
	SlideID        string         `json:"slideId"`
	ElementID      string         `json:"elementId"`
	Region         *e1PickPRegion `json:"region"`
}

type e1PickPRegion struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// e1PptHi is the presentation highlight: the target a hovered card row
// lights, with the bz highlight key it rides on (bz_inspect.go clears
// that key when the card is left).
type e1PptHi struct {
	key    string
	p      *e1PickP
	jumped string // the key the deck last jumped to
}

var e1PptHis = map[*App]*e1PptHi{}

func (a *App) e1PptHiS() *e1PptHi {
	h := e1PptHis[a]
	if h == nil {
		h = &e1PptHi{}
		e1PptHis[a] = h
	}
	return h
}

// e1PptHiRow is the row's onMouseEnter for a presentation item:
// setHighlight({presentation: el.p}).
func (a *App) e1PptHiRow(row ui.Element, sel string, r *bzPickRect, pp *e1PickP) ui.Element {
	if row.Hovered() {
		h := a.e1PptHiS()
		h.key, h.p = bzHiKey(sel, r), pp
	}
	return row
}

// e1PptHiNow is the live presentation highlight for this deck, nil when
// none is lit.
func (a *App) e1PptHiNow(st *c1ArtPptState) *e1PickP {
	h := a.e1PptHiS()
	if h.p == nil || h.key == "" || a.bzS().hiKey != h.key || st.model == nil || h.p.PresentationID != st.model.ID {
		return nil
	}
	return h.p
}

// e1PptHiJump is PptxPreview's effect: a newly lit target on another
// slide brings that slide up.
func (a *App) e1PptHiJump(st *c1ArtPptState, pp *apPpt) {
	h := a.e1PptHiS()
	hp := a.e1PptHiNow(st)
	if hp == nil {
		h.jumped = ""
		return
	}
	if h.jumped == h.key {
		return
	}
	h.jumped = h.key
	for i := range st.model.Slides {
		if st.model.Slides[i].ID == hp.SlideID && i < pp.n {
			pp.cur = i
		}
	}
}

// e1PptHiEl reports whether element id is the lit target on slide sl.
func (a *App) e1PptHiEl(st *c1ArtPptState, sl *api.C1PresentationSlide, id string) bool {
	hp := a.e1PptHiNow(st)
	return hp != nil && sl != nil && hp.SlideID == sl.ID && hp.ElementID != "" && hp.ElementID == id
}

// e1PptHiRegion is selectedRegion || highlightedRegion.
func (a *App) e1PptHiRegion(st *c1ArtPptState, sl *api.C1PresentationSlide) *c1ArtPptRegion {
	if st.region != nil {
		return st.region
	}
	hp := a.e1PptHiNow(st)
	if hp == nil || hp.Region == nil || sl == nil || hp.SlideID != sl.ID {
		return nil
	}
	r := hp.Region
	return &c1ArtPptRegion{x: r.X, y: r.Y, w: r.Width, h: r.Height}
}

// ---- design mode's Escape (PptxPreview's window keydown) ----

// e1PptFrames is the c1 frame each App last drew the deck preview in.
var e1PptFrames = map[*App]uint64{}

// e1PptSeen marks the deck preview drawn this frame.
func (a *App) e1PptSeen() { e1PptFrames[a] = a.c1Art().frame }

// e1PptMounted is PptxPreview being mounted: its keydown listener, which
// leaves design mode on Escape, lives as long as the preview, not only
// while the slide image and the overlay are drawn. The window's Escape
// (view.go) asks it; origin's Escape never stops a generation, and
// neither does the window's (z5).
func (a *App) e1PptMounted() bool {
	f, ok := e1PptFrames[a]
	return ok && a.c1Art().frame-f <= 1
}
