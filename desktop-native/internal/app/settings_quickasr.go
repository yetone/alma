package app

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// quickasr in Settings → Voice → Speech Input: a second on-device provider
// beside Whisper, with its own models and how soon text appears. Its models
// are in quickasr's own cache, shared with its command line, so the app's
// helper lists, downloads and deletes them, not the server.

func init() {
	settingsDefaults[qaChunkPath] = float64(qaChunkDefault)
}

var qaModels = []whisperModel{
	{"cohere-transcribe-2-nano", "Cohere Transcribe 2 Nano", "516 MB", "cohereNano", "Fastest, 14 languages"},
	{"qwen3-asr-0.6b", "Qwen3-ASR 0.6B", "1.2 GB", "qwenSmall", "More accurate in Chinese, 30 languages"},
	{"qwen3-asr-1.7b", "Qwen3-ASR 1.7B", "2.8 GB", "qwenLarge", "Best accuracy, needs a fast computer"},
	{"cohere-transcribe-2", "Cohere Transcribe 2", "2.3 GB", "cohereLarge", "High accuracy, 14 languages"},
}

// qaRecommended is the model to start with for a UI language, by quickasr's
// measured error rates (its README): Qwen3-ASR 0.6B for Chinese, and for the
// languages Cohere Transcribe does not know (Russian, Turkish); Nano, which
// is smaller and faster and hears Japanese and Korean better, for the rest.
func qaRecommended(tag string) string {
	lang, _, _ := strings.Cut(strings.ToLower(strings.ReplaceAll(strings.TrimSpace(tag), "_", "-")), "-")
	if lang == "zh" || lang == "yue" || lang != "" && !slices.Contains(qaCohereLangs, lang) {
		return "qwen3-asr-0.6b"
	}
	return "cohere-transcribe-2-nano"
}

// qaModelList is qaModels with the UI language's recommended model first.
func qaModelList() []whisperModel {
	id := qaRecommended(i18n.Tag())
	out := slices.Clone(qaModels)
	at := slices.IndexFunc(out, func(m whisperModel) bool { return m.id == id })
	m := out[at]
	return slices.Insert(slices.Delete(out, at, at+1), 0, m)
}

// qaModelID is id, or the recommended model when none is picked or this
// version does not know it.
func qaModelID(id string) string {
	if slices.ContainsFunc(qaModels, func(m whisperModel) bool { return m.id == id }) {
		return id
	}
	return qaRecommended(i18n.Tag())
}

// qaLangs are the languages model can be told to hear.
func qaLangs(model string) []string {
	if strings.HasPrefix(model, "cohere-") {
		return qaCohereLangs
	}
	out := make([]string, len(whisperLanguages))
	for i, o := range whisperLanguages {
		out[i] = o.value
	}
	return out
}

// qaFiles lists, downloads and deletes models, in a helper of its own so a
// download does not wait for a dictation. Tests replace qaNewFiles.
type qaFiles interface {
	Downloaded() ([]string, error)
	Download(model string, progress func(done, total float64)) error
	Delete(model string) error
}

var qaNewFiles = func(ctx context.Context) qaFiles { return &qaHelper{ctx: ctx} }

func (h *qaHelper) Downloaded() ([]string, error) {
	v, err := h.call(map[string]any{"type": "list"}, nil, 0)
	if err != nil {
		return nil, err
	}
	var all []struct {
		Name       string `json:"name"`
		Downloaded bool   `json:"downloaded"`
	}
	if err := json.Unmarshal(v, &all); err != nil {
		return nil, err
	}
	var out []string
	for _, m := range all {
		if m.Downloaded {
			out = append(out, m.Name)
		}
	}
	return out, nil
}

func (h *qaHelper) Download(model string, progress func(done, total float64)) error {
	_, err := h.call(map[string]any{"type": "download", "model": model}, func(r qaReply) {
		if r.Event == "progress" {
			progress(r.Done, r.Total)
		}
	}, 0)
	return err
}

func (h *qaHelper) Delete(model string) error {
	_, err := h.call(map[string]any{"type": "delete", "model": model}, nil, 0)
	return err
}

// qaState is the models' state. It is the app's, not the page's: a download
// goes on when Settings closes.
type qaState struct {
	files qaFiles
	page  whisperState // statuses and Test Recognition, as Whisper's
	err   string       // why there is no list
}

func (a *App) qaFilesNow() qaFiles {
	if a.qa.files == nil {
		a.qa.files = qaNewFiles(a.ctx)
	}
	return a.qa.files
}

// qaRefresh asks which models are here.
func (a *App) qaRefresh() {
	st := &a.qa
	files := a.qaFilesNow()
	go func() {
		have, err := files.Downloaded()
		a.update(func() {
			st.page.poll.done = true
			st.err = ""
			if err != nil {
				log.Printf("quickasr: list models: %v", err)
				st.err = err.Error()
				return
			}
			for _, m := range qaModels {
				ws := st.page.statuses[m.id]
				if !ws.downloading {
					ws.downloaded = slices.Contains(have, m.id)
					whisperPut(&st.page, m.id, ws)
				}
			}
		})
	}()
}

func (a *App) qaDownload(id string) {
	st := &a.qa.page
	whisperPut(st, id, whisperStatus{downloading: true})
	files := a.qaFilesNow()
	go func() {
		var rate qaRate
		err := files.Download(id, func(done, total float64) {
			speed := rate.add(done)
			a.update(func() {
				ws := st.statuses[id]
				if total > 0 {
					ws.progress = 100 * done / total
				}
				if ws.speed = speed; speed > 0 {
					ws.eta = (total - done) / speed
				}
				whisperPut(st, id, ws)
			})
		})
		a.update(func() {
			ws := whisperStatus{downloaded: err == nil}
			if err != nil {
				ws.err = err.Error()
			} else if cur := a.sw.str(qaModelPath); !st.statuses[qaModelID(cur)].downloaded {
				a.sw.set(qaModelPath, id) // the first model here is the one to use
			}
			whisperPut(st, id, ws)
		})
	}()
}

// qaRate is a download's speed, over its last few seconds.
type qaRate struct {
	at   []time.Time
	done []float64
}

func (r *qaRate) add(done float64) float64 {
	now := time.Now()
	r.at, r.done = append(r.at, now), append(r.done, done)
	for len(r.at) > 2 && now.Sub(r.at[0]) > 5*time.Second {
		r.at, r.done = r.at[1:], r.done[1:]
	}
	if secs := now.Sub(r.at[0]).Seconds(); secs > 0.5 {
		return max(0, done-r.done[0]) / secs
	}
	return 0
}

func (a *App) qaDelete(id string) {
	st := &a.qa.page
	files := a.qaFilesNow()
	if a.sp.qa != nil && !a.qaBusy() {
		a.sp.qa.Close() // it may have the file open, which Windows does not let go
	}
	go func() {
		err := files.Delete(id)
		a.update(func() {
			if err != nil {
				ws := st.statuses[id]
				ws.err = err.Error()
				whisperPut(st, id, ws)
				return
			}
			whisperPut(st, id, whisperStatus{})
			if qaModelID(a.sw.str(qaModelPath)) != id {
				return
			}
			for _, m := range qaModelList() {
				if st.statuses[m.id].downloaded {
					a.sw.set(qaModelPath, m.id)
					return
				}
			}
		})
	}()
}

// qaSections are the rows between the provider and the language, and the
// language's choices.
func (a *App) qaSections(c *ui.Context, p *theme.Palette, page *whisperState) []selOpt {
	s := &a.sw
	st := &a.qa
	if !page.qaListed {
		page.qaListed = true
		a.qaRefresh()
	}
	model := qaModelID(s.str(qaModelPath))
	down := a.qaDownloaded()
	s.localModelRow(c, p, down, model, qaModelPath)
	if st.err != "" {
		ui.Text(c, st.err).FontSize(textXs).LineHeight(lhXs).TextColor(p.Destructive).TextAlign(ui.Start)
	}
	a.qaChunkRow(c, p)
	if len(down) > 0 {
		a.speechInputTestRow(c, p, &st.page, speechProvider{id: qaProvider})
	}
	langs := qaLangs(model)
	var opts []selOpt
	for _, o := range whisperLanguages {
		if slices.Contains(langs, o.value) {
			opts = append(opts, o)
		}
	}
	return opts
}

func (a *App) qaDownloaded() []whisperModel {
	var down []whisperModel
	for _, m := range qaModelList() {
		if a.qa.page.statuses[m.id].downloaded {
			down = append(down, m)
		}
	}
	return down
}

// qaChunkRow is Latency vs performance: a slider of 1 to 4 seconds a step,
// whose far end does not write live at all.
func (a *App) qaChunkRow(c *ui.Context, p *theme.Palette) {
	s := &a.sw
	T := i18n.T
	chunk := qaChunk(s.get(qaChunkPath))
	pos := float64(chunk)
	shown := T("settings.quickasr.seconds", "{{n}} s", "n", chunk)
	if chunk == qaChunkOff {
		pos = qaChunkMax + 1
		shown = T("settings.quickasr.whenStopped", "When I stop")
	}
	a2Mark(c, p, "settings-whisper-latency", sRowOf(c.Key("latency"), p, sRowSpec{
		title: T("settings.quickasr.latency", "Latency vs performance"),
		desc:  T("settings.quickasr.latencyDesc", "How often text appears while you speak. Longer steps use less power and are more accurate; at the far end, text appears only when you stop."),
		reset: s.resetFor(qaChunkPath),
		control: func() {
			ui.Column(c).Width(140).Children(func() {
				if v, ok := g2Slider(c.Key("slider"), p, pos, 1, qaChunkMax+1, 1); ok {
					if v > qaChunkMax {
						v = qaChunkOff
					}
					s.set(qaChunkPath, v)
				}
			})
			ui.Text(c, shown).FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground).MinWidth(78).TextAlign(ui.End).NoWrap()
		}}))
}

// qaTest is Test Recognition with the model picked, in the dictation's
// helper so it stays loaded for the next one.
func (a *App) qaTest(done func(string, error)) {
	if a.qaBusy() {
		done("", errors.New(i18n.T("speech.stopRecording", "Click to stop recording")))
		return
	}
	if a.sp.qa == nil {
		a.sp.qa = qaNewEngine(a.ctx)
	}
	eng, model := a.sp.qa, qaModelID(a.sw.str(qaModelPath))
	go func() {
		text := ""
		err := eng.Load(model)
		if err == nil {
			text, err = eng.Transcribe(speechTestClip(), speechTestLang)
		}
		done(strings.TrimSpace(text), err)
	}()
}
