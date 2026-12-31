package app

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The prompt stash puts a half-written message aside so another can be
// sent first: Cmd+S (keybindings.stashPrompt) takes the composer's text
// into the stash; Cmd+S on an empty composer brings back the only entry,
// or opens the list. The stash is one list for every chat, newest first,
// kept across restarts.

const (
	stashPref    = "composer.stash"
	stashMax     = 20
	stashSnippet = 90
)

type stashEntry struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	At   int64  `json:"at"` // unix ms
}

type stashState struct {
	loaded  bool
	entries []stashEntry
	open    bool
	hi      int    // the highlighted row while open
	shown   string // the composer text when the list opened; typing closes it
	seq     int
	keyedAt time.Time // the frame a stash key was handled
}

func (a *App) stashLoad() {
	if a.stash.loaded {
		return
	}
	a.stash.loaded = true
	var es []stashEntry
	if artPrefGet(stashPref, &es) {
		a.stash.entries = es
	}
}

func (a *App) stashSave() { artPrefSet(stashPref, a.stash.entries) }

// stashPut takes text into the stash.
func (a *App) stashPut(text string, now time.Time) {
	a.stashLoad()
	a.stash.seq++
	e := stashEntry{ID: strconv.FormatInt(now.UnixNano(), 36) + "-" + strconv.Itoa(a.stash.seq), Text: text, At: now.UnixMilli()}
	a.stash.entries = append([]stashEntry{e}, a.stash.entries...)
	if len(a.stash.entries) > stashMax {
		a.stash.entries = a.stash.entries[:stashMax]
	}
	a.stashSave()
}

// stashTake removes the entry and returns its text appended to cur.
func (a *App) stashTake(id, cur string) (string, bool) {
	for i, e := range a.stash.entries {
		if e.ID != id {
			continue
		}
		a.stash.entries = append(a.stash.entries[:i:i], a.stash.entries[i+1:]...)
		a.stashSave()
		a.stash.open = false
		if strings.TrimSpace(cur) == "" {
			return e.Text, true
		}
		return strings.TrimRight(cur, " \t\r\n") + "\n\n" + e.Text, true
	}
	return cur, false
}

func (a *App) stashDelete(id string) {
	for i, e := range a.stash.entries {
		if e.ID == id {
			a.stash.entries = append(a.stash.entries[:i:i], a.stash.entries[i+1:]...)
			a.stashSave()
			break
		}
	}
	if a.stash.hi >= len(a.stash.entries) {
		a.stash.hi = max(0, len(a.stash.entries)-1)
	}
	if len(a.stash.entries) == 0 {
		a.stash.open = false
	}
}

// stashKey is Cmd+S in the composer: it updates *text and reports whether
// the text changed.
func (a *App) stashKey(text *string, now time.Time) bool {
	a.stashLoad()
	if t := strings.TrimSpace(*text); t != "" {
		a.stashPut(t, now)
		*text = ""
		a.stash.open = false
		return true
	}
	switch len(a.stash.entries) {
	case 0:
		a.showToast(i18n.T("chat.stash.emptyHint", "Nothing stashed yet. Press {{key}} with a message in the box to stash it.", "key", a.stashKeyLabel()))
	case 1:
		if s, ok := a.stashTake(a.stash.entries[0].ID, *text); ok {
			*text = s
			return true
		}
	default:
		a.stashToggle(*text)
	}
	return false
}

func (a *App) stashToggle(text string) {
	a.stash.open = !a.stash.open
	a.stash.hi, a.stash.shown = 0, text
}

func (a *App) stashKeyLabel() string {
	v, _ := a.palBinding("stashPrompt")
	return kbLabel(v)
}

// stashShortcut handles the stash binding for the composer of key, once
// per press however many composers draw.
func (a *App) stashShortcut(c *ui.Context, key string, text *string) {
	if !a.palKey(c, "stashPrompt") || a.stash.keyedAt.Equal(c.Now()) {
		return
	}
	a.stash.keyedAt = c.Now()
	if a.stashKey(text, c.Now()) {
		a.poCancel("chat:"+key, true)
		a.cmp.caret, a.cmp.caretKey = utf8.RuneCountInString(*text), key
	}
}

// stashListKey takes Up, Down, Enter and Escape while the list is open.
func (a *App) stashListKey(k ui.TextKey, key string) bool {
	if !a.stash.open || k.Mods&^ui.Shift != 0 {
		return false
	}
	n := len(a.stash.entries)
	switch k.Key {
	case ui.KeyEscape:
		a.stash.open = false
	case ui.KeyDown:
		a.stash.hi = (a.stash.hi + 1) % max(n, 1)
	case ui.KeyUp:
		a.stash.hi = (a.stash.hi - 1 + n) % max(n, 1)
	case ui.KeyEnter:
		if k.Mods != 0 || a.stash.hi >= n {
			return false
		}
		s, ok := a.stashTake(a.stash.entries[a.stash.hi].ID, k.Text())
		if ok {
			a.poCancel("chat:"+key, true)
		}
		k.SetText(s)
		a.draft[key] = s
		a.cmp.caret, a.cmp.caretKey = utf8.RuneCountInString(s), key
	default:
		return false
	}
	a.update(func() {})
	return true
}

func stashSnippetOf(s string) string {
	s = n3aReMention.ReplaceAllString(s, "@$1") // a reference shows by name (after T3Code)
	s = strings.Join(strings.Fields(s), " ")
	if cut, ok := clipChars(s, stashSnippet); ok { // ux21_clip.go
		return cut + "…"
	}
	return s
}

// cmpStashBar sits above the composer: a small "Stash N" tab while
// anything is stashed, and the list when it is open.
func (a *App) cmpStashBar(c *ui.Context, p *theme.Palette, key string, text *string) {
	a.stashLoad()
	a.stashShortcut(c, key, text)
	if a.stash.open && *text != a.stash.shown {
		a.stash.open = false // typing closes the list
	}
	n := len(a.stash.entries)
	if n == 0 {
		return
	}
	label := i18n.T("chat.stash.title", "Stash")
	if !a.stash.open {
		ui.Row(c.Key("stash-tab")).Margin(0, 0, 4.875, 0).Children(func() {
			ui.Box(c).Grow(1)
			b := mgBtn(c.Key("stash-open"), p, btnOpt{V: btnGhost, Sm: true, Icon: pjiBookmark, Label: label + " " + strconv.Itoa(n)}).
				Tooltip(label + " · " + a.stashKeyLabel())
			if b.Clicked() {
				a.stashToggle(*text)
			}
		})
		return
	}
	now := c.Now()
	ui.Column(c.Key("stash-list")).Margin(0, 0, 6.5, 0).Radius(cmpRadiusLg).Border(1, p.Border.Alpha(0.5)).
		Background(p.Muted.Alpha(0.3)).Clip().Children(func() {
		h := ui.ButtonBase(c.Key("stash-close")).Padding(6.5, 9.75).Gap(6.5).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.3)).Label(i18n.T("chat.stash.close", "Close stash"))
		h.Children(func() {
			ui.Icon(c, pjiBookmark).Size(13, 13).TextColor(p.MutedForeground)
			ui.Text(c, label).Grow(1).TextAlign(ui.Start).FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground)
			ui.Text(c, strconv.Itoa(n)).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground)
			ui.Icon(c, luChevronDown).Size(13, 13).TextColor(p.MutedForeground)
		})
		if h.Clicked() {
			a.stash.open = false
		}
		// At most a quarter of a short window, so the composer under it
		// keeps its room (T3Code #35454).
		_, wh := c.Size()
		ui.Scroll(c).MaxHeight(min(180, max(wh*.25, 66))).Shrink(1).MinHeight(0).Children(func() {
			for i, e := range a.stash.entries {
				a.stashRow(c.Key(e.ID), p, key, text, i, e, now)
			}
		})
	})
}

func (a *App) stashRow(c *ui.Context, p *theme.Palette, key string, text *string, i int, e stashEntry, now time.Time) {
	row := ui.Row(c).Padding(1.625, 3.25, 1.625, 9.75).Gap(6.5).AlignItems(ui.Center)
	if row.Hovered() {
		a.stash.hi = i
	}
	if a.stash.hi == i {
		row.Background(p.Muted)
	}
	row.Children(func() {
		b := ui.ButtonBase(c.Key("restore")).Grow(1).Shrink(1).MinWidth(0).Padding(4.875, 0).
			Label(i18n.T("chat.stash.restore", "Restore stashed message") + ": " + stashSnippetOf(e.Text))
		b.Children(func() {
			ui.Text(c, stashSnippetOf(e.Text)).Grow(1).Shrink(1).MinWidth(0).TextAlign(ui.Start).MaxLines(1).
				FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground.Alpha(.8))
		})
		if b.Clicked() {
			if s, ok := a.stashTake(e.ID, *text); ok {
				a.poCancel("chat:"+key, true)
				*text = s
				a.cmp.caret, a.cmp.caretKey = utf8.RuneCountInString(s), key
			}
		}
		ui.Text(c, activityRelative(float64(e.At), now)).Shrink(0).FontSize(textXs).LineHeight(lhXs).
			TextColor(p.MutedForeground)
		d := ghostIcon{w: 22.75, radius: radiusMd, icon: 11.375, fg: p.MutedForeground, hoverBg: p.Muted.Alpha(.6)}.
			build(c, p, luX, i18n.T("chat.stash.delete", "Delete stashed message"))
		if d.Clicked() {
			a.stashDelete(e.ID)
		}
	})
}
