package app

import (
	"bytes"
	"embed"
	"image"
	"image/draw"
	"image/png"
	"sync"

	"github.com/egoist/mygo/ui"
)

// QQ 2006's drawn pictures. The faces, the job marks and the small icons are
// wilbeibi/herdr-qq2006's own art (MIT, assets/qq2006/LICENSE); the penguin
// and the chat window's tool pictures are Alma's. Nothing here is Tencent's.
//
//go:embed assets/qq2006/*.png assets/qq2006/LICENSE
var qq2006Files embed.FS

// The sheets' cells, in their order.
var (
	qq2006FaceNames = []string{"coder", "scholar", "runner", "scientist", "rocker", "reviewer", "tester", "researcher", "writer", "ops", "designer", "planner"}
	qq2006JobNames  = []string{"coder", "reviewer", "researcher", "investor", "writer", "ops", "daily", "designer"}
	qq2006IconNames = []string{"chat", "file", "folder", "folder-open", "group", "horn", "search", "sound-on", "sound-off", "qq-penguin", "qq-penguin-off", "av-penguin", "ctl-split-r", "ctl-split-d", "ctl-plus", "ctl-close", "level-sun", "level-moon", "level-star"}
	qq2006ToolNames = []string{"face", "nudge", "share", "changes", "splitr", "splitd", "show"}
)

type qq2006Pictures struct {
	faces, jobs, icons, tools map[string]*ui.Bitmap
	penguin                   *ui.Bitmap
}

var qq2006Art = sync.OnceValue(func() *qq2006Pictures {
	faces, jobs := qq2006Sheet("faces.png", 56, 56), qq2006Sheet("jobs.png", 12, 12)
	icons, tools := qq2006Sheet("icons.png", 16, 16), qq2006Sheet("tools.png", 32, 32)
	named := func(cells []*image.NRGBA, names []string, pixels bool) map[string]*ui.Bitmap {
		m := make(map[string]*ui.Bitmap, len(names))
		for i, n := range names {
			if i >= len(cells) {
				break
			}
			b := ui.NewBitmap(cells[i])
			if pixels {
				b = b.Pixelated()
			}
			m[n] = b
		}
		return m
	}
	art := &qq2006Pictures{
		faces: named(faces, qq2006FaceNames, false),
		jobs:  named(jobs, qq2006JobNames, true),
		icons: named(icons, qq2006IconNames, true),
		tools: named(tools, qq2006ToolNames, false),
	}
	if img := qq2006PNG("penguin.png"); img != nil {
		art.penguin = ui.NewBitmap(img)
	}
	return art
})

func qq2006PNG(name string) image.Image {
	raw, err := qq2006Files.ReadFile("assets/qq2006/" + name)
	if err != nil {
		return nil
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	return img
}

// qq2006Sheet cuts a sheet into its w×h cells, row by row.
func qq2006Sheet(name string, w, h int) []*image.NRGBA {
	img := qq2006PNG(name)
	if img == nil {
		return nil
	}
	b := img.Bounds()
	var out []*image.NRGBA
	for y := b.Min.Y; y+h <= b.Max.Y; y += h {
		for x := b.Min.X; x+w <= b.Max.X; x += w {
			cell := image.NewNRGBA(image.Rect(0, 0, w, h))
			draw.Draw(cell, cell.Bounds(), img, image.Pt(x, y), draw.Src)
			out = append(out, cell)
		}
	}
	return out
}

// qq2006Pic draws one of the pictures at size; a missing one is a box as big.
func qq2006Pic(c *ui.Context, bm *ui.Bitmap, size float32) ui.Element {
	if bm == nil {
		return ui.Box(c).Size(size, size).Shrink(0)
	}
	return ui.Image(c, bm).Size(size, size).Shrink(0)
}

func qq2006Icon(c *ui.Context, name string, size float32) ui.Element {
	return qq2006Pic(c, qq2006Art().icons[name], size)
}
