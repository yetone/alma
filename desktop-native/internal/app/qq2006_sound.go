package app

// qq2006_sound: QQ 2006's eight sounds. The ones in the app are Alma's own:
// synthesized here after the pitch and the rhythm of the originals, which
// belong to Tencent and are not shipped. Someone who has the originals hears
// those instead (qq2006SoundFile).

import (
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo/audio"
)

const qq2006SampleRate = 24000

// qq2006SoundNames are the sounds: a message's pager beeps, the cough of a
// request, the knock of a friend coming online, a drawer, a key in the
// message box, a call ringing, the system's broadcast and the security
// center's ding-dong.
var qq2006SoundNames = []string{"msg", "cough", "knock", "folder", "input", "call", "global", "security"}

var (
	qq2006SoundMu    sync.Mutex
	qq2006SoundCache = map[string]*audio.Sound{}
	// qq2006SoundPlay can be replaced in tests to observe sound calls without audio hardware.
	qq2006SoundPlay = qq2006PlaySound
)

// qq2006Tape is a sound being put together: parts are laid over each other
// from their own start.
type qq2006Tape struct {
	pcm  []float64
	seed uint32
}

func (q *qq2006Tape) lay(from, dur float64, fn func(t float64) float64) {
	i0 := int(from * qq2006SampleRate)
	for i := range int(dur * qq2006SampleRate) {
		if i0+i >= len(q.pcm) {
			return
		}
		q.pcm[i0+i] += fn(float64(i) / qq2006SampleRate)
	}
}

func (q *qq2006Tape) noise() float64 {
	q.seed = q.seed*1664525 + 1013904223
	return float64(int32(q.seed)) / (1 << 31)
}

// qq2006Swell is an envelope: up over attack, down over release, 0 outside.
func qq2006Swell(t, dur, attack, release float64) float64 {
	if t < 0 || t >= dur {
		return 0
	}
	return min(1, t/attack, (dur-t)/release)
}

// qq2006BandPass is a band-pass filter at hz, q wide.
func qq2006BandPass(hz, q float64) func(x float64) float64 {
	w := 2 * math.Pi * hz / qq2006SampleRate
	al := math.Sin(w) / (2 * q)
	b, a0, a1, a2 := al, 1+al, -2*math.Cos(w), 1-al
	var x1, x2, y1, y2 float64
	return func(x float64) float64 {
		y := (b*x - b*x2 - a1*y1 - a2*y2) / a0
		x2, x1, y2, y1 = x1, x, y1, y
		return y
	}
}

func qq2006Sine(hz, t float64) float64 { return math.Sin(2 * math.Pi * hz * t) }

// qq2006Synthesize is the named sound as mono samples, nil for no such sound.
func qq2006Synthesize(name string) []float32 {
	var total, peak float64
	var parts func(q *qq2006Tape)
	switch name {
	case "msg": // six short pulses of one high note
		total, peak = 0.86, 0.20
		parts = func(q *qq2006Tape) {
			for k := range 6 {
				q.lay(0.070+0.135*float64(k), 0.062, func(t float64) float64 {
					return qq2006Swell(t, 0.062, 0.004, 0.018) * qq2006Sine(3814, t)
				})
			}
		}
	case "cough": // a throat cleared twice, a small catch between
		total, peak = 0.65, 0.5
		parts = func(q *qq2006Tape) {
			hem := func(from, dur, hz, loud float64) {
				open, mid, high := qq2006BandPass(560, 1.6), qq2006BandPass(1450, 4), qq2006BandPass(2150, 5)
				air, dull := qq2006BandPass(3300, 1.6), 0.0
				phase := 0.0
				q.lay(from, dur, func(t float64) float64 {
					phase += (150 + (hz-150)*math.Exp(-t*9)) / qq2006SampleRate
					voice := (2*(phase-math.Floor(phase)) - 1) * math.Exp(-t*9)
					breath := q.noise() * (1.1*math.Exp(-t*45) + 0.4*math.Exp(-t*9))
					x := voice + breath
					y := 1.9*open(x) + 0.9*mid(x) + 0.6*high(x) + 0.45*air(breath)
					dull += 0.62 * (y - dull)
					return loud * qq2006Swell(t, dur, 0.006, 0.05) * dull
				})
			}
			hem(0.025, 0.205, 350, 1)
			hem(0.240, 0.090, 445, 0.22)
			hem(0.380, 0.250, 330, 0.95)
		}
	case "knock": // three knuckles on a hollow door
		total, peak = 0.46, 0.5
		parts = func(q *qq2006Tape) {
			for k, from := range []float64{0.020, 0.215, 0.400} {
				tune := []float64{1, 0.97, 1.03}[k]
				q.lay(from, 0.060, func(t float64) float64 {
					wood := qq2006Sine(392*tune, t)*math.Exp(-t*70) + 0.7*qq2006Sine(668*tune, t)*math.Exp(-t*95) + 0.25*qq2006Sine(1490*tune, t)*math.Exp(-t*190)
					return qq2006Swell(t, 0.060, 0.0008, 0.012) * (wood + 0.5*q.noise()*math.Exp(-t*700))
				})
			}
		}
	case "folder": // a latch, then the drawer's slide
		total, peak = 0.56, 0.16
		parts = func(q *qq2006Tape) {
			click := func(from, loud float64) {
				q.lay(from, 0.016, func(t float64) float64 {
					return loud * math.Exp(-t*420) * (0.6*qq2006Sine(2600, t) + 0.4*qq2006Sine(7900, t) + 0.5*q.noise())
				})
			}
			click(0, 1)
			click(0.032, 0.5)
			q.lay(0.128, 0.064, func(t float64) float64 { return 0.3 * qq2006Swell(t, 0.064, 0.004, 0.02) * q.noise() })
			phase := 0.0
			q.lay(0.235, 0.310, func(t float64) float64 {
				hz := 1450 + 800*math.Sin(math.Pi/2*min(1, t/0.18))
				if t > 0.18 {
					hz = 2250 - 420*math.Pow((t-0.18)/0.13, 2)
				}
				phase += 2 * math.Pi * hz / qq2006SampleRate
				return qq2006Swell(t, 0.310, 0.05, 0.05) * (0.12*math.Sin(phase) + 0.42*math.Sin(2*phase) + 0.18*math.Sin(3*phase) + 0.06*math.Sin(4*phase))
			})
		}
	case "input": // one soft low note
		total, peak = 0.26, 0.2
		parts = func(q *qq2006Tape) {
			q.lay(0, 0.225, func(t float64) float64 {
				return qq2006Swell(t, 0.225, 0.110, 0.100) * (qq2006Sine(246, t) + 0.35*qq2006Sine(990, t))
			})
		}
	case "call": // a phone's warble, twice
		total, peak = 0.82, 0.3
		parts = func(q *qq2006Tape) {
			for _, r := range [][2]float64{{0, 0.420}, {0.460, 0.360}} {
				q.lay(r[0], r[1], func(t float64) float64 {
					trill := 0.55 - 0.45*math.Cos(2*math.Pi*37*t)
					return qq2006Swell(t, r[1], 0.006, 0.02) * trill * (qq2006Sine(460, t) + 0.6*qq2006Sine(920, t) + 0.06*qq2006Sine(1380, t))
				})
			}
		}
	case "global": // two notes together, trembling, then held
		total, peak = 0.83, 0.3
		parts = func(q *qq2006Tape) {
			q.lay(0, total, func(t float64) float64 {
				tremble := 1.0
				if t < 0.35 {
					tremble = 0.62 + 0.38*math.Cos(2*math.Pi*20*t)
				}
				return qq2006Swell(t, total, 0.006, 0.34) * tremble * (qq2006Sine(1283, t) + 0.8*qq2006Sine(1623, t) + 0.12*qq2006Sine(490, t))
			})
		}
	case "security": // ding, dong
		total, peak = 1.5, 0.22
		parts = func(q *qq2006Tape) {
			bell := func(from, hz, fall float64) {
				q.lay(from, total-from, func(t float64) float64 {
					return qq2006Swell(t, total-from, 0.004, 0.08) * math.Exp(-t*fall) *
						(qq2006Sine(hz, t) + 0.4*math.Exp(-t*4)*qq2006Sine(hz*2.01, t) + 0.2*math.Exp(-t*7)*qq2006Sine(hz*3.02, t) + 0.12*math.Exp(-t*10)*qq2006Sine(hz*4.03, t) + 0.08*math.Exp(-t*14)*qq2006Sine(hz*5.05, t))
				})
			}
			bell(0.030, 738, 5.5)
			bell(0.395, 621, 3.6)
		}
	default:
		return nil
	}
	q := &qq2006Tape{pcm: make([]float64, int(total*qq2006SampleRate)), seed: 2006}
	parts(q)
	top := 0.0
	for _, x := range q.pcm {
		top = max(top, math.Abs(x))
	}
	pcm := make([]float32, len(q.pcm))
	for i, x := range q.pcm {
		pcm[i] = float32(x / top * peak)
	}
	return pcm
}

// qq2006SoundDirs is where the original sounds may be: the user's own copies,
// then the ones the QQ 2006 skin of the herdr app brought.
func qq2006SoundDirs() []string {
	home, err := os.UserHomeDir()
	if err != nil || webBuild {
		return nil
	}
	return []string{
		filepath.Join(home, ".config", "alma", "qq2006"),
		filepath.Join(home, ".config", "herdr-app", "mods", "qq2006", "sounds"),
	}
}

// qq2006SoundFile is the named sound from a file in dirs, nil when there is
// none that can be played.
func qq2006SoundFile(dirs []string, name string) *audio.Sound {
	const most = 4 << 20
	for _, dir := range dirs {
		for _, ext := range []string{".wav", ".mp3"} {
			path := filepath.Join(dir, name+ext)
			if st, err := os.Stat(path); err != nil || !st.Mode().IsRegular() || st.Size() > most {
				continue
			}
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			if snd, err := audio.DecodeSound(data); err == nil && snd.Duration() > 0 && snd.Duration() < 10*time.Second {
				return snd
			}
		}
	}
	return nil
}

// qq2006PlaySound plays the named sound; the first time it is made or read,
// away from the UI thread.
func qq2006PlaySound(name string) {
	go func() {
		qq2006SoundMu.Lock()
		snd := qq2006SoundCache[name]
		if snd == nil {
			if snd = qq2006SoundFile(qq2006SoundDirs(), name); snd == nil {
				if pcm := qq2006Synthesize(name); pcm != nil {
					snd = audio.NewSound(qq2006SampleRate, 1, pcm)
				}
			}
			if snd != nil {
				qq2006SoundCache[name] = snd
			}
		}
		qq2006SoundMu.Unlock()
		if snd != nil {
			snd.Play()
		}
	}()
}

// qq2006State keeps lightweight per-App QQ 2006 UI state (busy/mute toggle,
// local window-nudge animation timestamps) outside the shared App struct.
type qq2006AppState struct {
	busy       bool
	nudgeUntil int64 // unix ms
	nudgeSeed  string
	buddies    map[qq2006BuddyKey]qq2006Buddy // qq2006_buddy.go

	tabs     []string          // the Alma chats with a tab (qq2006_tabs.go)
	hidden   map[string]bool   // agents' tabs closed
	tabFirst int               // the first tab shown, with more than fit
	dress    map[string]string // looks picked with QQ Show
	toolbar  bool              // the chat's modern header, under "…"
	friends  int               // the agents in the list, what a drawer counts against

	typing map[string]time.Time // Alma chats seen at work: zero while they are, else when they stopped (qq2006_events.go)
	heard  map[string]time.Time // routes whose last change was sounded, and when
	rang   time.Time            // the last sound of a change
}

var qq2006States = map[*App]*qq2006AppState{}

func (a *App) qq2006St() *qq2006AppState {
	s := qq2006States[a]
	if s == nil {
		s = &qq2006AppState{}
		qq2006States[a] = s
	}
	return s
}

// qq2006SoundsMuted reports whether QQ 2006 sound effects are silenced via
// the sidebar's speaker (or Busy) or the QQ 2006 settings switch.
func (a *App) qq2006SoundsMuted() bool {
	if a == nil {
		return false
	}
	if a.qq2006St().busy {
		return true
	}
	if a.settingAt("themeConfig.qq2006Sounds") == false {
		return true
	}
	return false
}

// qq2006Sfx plays a QQ 2006 sound when the QQ 2006 skin is
// active (and not muted, unless force is true for explicit preview auditions).
func (a *App) qq2006Sfx(name string, force bool) {
	if a == nil || (!force && a.qq2006SoundsMuted()) {
		return
	}
	if qq2006SoundPlay != nil {
		qq2006SoundPlay(name)
	}
}
