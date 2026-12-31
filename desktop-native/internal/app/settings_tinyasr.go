/**
 * [INPUT]: 从语言清单和用户数据目录读取本机语言包状态。
 * [OUTPUT]: 提供语言选择、下载进度、删除操作和中文样音测试。
 * [POS]: 在语音设置中替换 Whisper 的模型列表。下载跨窗口保留。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
	"github.com/yetone/alma/desktop-native/internal/tinyasr"
)

func spInputOptions() []selOpt {
	opts := speechProviderOpts(selOpt{"local", i18n.T("settings.speechProviders.whisperLocal", "On-device Whisper")}, false)
	if webBuild {
		return opts
	}
	return slices.Insert(opts, 1, selOpt{spTinyID, i18n.T("settings.speechProviders.tinyasrLocal", "On-device TinyASR")})
}

var spTinyLanguages = []selOpt{
	{"zh-Hans", "简体中文"}, {"zh-Hant", "繁體中文"}, {"yue", "粵語"}, {"en", "English"},
	{"ja", "日本語"}, {"ko", "한국어"}, {"de", "Deutsch"}, {"fr", "Français"}, {"es", "Español"},
	{"it", "Italiano"}, {"pt", "Português"}, {"ru", "Русский"}, {"uk", "Українська"},
	{"tr", "Türkçe"}, {"az", "Azərbaycan dili"}, {"vi", "Tiếng Việt"},
}

// 同一时刻只写入一个语言包，防止并发删除共享文件。
type spTinyFiles struct {
	busy      bool
	model     string
	progress  int
	err       string
	installed map[string]bool
}

func (a *App) tinyASRRows(c *ui.Context, p *theme.Palette, st *whisperState) {
	s := &a.sw
	lang := spTinyLanguage(s.str(spTinyLanguageKey))
	T := i18n.T
	a2Mark(c, p, "settings-whisper-language", sRowOf(c.Key("tinyasr-language"), p, sRowSpec{
		title: T("settings.whisper.language", "Recognition language"),
		control: func() {
			if v, ok := s.rowSelect(c, p, "tinyasr-language", lang, spTinyLanguages); ok {
				s.set(spTinyLanguageKey, v)
				st.testFor = ""
			}
		},
	}))
	if sCap != nil {
		return
	}
	pack, _ := tinyasr.ForLanguage(lang)
	files := &a.sp.tinyFiles
	name := pack.Model.Name
	if files.installed == nil {
		files.installed = map[string]bool{}
	}
	if _, ok := files.installed[name]; !ok {
		files.installed[name] = pack.Installed(spTinyDir())
	}
	installed := files.installed[name]
	var labels []string
	for _, opt := range spTinyLanguages {
		if slices.Contains(pack.Languages, opt.value) {
			labels = append(labels, opt.label)
		}
	}
	label := strings.Join(labels, " / ")
	size := int64(0)
	for _, asset := range pack.Files() {
		size += asset.Size
	}
	v := voiceItem{
		name: label, sub: fmt.Sprintf("TinyASR · %.1f MiB", float64(size)/(1<<20)), installed: installed,
		off: files.busy, download: func() { a.tinyASRChange(st, pack, false) },
		tail:        func() { sValue(c, p, T("settings.readAloud.installed", "Installed")) },
		removeLabel: T("common.delete", "Delete"),
	}
	if !files.busy {
		v.remove = func() {
			a.g5Confirm(T("settings.whisper.deleteConfirm", "Are you sure you want to delete this model?"), func() { a.tinyASRChange(st, pack, true) })
		}
	}
	if name == files.model {
		v.loading = files.busy && !installed
		v.removing = files.busy && installed
		v.figure = fmt.Sprintf("%d%%", files.progress)
		v.detail = "TinyASR"
		v.pct = float32(files.progress)
		v.err = files.err
	}
	voiceItemRow(c, p, "tinyasr-"+name, v)
	if installed && v.err != "" {
		sDesc(c, p, v.err, 0)
	}
	// 内置样音只说普通话。
	if installed && !v.removing && strings.HasPrefix(lang, "zh-") {
		a.speechInputTestRow(c, p, st, speechProvider{id: spTinyID})
	}
}

func (a *App) tinyASRChange(st *whisperState, pack tinyasr.Pack, remove bool) {
	files := &a.sp.tinyFiles
	if files.busy {
		return
	}
	files.model, files.busy, files.progress, files.err = pack.Model.Name, true, 0, ""
	st.testFor = ""
	dir := spTinyDir()
	tr := a.sp.tiny
	go func() {
		var err error
		if remove {
			err = pack.Remove(dir)
			if tr != nil {
				tr.Close()
			}
		} else {
			client := c3UpdClient()
			defer client.CloseIdleConnections()
			err = pack.Install(a.ctx, client, dir, func(pct int) {
				a.update(func() { files.progress = pct })
			})
		}
		a.update(func() {
			files.busy = false
			files.installed = nil
			if err != nil {
				files.err = d6ErrText(err)
			}
		})
	}()
}
