package app

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestBotIMAvatarMetrics(t *testing.T) {
	cases := []struct {
		avail    float32
		compact  bool
		wantSize float32
		wantGap  float32
	}{
		{760, true, botIMAvatar, botIMAvatarGap},
		{420, true, botIMAvatar, botIMAvatarGap},
		{0, true, botIMAvatar, botIMAvatarGap},
		{380, true, botIMAvatar, botIMAvatarGap},
		{340, true, botIMAvatarNarrow, botIMAvatarGapNarrow},
		{340, false, botIMAvatar, botIMAvatarGap},
		{760, false, botIMAvatar, botIMAvatarGap},
	}
	for _, tc := range cases {
		sz, gap := botIMAvatarMetrics(tc.avail, tc.compact)
		if sz != tc.wantSize || gap != tc.wantGap {
			t.Errorf("avail=%.0f compact=%v: got (%.0f, %.0f), want (%.0f, %.0f)", tc.avail, tc.compact, sz, gap, tc.wantSize, tc.wantGap)
		}
	}
}

func botIMHasNonBgInRect(img *image.RGBA, x0, y0, x1, y1 int, bg color.RGBA) bool {
	b := img.Bounds()
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if y0 < b.Min.Y {
		y0 = b.Min.Y
	}
	if x1 > b.Max.X {
		x1 = b.Max.X
	}
	if y1 > b.Max.Y {
		y1 = b.Max.Y
	}
	diff := func(a, c uint8) int {
		if a > c {
			return int(a - c)
		}
		return int(c - a)
	}
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			px := img.RGBAAt(x, y)
			if diff(px.R, bg.R) > 8 || diff(px.G, bg.G) > 8 || diff(px.B, bg.B) > 8 {
				return true
			}
		}
	}
	return false
}

func TestBotDMAvatars(t *testing.T) {
	for _, path := range []string{botDMAvatarsPath, botDMUserAvatarPath, botUserAvatarPath, botUserAvatarColorPath} {
		if !slices.Contains(settingsResetPaths["ui"], path) {
			t.Fatalf("%q missing from settingsResetPaths[ui]", path)
		}
	}

	base := time.Date(2026, 12, 30, 15, 0, 0, 0, time.UTC)
	newFixture := func(t *testing.T) (*App, *threadState) {
		t.Helper()
		a, ts := botIMDMFixture(t,
			botIMMsgAt(t, "u1", "user", base, map[string]any{"type": "text", "text": "在吗"}),
			botIMMsgAt(t, "b1", "assistant", base.Add(5*time.Second), map[string]any{"type": "text", "text": "在的，说吧"}),
			botIMMsgAt(t, "b2", "assistant", base.Add(25*time.Second), map[string]any{"type": "text", "text": "随时都在"}),
			botIMMsgAt(t, "u2", "user", base.Add(40*time.Second), map[string]any{"type": "text", "text": "好嘞"}),
		)
		a.settingsTree = map[string]any{"ui": map[string]any{}}
		return a, ts
	}

	for _, dark := range []bool{false, true} {
		a, ts := newFixture(t)
		tt := botIMTester(t, a, ts, dark, false, 420)
		botIMPump(tt)

		rUserOff, ok := tt.Find("在吗")
		if !ok {
			t.Fatalf("dark=%v: user message missing: %q", dark, tt.Texts())
		}
		r1Off, ok := tt.Find("在的，说吧")
		if !ok {
			t.Fatalf("dark=%v: b1 missing: %q", dark, tt.Texts())
		}
		if rUserOff.X <= r1Off.X {
			t.Errorf("dark=%v: user bubble (x=%.1f) should sit right of bot bubble (x=%.1f)", dark, rUserOff.X, r1Off.X)
		}
		if a.botDMAvatars() {
			t.Fatalf("dark=%v: botDMAvatars should default off", dark)
		}

		a.botDMSetAvatars(true)
		botIMPump(tt)
		name := map[bool]string{false: "light", true: "dark"}[dark]
		botIMShot(t, tt, "bot-dm-avatars-"+name+".png")

		r1, ok1 := tt.Find("在的，说吧")
		r2, ok2 := tt.Find("随时都在")
		if !ok1 || !ok2 {
			t.Fatalf("dark=%v: bot messages missing after enabling avatars: %q", dark, tt.Texts())
		}
		if shift := r1.X - r1Off.X; math.Abs(float64(shift-(botIMAvatar+botIMAvatarGap))) > 1.0 {
			t.Errorf("dark=%v: b1 shifted by %.1fpt, want %.0f±1pt", dark, shift, float32(botIMAvatar+botIMAvatarGap))
		}
		if math.Abs(float64(r1.X-r2.X)) > 1 {
			t.Errorf("dark=%v: consecutive bubbles misaligned: b1.X=%.1f, b2.X=%.1f", dark, r1.X, r2.X)
		}
		if n := len(tt.FindAll("Designer")); n != 0 {
			t.Errorf("dark=%v: %d Designer name rows in DM, want 0", dark, n)
		}

		// Sample the left avatar slot column (scale=2) for b1 (head) vs b2 (continuation).
		img := tt.Image()
		bg := img.RGBAAt(img.Bounds().Dx()-4, 4)
		slotX0 := int((botIMPadX) * 2)
		slotX1 := int((botIMPadX + botIMAvatar) * 2)
		y1Mid := int((r1.Y + r1.H/2) * 2)
		y2Mid := int((r2.Y + r2.H/2) * 2)
		if !botIMHasNonBgInRect(img, slotX0, y1Mid-18, slotX1, y1Mid+18, bg) {
			t.Errorf("dark=%v: no avatar pixels found beside group head b1 (x=[%d,%d], y=%d)", dark, slotX0, slotX1, y1Mid)
		}
		if botIMHasNonBgInRect(img, slotX0, y2Mid-12, slotX1, y2Mid+12, bg) {
			t.Errorf("dark=%v: unexpected avatar pixels beside continuation bubble b2 (x=[%d,%d], y=%d)", dark, slotX0, slotX1, y2Mid)
		}

		// Turning botDMAvatars back off restores the original x position.
		a.botDMSetAvatars(false)
		botIMPump(tt)
		r1Restored, ok := tt.Find("在的，说吧")
		if !ok {
			t.Fatalf("dark=%v: b1 missing after disabling avatars", dark)
		}
		if math.Abs(float64(r1Restored.X-r1Off.X)) > 1.0 {
			t.Errorf("dark=%v: b1.X after toggling off = %.1f, want %.1f±1", dark, r1Restored.X, r1Off.X)
		}
	}

	// Narrow viewport (340pt wide): compact avatar (20pt) and gap (6pt).
	a, ts := newFixture(t)
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Grow(1).Background(p.Background).Children(func() {
			a.botIMChat(c, p, ts)
		})
	}, 340, 420)
	tt.SetScale(2)
	tt.SetDark(false)
	botIMPump(tt)
	r1Off, ok := tt.Find("在的，说吧")
	if !ok {
		t.Fatalf("narrow off: b1 missing: %q", tt.Texts())
	}
	a.botDMSetAvatars(true)
	botIMPump(tt)
	botIMShot(t, tt, "bot-dm-avatars-narrow.png")
	for _, want := range []string{"在吗", "在的，说吧", "随时都在", "好嘞"} {
		if !tt.HasText(want) {
			t.Errorf("narrow on: message %q missing: %q", want, tt.Texts())
		}
	}
	r1On, _ := tt.Find("在的，说吧")
	r2On, _ := tt.Find("随时都在")
	wantNarrowShift := float32(botIMAvatarNarrow + botIMAvatarGapNarrow)
	if shift := r1On.X - r1Off.X; math.Abs(float64(shift-wantNarrowShift)) > 1.0 {
		t.Errorf("narrow shift=%.1fpt, want %.0f±1pt", shift, wantNarrowShift)
	}
	if math.Abs(float64(r1On.X-r2On.X)) > 1 {
		t.Errorf("narrow consecutive bubbles misaligned: b1.X=%.1f, b2.X=%.1f", r1On.X, r2On.X)
	}
}

func TestBotDMUserAvatars(t *testing.T) {
	base := time.Date(2026, 12, 30, 15, 30, 0, 0, time.UTC)
	newFixture := func(t *testing.T) (*App, *threadState) {
		t.Helper()
		a, ts := botIMDMFixture(t,
			botIMMsgAt(t, "u1", "user", base, map[string]any{"type": "text", "text": "先看一眼布局"}),
			botIMMsgAt(t, "u2", "user", base.Add(10*time.Second), map[string]any{"type": "text", "text": "这是连发第二条"}),
			botIMMsgAt(t, "b1", "assistant", base.Add(25*time.Second), map[string]any{"type": "text", "text": "收到，我来看"}),
			botIMMsgAt(t, "b2", "assistant", base.Add(40*time.Second), map[string]any{"type": "text", "text": "左右对称了"}),
			botIMMsgAt(t, "u3", "user", base.Add(55*time.Second), map[string]any{"type": "text", "text": "不错，收工"}),
		)
		a.settingsTree = map[string]any{"ui": map[string]any{}}
		return a, ts
	}

	for _, dark := range []bool{false, true} {
		a, ts := newFixture(t)
		tt := botIMTester(t, a, ts, dark, false, 480)
		botIMPump(tt)

		rU1Off, ok := tt.Find("先看一眼布局")
		if !ok {
			t.Fatalf("dark=%v: u1 missing: %q", dark, tt.Texts())
		}
		u1OffRight := rU1Off.X + rU1Off.W

		a.botDMSetAvatars(true)
		a.botDMSetUserAvatar(true)
		a.botSetUserAvatar("f:cloud:happy", "#527966")
		botIMPump(tt)
		name := map[bool]string{false: "light", true: "dark"}[dark]
		botIMShot(t, tt, "bot-dm-both-avatars-"+name+".png")

		rU1, ok1 := tt.Find("先看一眼布局")
		rU2, ok2 := tt.Find("这是连发第二条")
		rU3, ok3 := tt.Find("不错，收工")
		if !ok1 || !ok2 || !ok3 {
			t.Fatalf("dark=%v: user messages missing: %q", dark, tt.Texts())
		}
		u1Right := rU1.X + rU1.W
		u2Right := rU2.X + rU2.W
		wantShift := float32(botIMAvatar + botIMAvatarGap)
		if shift := u1OffRight - u1Right; math.Abs(float64(shift-wantShift)) > 1.0 {
			t.Errorf("dark=%v: u1 right shifted left by %.1fpt, want %.0f±1pt", dark, shift, wantShift)
		}
		if math.Abs(float64(u1Right-u2Right)) > 1.0 {
			t.Errorf("dark=%v: consecutive user bubbles misaligned: u1Right=%.1f, u2Right=%.1f", dark, u1Right, u2Right)
		}

		// Right avatar column (scale=2): pixels on u1 and u3 (heads), clean bg on u2 (continuation).
		img := tt.Image()
		bg := img.RGBAAt(4, 4)
		slotX0 := int((760 - botIMPadX - botIMAvatar) * 2)
		slotX1 := int((760 - botIMPadX) * 2)
		y1Mid := int((rU1.Y + rU1.H/2) * 2)
		y2Mid := int((rU2.Y + rU2.H/2) * 2)
		y3Mid := int((rU3.Y + rU3.H/2) * 2)
		if !botIMHasNonBgInRect(img, slotX0, y1Mid-18, slotX1, y1Mid+18, bg) {
			t.Errorf("dark=%v: no user avatar pixels beside u1", dark)
		}
		if botIMHasNonBgInRect(img, slotX0, y2Mid-12, slotX1, y2Mid+12, bg) {
			t.Errorf("dark=%v: unexpected user avatar pixels beside continuation u2", dark)
		}
		if !botIMHasNonBgInRect(img, slotX0, y3Mid-18, slotX1, y3Mid+18, bg) {
			t.Errorf("dark=%v: no user avatar pixels beside u3", dark)
		}

		// Switch to custom emoji avatar: appears only on group heads u1 and u3.
		a.botSetUserAvatar("🦊", "#a86452")
		botIMPump(tt)
		if got := len(tt.FindAll("🦊")); got != 2 {
			t.Errorf("dark=%v: got %d emoji avatars, want 2 (u1 and u3)", dark, got)
		}
		if !dark {
			botIMShot(t, tt, "bot-dm-user-emoji-light.png")
		}

		// Disable user avatar: right edge returns to baseline.
		a.botDMSetUserAvatar(false)
		botIMPump(tt)
		rU1Back, ok := tt.Find("先看一眼布局")
		if !ok {
			t.Fatalf("dark=%v: u1 missing after disabling user avatar", dark)
		}
		if math.Abs(float64((rU1Back.X+rU1Back.W)-u1OffRight)) > 1.0 {
			t.Errorf("dark=%v: u1 right after disabling = %.1f, want %.1f±1", dark, rU1Back.X+rU1Back.W, u1OffRight)
		}
	}

	// Narrow viewport (340pt wide) with both avatars enabled.
	a, ts := newFixture(t)
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Grow(1).Background(p.Background).Children(func() {
			a.botIMChat(c, p, ts)
		})
	}, 340, 480)
	tt.SetScale(2)
	tt.SetDark(false)
	botIMPump(tt)
	rU1Off, ok1 := tt.Find("先看一眼布局")
	rB1Off, ok2 := tt.Find("收到，我来看")
	if !ok1 || !ok2 {
		t.Fatalf("narrow off: messages missing: %q", tt.Texts())
	}
	u1OffRight := rU1Off.X + rU1Off.W

	a.botDMSetAvatars(true)
	a.botDMSetUserAvatar(true)
	a.botSetUserAvatar("f:cloud:happy", "#527966")
	botIMPump(tt)
	botIMShot(t, tt, "bot-dm-both-avatars-narrow.png")

	rU1On, _ := tt.Find("先看一眼布局")
	rB1On, _ := tt.Find("收到，我来看")
	wantNarrowShift := float32(botIMAvatarNarrow + botIMAvatarGapNarrow)
	if shift := u1OffRight - (rU1On.X + rU1On.W); math.Abs(float64(shift-wantNarrowShift)) > 1.0 {
		t.Errorf("narrow user shift=%.1fpt, want %.0f±1pt", shift, wantNarrowShift)
	}
	if shift := rB1On.X - rB1Off.X; math.Abs(float64(shift-wantNarrowShift)) > 1.0 {
		t.Errorf("narrow bot shift=%.1fpt, want %.0f±1pt", shift, wantNarrowShift)
	}
	for _, want := range []string{"先看一眼布局", "这是连发第二条", "收到，我来看", "左右对称了", "不错，收工"} {
		r, ok := tt.Find(want)
		if !ok {
			t.Errorf("narrow on: message %q missing", want)
			continue
		}
		if r.X < -1 || r.X+r.W > 341 {
			t.Errorf("narrow on: %q rect [%.1f, %.1f] overflows [0, 340]", want, r.X, r.X+r.W)
		}
	}
}

func TestBotDMNarrowRichMediaNoOverflow(t *testing.T) {
	url, data := botIMPic(t)
	src, err := ui.DecodeImage(data)
	if err != nil {
		t.Fatal(err)
	}
	st := &herdr.State{HerdrOnline: true, Live: true, Connected: true, Snapshot: herdr.Snapshot{
		Workspaces: []herdr.Workspace{{ID: "w2", Label: "alma"}},
		Panes: []herdr.Pane{
			{ID: "hc:nr1", WorkspaceID: "w2", Agent: "claude", TurnTitle: "NARROW_HERDR_CARD_CHECK", AgentStatus: "working"},
		},
	}}
	z6CardState = func() *herdr.State { return st }
	t.Cleanup(func() { z6CardState = nil })

	base := time.Date(2026, 12, 30, 16, 0, 0, 0, time.UTC)
	vc, vi := 2, 1
	b1 := botIMMsgAt(t, "b1", "assistant", base, map[string]any{"type": "text", "text": "这是一段很长的机器人回复，用来验证窄屏下开启左侧头像和版本切换器之后依然正常换行而不越界。"})
	b1.Metadata.VersionCount = &vc
	b1.Metadata.VersionIndex = &vi
	b2 := botIMMsgAt(t, "b2", "assistant", base.Add(10*time.Second),
		map[string]any{"type": "text", "text": "看看这张宽图"},
		map[string]any{"type": "file", "mediaType": "image/png", "url": url, "filename": "wide.png"},
	)
	b3 := botIMMsgAt(t, "b3", "assistant", base.Add(20*time.Second),
		map[string]any{"type": "tool-Bash", "toolCallId": "c1", "state": "output-available",
			"input":  map[string]any{"command": "alma herdr new"},
			"output": map[string]any{"stdout": "✅ Herdr chat started: hc:nr1 [claude] in \"alma\"\n", "stderr": "", "exitCode": 0}},
		map[string]any{"type": "text", "text": "ok"},
	)
	u1 := botIMMsgAt(t, "u1", "user", base.Add(30*time.Second),
		map[string]any{"type": "text", "text": "用户这边也发一段长文本和一张宽图验证右侧头像不挤出去"},
		map[string]any{"type": "file", "mediaType": "image/png", "url": url, "filename": "mine.png"},
	)
	vc10, vi10 := 10, 9
	b4 := botIMMsgAt(t, "b4", "assistant", base.Add(40*time.Second), map[string]any{"type": "text", "text": "十版本校验"})
	b4.Metadata.VersionCount = &vc10
	b4.Metadata.VersionIndex = &vi10
	vc100, vi100 := 100, 99
	b5 := botIMMsgAt(t, "b5", "assistant", base.Add(50*time.Second), map[string]any{"type": "text", "text": "百版本校验"})
	b5.Metadata.VersionCount = &vc100
	b5.Metadata.VersionIndex = &vi100
	a, ts := botIMDMFixture(t, b1, b2, b3, u1, b4, b5)
	a.settingsTree = map[string]any{"ui": map[string]any{}}
	a.msgState().media.pics = map[string]*cvTeamPic{url: {src: src, data: data}}
	a.botDMSetAvatars(true)
	a.botDMSetUserAvatar(true)
	a.botSetUserAvatar("f:orb:wink", "#565e8a")

	// botIMActionsW scales monotonically with multi-digit version pagers.
	rowB1 := &botIMRow{msg: &ts.data.Messages[0], s: a.botIMSenderOf(ts, &ts.data.Messages[0]), dm: true}
	rowB4 := &botIMRow{msg: &ts.data.Messages[4], s: a.botIMSenderOf(ts, &ts.data.Messages[4]), dm: true}
	rowB5 := &botIMRow{msg: &ts.data.Messages[5], s: a.botIMSenderOf(ts, &ts.data.Messages[5]), dm: true}
	w2, w10, w100 := a.botIMActionsW(ts, rowB1), a.botIMActionsW(ts, rowB4), a.botIMActionsW(ts, rowB5)
	if !(w2 < w10 && w10 < w100) {
		t.Errorf("botIMActionsW should grow with version digits: 2/2=%.1f, 10/10=%.1f, 100/100=%.1f", w2, w10, w100)
	}

	// botIMHerdrW must respect the body budget including avatar + action bar.
	rowB3 := &botIMRow{msg: &ts.data.Messages[2], s: a.botIMSenderOf(ts, &ts.data.Messages[2]), dm: true}
	if hw := a.botIMHerdrW(ts, rowB3, 340); hw >= botIMHerdrMinW || hw <= 0 {
		t.Errorf("botIMHerdrW(340) = %.1f, want (0, %.0f)", hw, float32(botIMHerdrMinW))
	}

	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Grow(1).Background(p.Background).Children(func() {
			a.botIMChat(c, p, ts)
		})
	}, 340, 960)
	tt.SetScale(2)
	tt.SetDark(false)
	botIMPump(tt)
	botIMShot(t, tt, "bot-dm-narrow-rich.png")

	for _, want := range []string{"10/10", "100/100"} {
		if !tt.HasText(want) {
			t.Errorf("version pager label %q missing: %q", want, tt.Texts())
		}
	}

	for _, txt := range tt.Texts() {
		if txt == "" {
			continue
		}
		for _, r := range tt.FindAll(txt) {
			if r.X < -1 || r.X+r.W > 341 {
				t.Errorf("text %q rect [%.1f, %.1f] overflows [0, 340]", txt, r.X, r.X+r.W)
			}
		}
	}
	for i, r := range tt.FindAll("More") {
		if r.X < -1 || r.X+r.W > 341 {
			t.Errorf("More[%d] rect [%.1f, %.1f] overflows [0, 340]", i, r.X, r.X+r.W)
		}
	}
}

func TestBotDMAvatarsSettingsUI(t *testing.T) {
	sAdvOpen = map[string]bool{"ui": true}
	t.Cleanup(func() { sAdvOpen = map[string]bool{} })

	sh := newSettingsHarness(t, "ui", 2600)
	sh.frames(20)

	if !sh.tt.HasText("Show bot avatar in DMs") || !sh.tt.HasText("Show my avatar in DMs") {
		t.Fatalf("avatar switches missing in UI settings: %q", sh.tt.Texts())
	}
	if sh.tt.HasText("My avatar") {
		t.Fatal("My avatar picker row should stay hidden while Show my avatar in DMs is off")
	}

	// While Show my avatar in DMs is off, searching "my avatar" redirects to the toggle row.
	var myAvHit *settingsHit
	for _, h := range sh.a.settingsSearch("my avatar") {
		if h.id == "extra:settings.ui.botUserAvatar" {
			h := h
			myAvHit = &h
			break
		}
	}
	if myAvHit == nil || myAvHit.anchor != "settings-ui-bot-dm-user-avatar" {
		t.Fatalf("search \"my avatar\" while off = %+v, want anchor settings-ui-bot-dm-user-avatar", myAvHit)
	}
	sh.a.settingsJump(*myAvHit)
	sh.frames(3)
	if a2Anc.id != "settings-ui-bot-dm-user-avatar" || a2Anc.reveal {
		t.Fatalf("jump while off landed on anchor=%q reveal=%v, want settings-ui-bot-dm-user-avatar revealed", a2Anc.id, a2Anc.reveal)
	}
	sh.frames(300)

	// Turn on bot avatar.
	sh.clickSwitch(t, "Show bot avatar in DMs")
	sh.waitPut(t, 1)
	sh.frames(5)
	if !sh.a.botDMAvatars() {
		t.Fatal("Show bot avatar in DMs did not persist true")
	}

	// Turn on user avatar -> My avatar row appears and search now targets it directly.
	sh.clickSwitch(t, "Show my avatar in DMs")
	sh.waitPut(t, 2)
	sh.frames(5)
	if !sh.a.botDMUserAvatar() {
		t.Fatal("Show my avatar in DMs did not persist true")
	}
	if !sh.tt.HasText("My avatar") {
		t.Fatal("My avatar row did not appear after turning on Show my avatar in DMs")
	}
	myAvHit = nil
	for _, h := range sh.a.settingsSearch("my avatar") {
		if h.id == "extra:settings.ui.botUserAvatar" {
			h := h
			myAvHit = &h
			break
		}
	}
	if myAvHit == nil || myAvHit.anchor != "settings-ui-bot-user-avatar" {
		t.Fatalf("search \"my avatar\" while on = %+v, want anchor settings-ui-bot-user-avatar", myAvHit)
	}
	sh.a.settingsJump(*myAvHit)
	sh.frames(3)
	if a2Anc.id != "settings-ui-bot-user-avatar" || a2Anc.reveal {
		t.Fatalf("jump while on landed on anchor=%q reveal=%v, want settings-ui-bot-user-avatar revealed", a2Anc.id, a2Anc.reveal)
	}
	sh.frames(300)

	// Open picker: all three official modes (Geometric, Emoji, Picture) are present.
	sh.click(t, "Change")
	sh.frames(10)
	for _, tab := range []string{"Geometric", "Emoji", "Picture"} {
		if !sh.tt.HasText(tab) {
			t.Fatalf("picker mode %q missing: %q", tab, sh.tt.Texts())
		}
	}
	botIMShot(t, sh.tt, "settings-ui-dm-avatars.png")

	// Randomize updates ui.botUserAvatar with an f: token and saves.
	puts := sh.putCount()
	sh.click(t, "Randomize")
	sh.waitPut(t, puts+1)
	sh.frames(5)
	av, col := sh.a.botUserAvatar()
	if av == nil || !strings.HasPrefix(*av, "f:") {
		t.Fatalf("Randomize left botUserAvatar=%v (color=%q), want f: token", av, col)
	}

	// Enable Bot DMs in the chat view: avatar rows and picker hide cleanly,
	// picker state resets, and searching any avatar option redirects to the view switch
	// (opening the Advanced fold if closed).
	puts = sh.putCount()
	sh.clickSwitch(t, "Bot DMs in the chat view")
	sh.waitPut(t, puts+1)
	sh.frames(5)
	for _, hidden := range []string{"Show bot avatar in DMs", "Show my avatar in DMs", "My avatar", "Randomize"} {
		if sh.tt.HasText(hidden) {
			t.Fatalf("%q should be hidden while Bot DMs in the chat view is enabled", hidden)
		}
	}
	if st := uiSState(&sh.a.sw); st.userAvatarOpen || st.userAvatarPick.emojiMode || st.userAvatarLast != "" {
		t.Fatalf("enabling chat view did not clear picker state: open=%v emojiMode=%v last=%q", st.userAvatarOpen, st.userAvatarPick.emojiMode, st.userAvatarLast)
	}
	for _, tc := range []struct{ query, id string }{
		{"show bot avatar", "extra:settings.ui.botDMAvatars"},
		{"show my avatar", "extra:settings.ui.botDMUserAvatar"},
		{"my avatar", "extra:settings.ui.botUserAvatar"},
	} {
		var hit *settingsHit
		for _, h := range sh.a.settingsSearch(tc.query) {
			if h.id == tc.id {
				h := h
				hit = &h
				break
			}
		}
		if hit == nil || hit.anchor != "settings-ui-bot-dm-view" {
			t.Fatalf("search %q while chat view on = %+v, want anchor settings-ui-bot-dm-view", tc.query, hit)
		}
		if tc.id == "extra:settings.ui.botDMAvatars" {
			sAdvOpen["ui"] = false
			sh.a.settingsJump(*hit)
			sh.frames(3)
			if !sAdvOpen["ui"] || a2Anc.id != "settings-ui-bot-dm-view" || a2Anc.reveal {
				t.Fatalf("jump while chat view on: advOpen=%v anchor=%q reveal=%v, want true/settings-ui-bot-dm-view/false", sAdvOpen["ui"], a2Anc.id, a2Anc.reveal)
			}
			sh.frames(300)
		}
	}

	// Disable Bot DMs in the chat view: avatar rows reappear with saved toggles intact and picker collapsed.
	puts = sh.putCount()
	sh.clickSwitch(t, "Bot DMs in the chat view")
	sh.waitPut(t, puts+1)
	sh.frames(5)
	if !sh.a.sw.on(botDMAvatarsPath) || !sh.a.sw.on(botDMUserAvatarPath) {
		t.Fatal("disabling chat view should preserve saved avatar toggles")
	}
	for _, shown := range []string{"Show bot avatar in DMs", "Show my avatar in DMs", "My avatar"} {
		if !sh.tt.HasText(shown) {
			t.Fatalf("%q did not reappear after disabling chat view", shown)
		}
	}
	if sh.tt.HasText("Randomize") {
		t.Fatal("user avatar picker should remain collapsed after returning to bubble view")
	}

	// Switch to Emoji without typing anything (leaving ui.botUserAvatar empty while emojiMode is true),
	// then restore defaults and verify picker open state & emojiMode reset cleanly on reopen.
	sh.click(t, "Change")
	sh.frames(5)
	sh.click(t, "Emoji")
	sh.frames(5)
	if got := sh.a.sw.str(botUserAvatarPath); got != "" {
		t.Fatalf("switching to empty Emoji left ui.botUserAvatar=%q, want empty", got)
	}
	if st := uiSState(&sh.a.sw); !st.userAvatarPick.emojiMode || !st.userAvatarOpen {
		t.Fatalf("expected picker open in emojiMode before restoreDefaults, got open=%v emojiMode=%v", st.userAvatarOpen, st.userAvatarPick.emojiMode)
	}

	sh.a.restoreDefaults("ui")
	sh.frames(5)
	if !sh.a.pageAtDefaults("ui") {
		t.Fatal("ui page not at defaults after restoreDefaults")
	}
	if sh.a.botDMAvatars() || sh.a.botDMUserAvatar() {
		t.Fatal("restoreDefaults did not reset avatar toggles to off")
	}
	if st := uiSState(&sh.a.sw); st.userAvatarOpen || st.userAvatarPick.emojiMode || st.userAvatarLast != "" {
		t.Fatalf("restoreDefaults did not clear picker state: open=%v emojiMode=%v last=%q", st.userAvatarOpen, st.userAvatarPick.emojiMode, st.userAvatarLast)
	}

	// Re-enable Show my avatar in DMs: picker stays collapsed and reopens cleanly in Geometric mode.
	puts = sh.putCount()
	sh.clickSwitch(t, "Show my avatar in DMs")
	sh.waitPut(t, puts+1)
	sh.frames(5)
	if sh.tt.HasText("Randomize") {
		t.Fatal("picker should stay collapsed after re-enabling Show my avatar in DMs post-reset")
	}
	sh.click(t, "Change")
	sh.frames(5)
	if st := uiSState(&sh.a.sw); !st.userAvatarOpen || st.userAvatarPick.emojiMode {
		t.Fatalf("picker reopen after restoreDefaults: open=%v emojiMode=%v, want open=true emojiMode=false", st.userAvatarOpen, st.userAvatarPick.emojiMode)
	}

	// Final cleanup back to defaults.
	sh.a.restoreDefaults("ui")
	sh.frames(5)
	if !sh.a.pageAtDefaults("ui") {
		t.Fatal("ui page not at defaults after final restoreDefaults")
	}
}

func TestBotDMUserAvatarPicture(t *testing.T) {
	sAdvOpen = map[string]bool{"ui": true}
	t.Cleanup(func() { sAdvOpen = map[string]bool{} })
	botPicsForget()
	t.Cleanup(botPicsForget)

	photo := botPicPhoto(t)
	botPicPickHook = func() string { return photo }
	t.Cleanup(func() { botPicPickHook = nil })

	var mu sync.Mutex
	var sent []byte
	nextPicID := testBotPic
	reads := 0
	sh := newSettingsHarnessWith(t, "ui", 2600, func(w http.ResponseWriter, r *http.Request) bool {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "POST /api/bots/pictures":
			var in struct{ Data string }
			_ = json.NewDecoder(r.Body).Decode(&in)
			sent, _ = base64.StdEncoding.DecodeString(in.Data)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": nextPicID})
			return true
		case "GET /api/bots/pictures/" + testBotPic:
			reads++
			_, _ = w.Write(sent)
			return true
		}
		return false
	})
	sh.frames(20)

	wantFace := botAvatarDefaultToken(botUserAvatarSeed)
	wantFull := wantFace + ":" + testBotPic

	// Enable Show my avatar in DMs, open picker, click Picture to upload via /api/bots/pictures.
	puts := sh.putCount()
	sh.clickSwitch(t, "Show my avatar in DMs")
	sh.waitPut(t, puts+1)
	sh.frames(5)
	sh.click(t, "Change")
	sh.frames(5)

	puts = sh.putCount()
	sh.click(t, "Picture")
	sh.waitPut(t, puts+1)
	sh.frames(10)

	av, _ := sh.a.botUserAvatar()
	if av == nil || *av != wantFull {
		t.Fatalf("after Picture pick: botUserAvatar=%v, want %q", av, wantFull)
	}
	mu.Lock()
	img, _, err := image.Decode(bytes.NewReader(sent))
	mu.Unlock()
	if err != nil || img.Bounds().Dx() != botPicSize || img.Bounds().Dy() != botPicSize {
		t.Fatalf("uploaded picture = %v (%v), want %dx%d square", img, err, botPicSize, botPicSize)
	}
	mu.Lock()
	initialReads := reads
	mu.Unlock()
	if got, _ := botPicture(testBotPic); got == nil || initialReads != 0 {
		t.Fatalf("picked picture not cached locally (img=%v, reads=%d)", got != nil, initialReads)
	}
	if !sh.tt.HasText("Choose another…") {
		t.Fatalf("Choose another… button missing in picture mode: %q", sh.tt.Texts())
	}
	if sh.tt.HasText("Cloud") {
		t.Fatal("geometric shapes should be hidden while picture mode is active")
	}

	// Switch to Geometric and back to Picture without reopening the file dialog.
	puts = sh.putCount()
	sh.click(t, "Geometric")
	sh.waitPut(t, puts+1)
	sh.frames(5)
	if got := sh.a.sw.str(botUserAvatarPath); got != wantFace {
		t.Fatalf("after switching to Geometric: %q, want %q", got, wantFace)
	}
	botPicPickHook = func() string { t.Error("unexpected file dialog on returning to Picture"); return "" }
	puts = sh.putCount()
	sh.click(t, "Picture")
	sh.waitPut(t, puts+1)
	sh.frames(5)
	if got := sh.a.sw.str(botUserAvatarPath); got != wantFull {
		t.Fatalf("after returning to Picture: %q, want %q", got, wantFull)
	}

	// Cold fetch + DM bubble rendering: clearing cache causes botIMChat to fetch once via GET /api/bots/pictures/<id>.
	botPicsForget()
	base := time.Date(2026, 12, 31, 1, 0, 0, 0, time.UTC)
	dmApp, ts := botIMDMFixture(t,
		botIMMsgAt(t, "u1", "user", base, map[string]any{"type": "text", "text": "换上我自己的头像"}),
		botIMMsgAt(t, "u2", "user", base.Add(10*time.Second), map[string]any{"type": "text", "text": "连续第二句不重复显示"}),
		botIMMsgAt(t, "b1", "assistant", base.Add(20*time.Second), map[string]any{"type": "text", "text": "好看，收到"}),
	)
	dmApp.client = sh.a.client
	dmApp.settingsTree = map[string]any{"ui": map[string]any{}}
	dmApp.botDMSetAvatars(true)
	dmApp.botDMSetUserAvatar(true)
	dmApp.botSetUserAvatar(wantFull, "#527966")

	tt := botIMTester(t, dmApp, ts, false, false, 420)
	botIMPump(tt)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if got, _ := botPicture(testBotPic); got != nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if got, _ := botPicture(testBotPic); got == nil {
		t.Fatal("user picture was not fetched from /api/bots/pictures/<id>")
	}
	mu.Lock()
	gotReads := reads
	mu.Unlock()
	if gotReads != 1 {
		t.Errorf("GET /api/bots/pictures reads = %d, want 1", gotReads)
	}
	botIMPump(tt)
	botIMShot(t, tt, "bot-dm-user-picture-light.png")

	rU1, ok1 := tt.Find("换上我自己的头像")
	rU2, ok2 := tt.Find("连续第二句不重复显示")
	if !ok1 || !ok2 {
		t.Fatalf("user messages missing: %q", tt.Texts())
	}
	rendered := tt.Image()
	bg := rendered.RGBAAt(4, 4)
	slotX0 := int((760 - botIMPadX - botIMAvatar) * 2)
	slotX1 := int((760 - botIMPadX) * 2)
	y1Mid := int((rU1.Y + rU1.H/2) * 2)
	y2Mid := int((rU2.Y + rU2.H/2) * 2)
	if !botIMHasNonBgInRect(rendered, slotX0, y1Mid-18, slotX1, y1Mid+18, bg) {
		t.Error("no user picture pixels found beside group head u1")
	}
	if botIMHasNonBgInRect(rendered, slotX0, y2Mid-12, slotX1, y2Mid+12, bg) {
		t.Error("unexpected user picture pixels beside continuation bubble u2")
	}

	// Restore defaults clears picture state cleanly.
	sh.a.restoreDefaults("ui")
	sh.frames(5)
	if st := uiSState(&sh.a.sw); st.userAvatarOpen || st.userAvatarPick.picMode || st.userAvatarPick.picture != "" || st.userAvatarLast != "" {
		t.Fatalf("restoreDefaults did not clear picture picker state: open=%v picMode=%v picture=%q last=%q",
			st.userAvatarOpen, st.userAvatarPick.picMode, st.userAvatarPick.picture, st.userAvatarLast)
	}

	// Delayed upload callback must be ignored if the user toggled the switch off/on
	// and reopened the picker with a newer selection before the stale upload finishes.
	const stalePic = "fedcba9876543210fedcba9876543210"
	mu.Lock()
	nextPicID = stalePic
	mu.Unlock()
	started := make(chan struct{})
	release := make(chan struct{})
	botPicPickHook = func() string {
		close(started)
		<-release
		return photo
	}

	puts = sh.putCount()
	sh.clickSwitch(t, "Show my avatar in DMs")
	sh.waitPut(t, puts+1)
	sh.frames(5)
	sh.click(t, "Change")
	sh.frames(5)
	sh.click(t, "Picture")
	sh.frames(2)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("delayed picture pick did not start")
	}

	// Toggle off -> on -> reopen picker -> choose a newer geometric avatar while upload is in flight.
	puts = sh.putCount()
	sh.clickSwitch(t, "Show my avatar in DMs")
	sh.waitPut(t, puts+1)
	sh.frames(5)
	puts = sh.putCount()
	sh.clickSwitch(t, "Show my avatar in DMs")
	sh.waitPut(t, puts+1)
	sh.frames(5)
	sh.click(t, "Change")
	sh.frames(5)
	puts = sh.putCount()
	sh.click(t, "Randomize")
	sh.waitPut(t, puts+1)
	sh.frames(5)
	keptAv := sh.a.sw.str(botUserAvatarPath)
	if !strings.HasPrefix(keptAv, "f:") || strings.Contains(keptAv, stalePic) {
		t.Fatalf("expected randomized face before releasing stale upload, got %q", keptAv)
	}

	// Release stale upload and wait for botPicPick's a.update callback (botPictureKeep runs right before got).
	close(release)
	sh.until(t, "stale upload callback settled", func() bool {
		got, _ := botPicture(stalePic)
		return got != nil
	})
	sh.frames(10)

	if got := sh.a.sw.str(botUserAvatarPath); got != keptAv {
		t.Fatalf("stale upload overwrote newer avatar: got %q, want %q", got, keptAv)
	}
	if st := uiSState(&sh.a.sw); st.userAvatarPick.picMode || st.userAvatarPick.picture != "" {
		t.Fatalf("stale upload mutated picker state: picMode=%v picture=%q", st.userAvatarPick.picMode, st.userAvatarPick.picture)
	}

	sh.a.restoreDefaults("ui")
	sh.frames(5)
}
