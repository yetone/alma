package app

// Hovering a row of the picked-elements card lights up what it marked in
// the preview (PickedElementsCard's setHighlight, PreviewContainer's
// highlightElement / highlightRegion / clearHighlight). Electron draws an
// element with CDP's Overlay.highlightNode; mygo's web view has no CDP, so
// a page-anchored box in the same four colours (margin, border, padding,
// content) stands in for it. A region gets Electron's own injected
// #__almaRegionHi box, as iabManager.highlightRect draws it.

import (
	"encoding/json"
	"fmt"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// bzPickRect is a region's page rect on the card (el.r).
type bzPickRect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// bzHiKey is what is lit now: "" for nothing.
func bzHiKey(sel string, r *bzPickRect) string {
	if r != nil && r.Width > 0 && r.Height > 0 {
		return fmt.Sprintf("r:%v,%v,%v,%v", r.X, r.Y, r.Width, r.Height)
	}
	if sel != "" {
		return "s:" + sel
	}
	return ""
}

const bzRadiusLg = 8.125 // rounded-lg

// bzPickCard is the card's onMouseLeave: the pointer leaving the card it
// lit clears the highlight.
func (a *App) bzPickCard(card ui.Element) ui.Element {
	if z := a.bzS(); z.hiOwner == card.ID() && z.hiKey != "" && !card.Hovered() {
		a.bzHighlight(0, "", "", nil)
	}
	return card
}

// bzPickRow is one card row: hover:bg-muted/50 when it has something to
// light, and its onMouseEnter, lighting what it marked (or nothing).
func (a *App) bzPickRow(c *ui.Context, p *theme.Palette, card, row ui.Element, sel string, r *bzPickRect) ui.Element {
	key := bzHiKey(sel, r)
	row.Radius(bzRadiusLg).Transition(colorFade(hoverDuration))
	if row.Hovered() {
		if sel != "" {
			row.Background(rowHover(p))
		}
		a.bzHighlight(card.ID(), key, sel, r)
	}
	return row
}

// bzHighlight draws key in the preview's active tab, replacing what was lit.
func (a *App) bzHighlight(owner uint64, key, sel string, r *bzPickRect) {
	z := a.bzS()
	if z.hiKey == key {
		return
	}
	z.hiKey, z.hiOwner = key, owner
	s := a.artS()
	if !s.open || s.tab != artTabPreview {
		return
	}
	t := a.bpWorkspace(s.stripID()).activeTab()
	if t == nil || t.view == nil || t.view.IsDestroyed() {
		return
	}
	js := bzClearHiJS
	switch {
	case key == "":
	case r != nil && r.Width > 0 && r.Height > 0:
		js = bzRegionHiJS(r)
	default:
		js = bzNodeHiJS(sel)
	}
	a.bpEval(t, js, func(any, error) {})
}

const bzClearHiJS = `(() => { for (const id of ['__almaBzNodeHi', '__almaRegionHi']) { const el = document.getElementById(id); if (el) el.remove(); } return true; })()`

// bzRegionHiJS is iabManager.highlightRect's script.
func bzRegionHiJS(r *bzPickRect) string {
	return fmt.Sprintf(`(() => {
  const n = document.getElementById('__almaBzNodeHi'); if (n) n.remove();
  let el = document.getElementById('__almaRegionHi');
  if (!el) {
    el = document.createElement('div');
    el.id = '__almaRegionHi';
    el.style.cssText = 'position:absolute;z-index:2147483646;pointer-events:none;border:1.5px dashed rgba(97,175,239,0.95);background:rgba(97,175,239,0.16);box-sizing:border-box;margin:0;padding:0;';
    document.documentElement.appendChild(el);
  }
  el.style.left = '%dpx'; el.style.top = '%dpx';
  el.style.width = '%dpx'; el.style.height = '%dpx';
  el.style.display = 'block';
  return true;
})()`, bpRound(r.X), bpRound(r.Y), bpRound(r.Width), bpRound(r.Height))
}

// bzNodeHiJS draws Overlay.highlightNode's box model for the first match
// of sel: margin rgba(91,155,255,.08), border .65, padding .12, content .28.
func bzNodeHiJS(sel string) string {
	q, _ := json.Marshal(sel)
	return `(() => {
  const r0 = document.getElementById('__almaRegionHi'); if (r0) r0.remove();
  let old = document.getElementById('__almaBzNodeHi'); if (old) old.remove();
  let t = null; try { t = document.querySelector(` + string(q) + `); } catch (e) {}
  if (!t) return false;
  const b = t.getBoundingClientRect(), cs = getComputedStyle(t), px = v => parseFloat(v) || 0;
  const m = [px(cs.marginTop), px(cs.marginRight), px(cs.marginBottom), px(cs.marginLeft)];
  const bw = [px(cs.borderTopWidth), px(cs.borderRightWidth), px(cs.borderBottomWidth), px(cs.borderLeftWidth)];
  const pd = [px(cs.paddingTop), px(cs.paddingRight), px(cs.paddingBottom), px(cs.paddingLeft)];
  const C = a => 'rgba(91,155,255,' + a + ')';
  const box = (css) => { const d = document.createElement('div'); d.style.cssText = 'position:absolute;box-sizing:border-box;pointer-events:none;margin:0;' + css; return d; };
  const outer = box('z-index:2147483646;left:' + (b.left + scrollX - m[3]) + 'px;top:' + (b.top + scrollY - m[0]) + 'px;width:' + (b.width + m[1] + m[3]) + 'px;height:' + (b.height + m[0] + m[2]) + 'px;border-style:solid;border-color:' + C(.08) + ';border-width:' + m.map(v => Math.max(0, v) + 'px').join(' ') + ';');
  outer.id = '__almaBzNodeHi';
  const border = box('position:relative;width:100%;height:100%;border-style:solid;border-color:' + C(.65) + ';border-width:' + bw.map(v => v + 'px').join(' ') + ';background:' + C(.12) + ';padding:' + pd.map(v => v + 'px').join(' ') + ';');
  const content = box('position:relative;width:100%;height:100%;background:' + C(.28) + ';');
  border.appendChild(content); outer.appendChild(border);
  document.documentElement.appendChild(outer);
  return true;
})()`
}
