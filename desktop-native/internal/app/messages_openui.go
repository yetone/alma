package app

import (
	"compress/gzip"
	"io"
	"strconv"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/yetone/alma/desktop-native/internal/ledger"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A desktop capability hint on the current turn only. No second model or tool.
const openUIHint = `Alma desktop can display OpenUI Lang. Prefer Markdown. When requested or useful for interaction, include an openui fence in your reply, e.g.
` + "```openui\n" + `root = Card([TextContent("Count " + $n), Buttons([Button("+1", @Set($n, $n + 1))])])
$n = 0
` + "```\n" + `Use one assignment per line. Charts can use BarChart(["A","B"],[Series("Count",[2,3])]). @ToAssistant("...") prepares a draft. No remote assets, Query or Mutation. Use a text fence for source only.`

const openUIPage = `<div id="openui"></div><pre id="openui-source" style="white-space:pre-wrap;overflow-wrap:anywhere">OpenUI …</pre>`

// Keep the bundle out of the initial document (WebView2 limits its size).
// Decompress it once, only when a reply actually contains an OpenUI card.
var openUIBoot = sync.OnceValue(func() string {
	js := openUIAsset("openui-bundle.min.js.gz")
	css := openUIAsset("openui-styles.css.gz")
	render, err := openUIAssets.ReadFile("openui/render.js")
	if err != nil || js == "" || css == "" {
		return ""
	}
	return "(() => {\n" + js + "\nconst css = " + bpgJS(css) + ";\n" + string(render) + "\n})()"
})

func openUIAsset(name string) string {
	f, err := openUIAssets.Open("openui/" + name)
	if err != nil {
		return ""
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return ""
	}
	defer z.Close()
	data, err := io.ReadAll(z)
	if err != nil {
		return ""
	}
	return string(data)
}

func openUIUpdate(source string, streaming bool) string {
	return "window.renderOpenUI(" + bpgJS(source) + "," + strconv.FormatBool(streaming) + ")"
}

func (a *App) msgOpenUIBlock(p *theme.Palette) func(*ui.Context, *markdown.CodeBlockView) {
	return func(c *ui.Context, b *markdown.CodeBlockView) {
		m := a.msgPass.m
		if webBuild || m == nil || m.Role() != "assistant" || (b.Open && !a.msgPass.streaming) {
			markdown.DefaultCodeBlock(c, b)
			return
		}
		// The element ID distinguishes identical cards, even in different parts
		// of the same message. Keep one WebView as this fence grows.
		box := ui.Column(c).AlignSelf(ui.Stretch)
		key := "openui/" + ledger.SendKey(m) + "/" + strconv.FormatUint(box.ID(), 10)
		// After the widget's loading timeout a missing WebView means the
		// platform could not create one. Keep the original code readable.
		if w := a.bpg().widgets[key]; w != nil && w.loaded && w.view == nil {
			markdown.DefaultCodeBlock(c, b)
			return
		}
		thread := a.current
		box.Children(func() {
			a.bpWidgetFor(c, p, key, &bpgInput{html: openUIPage, seamless: true}, false, thread, func(text string) {
				if thread != "" && a.current == thread {
					if prev := a.draft[thread]; prev != "" {
						text = prev + "\n" + text
					}
					a.draft[thread] = text
					a.n3aS().focus[thread] = true
				}
			})
		})
		w := a.bpg().widgets[key]
		if !w.loaded || w.view == nil {
			return
		}
		source := b.Code()
		// Closing a fence enables input even if the source stayed the same.
		state := strconv.FormatBool(b.Open) + source
		if w.lastSent == state {
			return
		}
		if w.lastSent == "" {
			w.eval(openUIBoot())
		}
		w.lastSent = state
		w.eval(openUIUpdate(source, b.Open))
	}
}
