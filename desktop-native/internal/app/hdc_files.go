package app

import (
	"context"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The list an "@" or a "$" at the caret of an agent's composer opens: the
// files and folders of the chat's folder for every agent's "@" (GitHub:
// #1765), under Claude Code's subagents for Claude Code; codex's skills for
// its "$".

// hdcAt is that list, and the piece of the text it is for.
type hdcAt struct {
	sigil    string // "" for none
	query    string
	from, to int // the sign and what follows it up to the caret, in bytes
	matches  []herdr.SlashCommand
}

// hdcFiles is what the "@" list knows of the chat's folder.
type hdcFiles struct {
	query  string // what list answers, once known
	known  bool
	asking bool
	list   []herdr.SlashCommand
}

// hdcCaret is where the caret was when text was last drawn, in runes; -1
// for a selection.
type hdcCaret struct {
	text    string
	at      int
	focused bool
}

// head is the text up to the caret, which a text changed since moved by as
// much as it grew.
func (d *hdcDraft) head() string {
	n := utf8.RuneCountInString(d.text)
	at := d.pos.at
	switch {
	case d.caret >= 0:
		at = d.caret
	case at < 0:
		return ""
	case d.pos.text != d.text:
		at += n - utf8.RuneCountInString(d.pos.text)
	}
	return d.text[:cmpRuneByte(d.text, min(max(at, 0), n))]
}

// noteCaret keeps the caret for head, drawing again when it moved without
// the text, which head can't have known.
func (d *hdcDraft) noteCaret(c *ui.Context, ta ui.Element) {
	st, en := ta.TextSelection()
	if st != en {
		st = -1
	}
	now := hdcCaret{d.text, st, ta.Focused()}
	if now == d.pos {
		return
	}
	moved := now.text == d.pos.text || now.focused != d.pos.focused
	d.pos = now
	if moved && strings.ContainsAny(d.text, "@$") {
		c.Invalidate()
	}
}

// hdcAtCaret is the list for what is typed at the caret, asking find for
// the files it wants; nil find is a folder nobody can list.
func (a *App) hdcAtCaret(d *hdcDraft, agent string, find func(ctx context.Context, query string) []herdr.SlashCommand) hdcAt {
	if agent == "" || !strings.ContainsAny(d.text, "@$") {
		d.files = hdcFiles{asking: d.files.asking}
		return hdcAt{}
	}
	head := d.head()
	var at hdcAt
	if sigil := herdr.MentionSigil(agent); sigil != "" {
		if q, from, ok := herdr.MentionQueryOf(sigil, head); ok {
			at = hdcAt{sigil: sigil, query: q, from: from, to: len(head), matches: herdr.MatchMentions(sigil, d.mentions, q)}
		}
	}
	if at.sigil == "" || at.sigil == "@" {
		q, from, ok := herdr.FileQuery(head)
		if !ok || find == nil || !d.pos.focused && !d.focus {
			d.files = hdcFiles{asking: d.files.asking}
		} else {
			at.sigil, at.query, at.from, at.to = "@", q, from, len(head)
			at.matches = append(at.matches[:len(at.matches):len(at.matches)], a.hdcFilesFor(d, q, find)...)
		}
	}
	if at.sigil != "" && at.query != d.atQuery {
		d.atQuery, d.sel, d.scroll = at.query, 0, true
	}
	return at
}

// hdcFilesFor is the files for query: the folder's answer, or until it is
// here what the last one holds of it. One question is out at a time.
func (a *App) hdcFilesFor(d *hdcDraft, query string, find func(context.Context, string) []herdr.SlashCommand) []herdr.SlashCommand {
	f := &d.files
	if !f.asking && (!f.known || f.query != query) {
		f.asking = true
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			list := find(ctx, query)
			cancel()
			a.update(func() {
				d.files = hdcFiles{query: query, known: true, list: list}
			})
		}()
	}
	if !f.known {
		return nil
	}
	if f.query != query {
		var out []herdr.SlashCommand
		q := strings.ToLower(query)
		for _, c := range f.list {
			if strings.Contains(strings.ToLower(c.Name), q) {
				out = append(out, c)
			}
		}
		return out
	}
	if len(f.list) > 0 && f.list[0].Name == query && f.list[0].Source == herdr.SourceFile {
		return nil // written out whole: Return sends it
	}
	return f.list
}

// take puts what was picked from at in the text, the caret after it.
func (d *hdcDraft) take(at hdcAt, cmd herdr.SlashCommand) {
	if at.to > len(d.text) || at.from > at.to {
		return
	}
	head, tail := d.text[:at.from], strings.TrimPrefix(d.text[at.to:], " ")
	// The agents read an "@" only after a space; 看看@src has none.
	if r, n := utf8.DecodeLastRuneInString(head); n > 0 && !unicode.IsSpace(r) {
		head += " "
	}
	switch cmd.Source {
	case herdr.SourceFile:
		head = outMention(head, cmd.Name)
	case herdr.SourceFolder:
		head = outMention(head, cmd.Name+"/")
	default:
		head += herdr.MentionText(at.sigil, cmd.Name) + " "
	}
	d.text, d.caret, d.focus = head+tail, utf8.RuneCountInString(head), true
}

// hdcAtFile: a row of the folder's files.
func hdcAtFile(c herdr.SlashCommand) bool {
	return c.Source == herdr.SourceFile || c.Source == herdr.SourceFolder
}

// hdcFileRow is a file in the list: its name, and where it is.
func hdcFileRow(c *ui.Context, p *theme.Palette, cmd herdr.SlashCommand) {
	dir, name := path.Split(cmd.Name)
	icon := luFolder
	if cmd.Source == herdr.SourceFile {
		icon = artFileIcon(name)
	}
	ui.Icon(c, icon).Size(14, 14).TextColor(p.MutedForeground).Shrink(0)
	ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(6.5).Children(func() {
		ui.Text(c, name).FontSize(textXs).LineHeight(lhXs).TextColor(p.Foreground).MaxLines(1).Ellipsis("…").Shrink(1).MinWidth(0)
		if dir != "" {
			ui.Text(c, strings.TrimSuffix(dir, "/")).FontSize(textXs).LineHeight(lhXs).TextColor(cmpGray500).MaxLines(1).Ellipsis("…").Shrink(4).MinWidth(0)
		}
	})
}
