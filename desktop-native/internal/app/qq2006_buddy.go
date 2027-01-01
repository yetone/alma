package app

import (
	"path"
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// QQ 2006's friend list: an agent is a friend with a face of its own, framed
// in its program's colour, the job it is on in one corner and how it is doing
// in the other, over two lines: its name, and the group it is in.

// qq2006Buddy is who an agent's row shows.
type qq2006Buddy struct {
	face, job string
}

// The faces that suit a job. An agent on ordinary code, or on nothing that
// can be told, gets any of them, so a list of coders is not one face over and
// over.
var qq2006JobFaces = map[string][]string{
	"reviewer":   {"reviewer"},
	"researcher": {"scholar", "researcher"},
	"investor":   {"planner", "scientist"},
	"writer":     {"writer"},
	"ops":        {"ops", "tester"},
	"designer":   {"designer", "runner"},
}

type qq2006JobRule struct {
	job string
	re  *regexp.Regexp
}

func qq2006Rule(job, words, any string) qq2006JobRule {
	return qq2006JobRule{job, regexp.MustCompile(`(?i)\b(?:` + words + `)\b|` + any)}
}

// What a chat's title says it is on, first match first.
var qq2006Tasks = []qq2006JobRule{
	qq2006Rule("reviewer", `review|pull request|pr #?\d+`, `审查|评审|审代码`),
	qq2006Rule("investor", `investment|investing|finance|stocks?|valuation|earnings`, `投资|股票|美股|财报|估值|研报`),
	qq2006Rule("designer", `ui|ux|avatar|illustration|logo`, `视觉|界面设计|头像|配色|换肤|画图|qq\s*秀`),
	qq2006Rule("ops", `deploy|docker|dns|ssh|tailscale|launchd|homelab|systemd`, `运维|部署|家庭网络|网络配置`),
	qq2006Rule("researcher", `research|papers?|arxiv`, `调研|论文|文献`),
	qq2006Rule("writer", `writing|blog|obsidian|translate`, `写作|写文章|写文档|翻译|笔记|润色`),
	qq2006Rule("daily", `todo|errands`, `日常|行程|待办`),
	qq2006Rule("coder", `fix|debug|refactor|implement|coding|bug`, `修复|重构|代码|编程|开发`),
}

func qq2006FolderRule(job, names string) qq2006JobRule {
	return qq2006JobRule{job, regexp.MustCompile(`(?i)^(?:` + names + `)$`)}
}

// What the folder says, the nearest one first.
var qq2006Folders = []qq2006JobRule{
	qq2006FolderRule("investor", `(?:.*-)?investments?|finance|investing|stocks|投资|财报`),
	qq2006FolderRule("writer", `vault|obsidian|notes|writing|blog|.*_blog_src|resume|写作|笔记`),
	qq2006FolderRule("ops", `\.config|homelab|infra|devops|docker|adguard|freshrss|rsshub|jellyfin|lobechat|运维`),
	qq2006FolderRule("reviewer", `reviews?|code-review|审查`),
	qq2006FolderRule("researcher", `research|papers?|arxiv|论文|调研`),
	qq2006FolderRule("designer", `design|artwork|illustrations|视觉设计`),
	qq2006FolderRule("coder", `src|local|programs|repos|projects|code|dev|xdev`),
	qq2006FolderRule("daily", `downloads|movies|desktop|documents`),
}

// qq2006JobOf reads the job an agent is on out of its folder and its title:
// a folder that names a kind of work, then the title, then a plain code
// folder. "" when nothing tells.
func qq2006JobOf(dir, title string) string {
	plain := ""
	for d := path.Clean(strings.ReplaceAll(dir, `\`, "/")); d != "/" && d != "." && d != ""; {
		up, name := path.Split(d)
		for _, f := range qq2006Folders {
			if !f.re.MatchString(name) {
				continue
			}
			if f.job != "coder" && f.job != "daily" {
				return f.job
			}
			if plain == "" {
				plain = f.job
			}
			break
		}
		next := path.Clean(up)
		if next == d || up == "" {
			break
		}
		d = next
	}
	for _, t := range qq2006Tasks {
		if t.re.MatchString(title) {
			return t.job
		}
	}
	return plain
}

type qq2006BuddyKey struct{ seed, dir, title string }

// qq2006BuddyOf is the face and job of the agent (or chat) seed. The face
// stays the seed's own as its title changes, unless the job calls for one.
func (a *App) qq2006BuddyOf(seed, dir, title string) qq2006Buddy {
	b := a.qq2006BuddyBorn(seed, dir, title)
	if f := a.qq2006Dress()[seed]; f != "" && qq2006Art().faces[f] != nil { // qq2006_tabs.go: QQ Show
		b.face = f
	}
	return b
}

func (a *App) qq2006BuddyBorn(seed, dir, title string) qq2006Buddy {
	st := a.qq2006St()
	k := qq2006BuddyKey{seed, dir, title}
	if b, ok := st.buddies[k]; ok {
		return b
	}
	if st.buddies == nil || len(st.buddies) > 4096 {
		st.buddies = map[qq2006BuddyKey]qq2006Buddy{}
	}
	job := qq2006JobOf(dir, title)
	looks := qq2006JobFaces[job]
	if looks == nil {
		looks = qq2006FaceNames
	}
	b := qq2006Buddy{face: looks[hdsHashStr(hdsHash0, seed)%uint64(len(looks))], job: job}
	st.buddies[k] = b
	return b
}

// qq2006Brand is the frame and the ground of a program's friends.
func qq2006Brand(agent string) (frame, ground ui.Color) {
	switch agent {
	case "claude":
		return ui.Hex("#d97757"), ui.Hex("#fff1e3")
	case "codex":
		return ui.Hex("#4855ed"), ui.Hex("#e9ebff")
	case "gemini":
		return ui.Hex("#6945bf"), ui.Hex("#ebf6ff")
	case "grok":
		return ui.Hex("#3c4655"), ui.Hex("#eef2f6")
	case "agy", "antigravity":
		return ui.Hex("#008a68"), ui.Hex("#e2fff2")
	}
	return ui.Hex("#4b7cb5"), ui.Hex("#e8f2fc")
}

// qq2006Face draws a friend's framed picture: size across, frame and all. dot
// is how it is doing, the zero colour for none; op fades it with its row.
func qq2006Face(c *ui.Context, key any, bd qq2006Buddy, agent string, size float32, dot ui.Color, op float32) ui.Element {
	art := qq2006Art()
	frame, ground := qq2006Brand(agent)
	el := ui.Box(c.Key(key)).Size(size, size).Shrink(0)
	el.Children(func() {
		// Each part fades on its own: a layer for every row would cost the
		// list its cheap frames.
		fade := func(e ui.Element) ui.Element {
			if op < 1 {
				e.Opacity(op)
			}
			return e
		}
		fade(ui.Box(c).Absolute().Left(0).Top(0).Size(size, size).Background(ground).Border(1, w3Re(frame)))
		fade(qq2006Pic(c, art.faces[bd.face], size-2)).Absolute().Left(1).Top(1)
		if bm := art.jobs[bd.job]; bm != nil {
			js := float32(12)
			if size < 24 {
				js = 0
			}
			if js > 0 {
				fade(qq2006Pic(c, bm, js)).Absolute().Left(1).Top(size - 1 - js)
			}
		}
		if dot != (ui.Color{}) {
			ds := float32(7)
			if size < 24 {
				ds = 5
			}
			fade(ui.Box(c).Absolute().Left(size-ds).Top(size-ds).Size(ds, ds).ForceRadius(ds/2).
				Background(dot).Border(1, colorWhite))
		}
	})
	return el
}

// qq2006StatusInk is an agent's status as a colour: the dot on its face, and
// its tag's words.
func qq2006StatusInk(s herdr.AgentStatus) ui.Color {
	switch s {
	case herdr.StatusBlocked:
		return qqC.busy
	case herdr.StatusDone:
		return qqC.done
	case herdr.StatusWorking:
		return qqC.online
	}
	return ui.Hex("#8fa9c4")
}

// qq2006Tag is what stands at the end of a friend's name: what it waits for,
// as QQ 2006 said it. "" while there is nothing new.
func qq2006Tag(cv *herdr.Conversation, status herdr.AgentStatus) string {
	switch status {
	case herdr.StatusBlocked:
		switch cv.Pane.BlockedKind {
		case "usage_limit":
			return "[" + i18n.T("herdr.status.usageLimit", "Usage limit") + "]"
		case "disconnected":
			return "[" + i18n.T("herdr.status.disconnected", "Disconnected") + "]"
		}
		return i18n.T("qq2006.tagWaiting", "[Your turn!]")
	case herdr.StatusDone:
		return i18n.T("qq2006.tagNew", "[New message!]")
	case herdr.StatusWorking:
		return i18n.T("qq2006.tagTyping", "[Typing…]")
	}
	return ""
}

// qq2006Num is qq under QQ 2006 and other in every other look.
func qq2006Num(other, qq float32) float32 {
	if qq2006On() {
		return qq
	}
	return other
}

const (
	qq2006RowPadY  float32 = 6
	qq2006FaceSize float32 = 30
	qq2006RowH     float32 = 44
)

// qq2006RowStyle lays a friend's row out: the picture's height, a hairline
// under it, and the yellow of one with news.
func qq2006RowStyle(b ui.Element, p *theme.Palette, selected, hovered bool, status herdr.AgentStatus) {
	b.Height(qq2006RowH).Padding(qq2006RowPadY, 8, qq2006RowPadY, 8).Gap(8).AlignItems(ui.Start).ForceRadius(0)
	if selected {
		return
	}
	b.BorderWidth(0, 0, 1, 0).BorderColor(w3Re(ui.Hex("#dbe8f6")))
	switch {
	case hovered:
		b.Background(w3Re(qqC.listHover))
	case status == herdr.StatusBlocked, status == herdr.StatusDone:
		b.Background(ui.Hex("#fff9e0"))
	default:
		b.Background(ui.Transparent)
	}
}

// qq2006RowSub is a friend's second line: the group it is in, and the
// computer at the end when the list has more than one.
func qq2006RowSub(c *ui.Context, text, host string, ink ui.Color, op float32) {
	ui.Row(c.Key("qq-sub")).FillWidth().Gap(6).AlignItems(ui.Center).Height(16).Children(func() {
		t := ui.Text(c, text).Grow(1).MinWidth(0).FontSize(12).LineHeight(16.0 / 12).TextColor(ink).TextAlign(ui.Start).MaxLines(1).Ellipsis("…")
		if op < 1 {
			t.Opacity(op)
		}
		if host != "" {
			h := ui.Text(c, host).Shrink(0).FontSize(12).LineHeight(16.0 / 12).TextColor(ink.Alpha(.8)).NoWrap()
			if op < 1 {
				h.Opacity(op * .999)
			}
		}
	})
}

// w3SelPalette is p on a selected row: whatever the row draws in the
// list's own inks reads on the selection instead. The time, the spinner and
// the small marks were the list's grey on the blue bar.
func w3SelPalette(p *theme.Palette, fg ui.Color) *theme.Palette {
	q := *p
	q.Foreground = fg
	q.MutedForeground = fg.Alpha(.82)
	return &q
}
