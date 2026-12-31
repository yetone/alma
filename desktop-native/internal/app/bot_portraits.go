package app

import (
	"embed"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

//go:embed bot_portrait_assets/portrait_*.png
var botPortraitsFS embed.FS

const pixMainPortraitIdx = 9

var botPortraitLabels = []string{
	"学者猫",
	"耳机极客猫",
	"贝雷帽猫",
	"鸭舌帽猫",
	"护目镜猫",
	"侦探猫",
	"墨镜酷猫",
	"招财暖心猫",
	"Pix 主猫",
}

var (
	botPortraitsOnce sync.Once
	botPortraitsList []*ui.Bitmap
)

func loadBotPortraits() []*ui.Bitmap {
	botPortraitsOnce.Do(func() {
		matches, err := fs.Glob(botPortraitsFS, "bot_portrait_assets/portrait_*.png")
		if err != nil {
			return
		}
		sort.Strings(matches)
		for _, path := range matches {
			b, err := botPortraitsFS.ReadFile(path)
			if err != nil {
				continue
			}
			if bm, err := ui.DecodeBitmap(b); err == nil && bm != nil {
				botPortraitsList = append(botPortraitsList, bm)
			}
		}
	})
	return botPortraitsList
}

// parseBotPortraitIndex returns the 1-based portrait index for tokens like
// "p:1".."p:8", or 0 when raw is not a valid portrait token.
func parseBotPortraitIndex(raw string) int {
	list := loadBotPortraits()
	if len(list) == 0 {
		return 0
	}
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "p:") {
		return 0
	}
	idx, err := strconv.Atoi(strings.TrimPrefix(s, "p:"))
	if err != nil || idx < 1 || idx > len(list) {
		return 0
	}
	return idx
}

func botPortraitByIndex(idx int) *ui.Bitmap {
	list := loadBotPortraits()
	if idx < 1 || idx > len(list) {
		return nil
	}
	return list[idx-1]
}

func botPortraitLabel(idx int) string {
	if idx >= 1 && idx <= len(botPortraitLabels) {
		return botPortraitLabels[idx-1]
	}
	return "线稿肖像"
}

func botPortraitCircleView(c *ui.Context, p *theme.Palette, idx int, size float32) ui.Element {
	bm := botPortraitByIndex(idx)
	return ui.Box(c).Size(size, size).ForceRadius(size / 2).Clip().Shrink(0).
		Background(mascotDisc(p)).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
		if bm != nil {
			ui.Image(c.Key("pt"), bm).Size(size, size).Shrink(0)
		}
	})
}

// botPortraitFor returns an embedded monochrome line-art portrait matching
// Pix's style. Explicit "p:1".."p:N" tokens pick that portrait directly;
// fallback hashing uses the companion cats (1..8) so sub-bots stay distinct from Pix.
func botPortraitFor(avatar *string, seed string) *ui.Bitmap {
	list := loadBotPortraits()
	if len(list) == 0 {
		return nil
	}
	if avatar != nil {
		if idx := parseBotPortraitIndex(*avatar); idx > 0 {
			return list[idx-1]
		}
	}
	companionCount := len(list)
	if companionCount > 8 {
		companionCount = 8
	}
	return list[int(botAvatarHash(seed)%uint32(companionCount))]
}
