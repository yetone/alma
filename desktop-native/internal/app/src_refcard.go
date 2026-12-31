package app

// ReferenceChip's HoverCard: what the reference is (its facts, excerpt
// and a thread's glimpse), where it is mentioned (backlinks), what it is
// linked to (related, unlinking a manual edge), and its actions.

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	srcCardOpenDelay  = 350 * time.Millisecond
	srcCardCloseDelay = 150 * time.Millisecond
)

// srcRefCardTick runs the HoverCard's open and close delays from what the
// chips saw this frame. It runs after the chips are built.
func (a *App) srcRefCardTick(c *ui.Context) {
	s := a.srcS()
	rc := &s.ref
	now := c.Now()
	if rc.hotSeen && rc.hotSince.IsZero() {
		rc.hotSince = now
	}
	if rc.hotSeen {
		rc.leftAt = time.Time{}
		if !rc.open || rc.dest != rc.hotDest {
			if wait := srcCardOpenDelay - now.Sub(rc.hotSince); wait > 0 {
				c.After(wait)
			} else {
				if rc.dest != rc.hotDest {
					rc.pres = presence{}
				}
				rc.dest, rc.uri, rc.label, rc.threadID = rc.hotDest, rc.pendURI, rc.pendLabel, a.current
				rc.open = true
				a.srcResolveRef(rc.uri, rc.threadID)
				a.srcLoadBacklinks(rc.uri)
				a.srcLoadRelated(rc.uri, false)
			}
		}
	} else {
		rc.hotDest = ""
		if rc.open && !rc.cardHovered {
			if rc.leftAt.IsZero() {
				rc.leftAt = now
			}
			if wait := srcCardCloseDelay - now.Sub(rc.leftAt); wait > 0 {
				c.After(wait)
			} else {
				rc.open = false
			}
		} else {
			rc.leftAt = time.Time{}
		}
	}
	rc.hotSeen = false
}

// srcRefPayload is what a resolved reference's payload carries for the card.
type srcRefPayload struct {
	Model         json.RawMessage `json:"model"`
	MessageCount  json.RawMessage `json:"messageCount"`
	UpdatedAt     json.RawMessage `json:"updatedAt"`
	WorkspacePath json.RawMessage `json:"workspacePath"`
	Opening       json.RawMessage `json:"opening"`
	Latest        json.RawMessage `json:"latest"`
	Expired       bool            `json:"expired"`
}

func srcJSONString(raw json.RawMessage) string {
	if len(raw) == 0 || raw[0] != '"' {
		return ""
	}
	var s string
	_ = json.Unmarshal(raw, &s)
	return strings.TrimSpace(s)
}

// srcRefFacts is referenceFacts.
func srcRefFacts(kind, subtitle string, pl *srcRefPayload) []string {
	if kind != "thread" {
		if subtitle != "" {
			return []string{srcStripInline(subtitle)}
		}
		return nil
	}
	var out []string
	if m := srcJSONString(pl.Model); m != "" {
		out = append(out, m[strings.LastIndex(m, ":")+1:])
	}
	if len(pl.MessageCount) > 0 && pl.MessageCount[0] != '"' && pl.MessageCount[0] != 'n' {
		var n float64
		if json.Unmarshal(pl.MessageCount, &n) == nil {
			out = append(out, i18n.T("mentions.thread.messages", "{{count}} messages", "count", int(n)))
		}
	}
	if u := srcJSONString(pl.UpdatedAt); u != "" {
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02"} {
			if t, err := time.Parse(layout, u); err == nil {
				out = append(out, sxFormatDay(t.Local(), false, false))
				break
			}
		}
	}
	return out
}

// srcRefCardPopover is the open HoverCard (align start, sideOffset 6,
// w-[340px] p-0).
func (a *App) srcRefCardPopover(c *ui.Context, p *theme.Palette) {
	s := a.srcS()
	rc := &s.ref
	if rc.dest == "" {
		return
	}
	anchor, seen := s.anchors[rc.dest]
	if !seen {
		rc.open, rc.dest, rc.pres, rc.cardHovered = false, "", presence{}, false
		return
	}
	open := rc.open
	shown := rc.pres.shown(open)
	if !shown {
		rc.dest, rc.cardHovered = "", false
		return
	}
	uri, threadID := rc.uri, rc.threadID
	ref, _ := srcParseRef(uri)
	kind := ref.kind
	res := s.resolved[uri]
	var r = struct {
		title, subtitle, summary string
		exists, have             bool
		pl                       srcRefPayload
	}{}
	if res != nil && res.r != nil {
		r.have, r.title, r.subtitle, r.summary, r.exists = true, res.r.Title, res.r.Subtitle, res.r.Summary, res.r.Exists
		_ = json.Unmarshal(res.r.Payload, &r.pl)
	}
	label := rc.label
	if label == "" {
		label = uri
	}
	missing := r.have && !r.exists
	expired := missing && kind == "scratch" && r.pl.Expired
	title := label
	if r.have && r.title != "" {
		title = r.title
	}
	title = srcStripInline(title)

	ui.PopoverBase(c, anchor, &shown, func(panel ui.Element) {
		panel.AttachTo(anchor, ui.AnchorBottomStart, ui.AnchorTopStart).Margin(6, 0, 0, 0)
		rc.pres.radix(panel, open, 0, -slide, 0, 0)
		popShadow(panel.Width(340).Radius(radiusMd).Background(p.Popover).Border(1, p.Border), p)
		rc.cardHovered = panel.Hovered()
		panel.Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				// px-4 pt-3 pb-3
				ui.Column(c).FillWidth().Padding(9.75, 13).Children(func() {
					ui.Row(c).FillWidth().Gap(6.5).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, cmpRefIcon(kind)).Size(14, 14).Shrink(0).TextColor(p.MutedForeground)
						t := ui.Text(c, srcClip(title, 200)).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).
							SingleLine().Grow(1).MinWidth(0)
						if missing {
							t.Strikethrough()
						}
					})
					var facts string
					if res != nil && res.loading && !r.have {
						facts = i18n.T("references.chip.loading", "Loading…")
					} else {
						parts := []string{srcKindLabel(kind)}
						parts = append(parts, srcRefFacts(kind, r.subtitle, &r.pl)...)
						if missing {
							if expired {
								parts = append(parts, i18n.T("references.chip.expired", "reference expired"))
							} else {
								parts = append(parts, i18n.T("references.chip.missing", "missing"))
							}
						}
						facts = strings.Join(parts, " · ")
					}
					fc := p.MutedForeground
					if missing {
						fc = p.Destructive
					}
					ui.Text(c, facts).FontSize(textXs).LineHeight(lhXs).TextColor(fc).SingleLine().Margin(3.25, 0, 0, 0)
					if kind == "thread" {
						if wp := srcJSONString(r.pl.WorkspacePath); wp != "" {
							ui.Text(c, wp).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).SingleLine()
						}
					} else if r.summary != "" {
						ui.Text(c, srcClip(srcStripInline(r.summary), 800)).FontSize(textXs).LineHeight(1.625).
							TextColor(p.MutedForeground).MaxLines(4).Margin(6.5, 0, 0, 0).Selectable()
					}
					if kind == "thread" {
						op, la := srcJSONString(r.pl.Opening), srcJSONString(r.pl.Latest)
						if op != "" || la != "" {
							ui.Column(c).FillWidth().Gap(4.875).Margin(6.5, 0, 0, 0).Children(func() {
								line := func(who, txt string) {
									ui.RichText(c,
										ui.Span{Text: who, Size: textXs, Color: p.Foreground.Alpha(.8)},
										ui.Span{Text: srcClip(txt, 400), Size: textXs, Color: p.MutedForeground},
									).FontSize(textXs).LineHeight(1.625).MaxLines(2)
								}
								if op != "" {
									line(i18n.T("mentions.thread.you", "You")+" ", op)
								}
								if la != "" {
									line(a.brandReplace(i18n.T("mentions.thread.assistant", "Alma"))+" ", la)
								}
							})
						}
					}
				})
				a.srcCardBacklinks(c, p, uri, threadID)
				a.srcCardRelated(c, p, uri, threadID)
				// Actions: border-t px-2 py-1.5 gap-0.5, ghost sm text-xs.
				ui.Row(c).FillWidth().Gap(1.625).AlignItems(ui.Center).Padding(4.875, 6.5).
					BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(.6)).Children(func() {
					if a.srcCardAction(c, p, "open", i18n.T("references.chip.open", "Open")) {
						rc.open = false
						a.pjOpenReference(uri, threadID)
					}
					if a.srcCardAction(c, p, "link", i18n.T("references.link.action", "Link")) {
						rc.open = false
						a.pjOpenRefLink(uri, label, threadID, func(string) { a.srcLoadRelated(uri, true) })
					}
					if a.srcCardAction(c, p, "insert", i18n.T("references.chip.insert", "Mention")) {
						a.pjInsertToken(label, uri)
						rc.open = false
					}
					cp := i18n.T("references.chip.copy", "Copy")
					if a.ux21Copied(c, "ref:"+uri) {
						cp = i18n.T("common.copied", "Copied")
					}
					if a.srcCardAction(c, p, "copy", cp) {
						a.ux21Copy(c, "ref:"+uri, "@["+pjEscapeLabel(label)+"]("+uri+")")
					}
				})
			})
		})
		if open && panel.OverlayShortcut(0, ui.KeyEscape) {
			rc.open = false
		}
	})
}

// srcCardAction is a ghost sm button of the card's action row.
func (a *App) srcCardAction(c *ui.Context, p *theme.Palette, key, label string) bool {
	// size="sm" under the UI density: h-8 px-3.
	b := ui.ButtonBase(c.Key("src-act-"+key)).Height(26).Padding(0, 9.75).Radius(radiusMd).AlignItems(ui.Center).
		Label(label).Cursor(ui.CursorPointer).Transition(colorFade(hoverDuration))
	if b.Hovered() {
		b.Background(p.Muted)
	}
	b.Children(func() {
		ui.Text(c, label).FontSize(textXs).LineHeight(lhXs).FontWeight(500).TextColor(p.Foreground).Unselectable()
	})
	return b.Clicked()
}

// srcCardRow is the card's rowButton: block w-full rounded-sm px-1.5
// py-1 text-left text-xs hover:bg-muted.
func srcCardRow(c *ui.Context, p *theme.Palette, key string) ui.Element {
	b := ui.ButtonBase(c.Key(key)).FillWidth().Padding(3.25, 4.875).Radius(radiusSm).Cursor(ui.CursorPointer).
		Transition(colorFade(hoverDuration))
	if b.Hovered() {
		b.Background(p.Muted)
	}
	return b
}

func (a *App) srcCardBacklinks(c *ui.Context, p *theme.Palette, uri, threadID string) {
	s := a.srcS()
	bl := s.backlinks[uri]
	if bl == nil || !bl.loaded {
		return
	}
	ui.Column(c.Key("src-backlinks")).FillWidth().Padding(6.5, 8.125).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(.6)).Children(func() {
		head := i18n.T("references.chip.noBacklinks", "No chat messages mention this yet")
		if n := len(bl.list); n > 0 {
			head = msgPlural("references.chip.backlinks", "Mentioned in {{count}} message", "Mentioned in {{count}} messages", n)
		}
		ui.Text(c, head).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Padding(0, 4.875)
		if len(bl.list) == 0 {
			return
		}
		ui.Column(c).FillWidth().Margin(3.25, 0, 0, 0).Children(func() {
			for i, b := range bl.list {
				if i >= 5 {
					break
				}
				row := srcCardRow(c, p, fmt.Sprint("bl", i))
				row.Label(b.ThreadTitle)
				row.Children(func() {
					ui.Column(c).FillWidth().Children(func() {
						t := b.ThreadTitle
						if t == "" {
							t = b.ThreadID
						}
						spans := []ui.Span{{Text: srcClip(t, 120), Size: textXs, Color: p.Foreground}}
						if b.ThreadID == threadID {
							spans = append(spans, ui.Span{Text: " · " + i18n.T("references.chip.thisThread", "this thread"), Size: textXs, Color: p.MutedForeground})
						}
						ui.RichText(c, spans...).LineHeight(lhXs).SingleLine().FillWidth()
						if b.Excerpt != "" {
							ui.Text(c, srcClip(b.Excerpt, 200)).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).SingleLine().FillWidth()
						}
					})
				})
				if row.Clicked() {
					s.ref.open = false
					a.pjOpenReference(b.FromURI, threadID)
				}
			}
		})
	})
}

func (a *App) srcCardRelated(c *ui.Context, p *theme.Palette, uri, threadID string) {
	s := a.srcS()
	rl := s.related[uri]
	if rl == nil || len(rl.list) == 0 {
		return
	}
	ui.Column(c.Key("src-related")).FillWidth().Padding(6.5, 8.125).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(.6)).Children(func() {
		ui.Text(c, i18n.T("references.chip.related", "Related")).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Padding(0, 4.875)
		ui.Column(c).FillWidth().Margin(3.25, 0, 0, 0).Children(func() {
			for i, r := range rl.list {
				if i >= 6 {
					break
				}
				row := srcCardRow(c, p, fmt.Sprint("rel", i)).Label(r.Title)
				hov := row.Hovered()
				removed := false
				row.Children(func() {
					ui.Row(c).FillWidth().Gap(4.875).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, cmpRefIcon(r.Kind)).Size(12, 12).Shrink(0).TextColor(p.MutedForeground)
						t := r.Title
						if t == "" {
							t = r.URI
						}
						tx := ui.Text(c, srcClip(t, 160)).FontSize(textXs).LineHeight(lhXs).TextColor(p.Foreground).
							SingleLine().Grow(1).MinWidth(0)
						if !r.Exists {
							tx.Strikethrough().Opacity(.6)
						}
						arrow := "→"
						if r.Direction == "in" {
							arrow = "←"
						}
						ui.Text(c, arrow).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Shrink(0)
						if r.Source == "manual" {
							x := ui.ButtonBase(c).Padding(1.625).Radius(radiusSm).Shrink(0).
								Label(i18n.T("references.link.remove", "Remove link")).Cursor(ui.CursorPointer)
							col := p.MutedForeground
							if x.Hovered() {
								col = p.Destructive
							}
							o := float32(0)
							if hov {
								o = 1
							}
							x.Opacity(o)
							x.Children(func() { ui.Icon(c, srcIcX).Size(12, 12).TextColor(col) })
							if x.Clicked() {
								removed = true
								a.srcUnlink(uri, r)
							}
						}
					})
				})
				if row.Clicked() && !removed {
					s.ref.open = false
					a.pjOpenReference(r.URI, threadID)
				}
			}
		})
	})
}

func (a *App) srcUnlink(uri string, r api.PjRelated) {
	if a.client == nil {
		return
	}
	from, to := uri, r.URI
	if r.Direction == "in" {
		from, to = r.URI, uri
	}
	cl := a.client
	go func() {
		err := cl.SrcUnlink(a.ctx, from, to)
		a.update(func() {
			if err != nil {
				a.showError(pjErr(err))
				return
			}
			a.srcLoadRelated(uri, true)
		})
	}()
}
