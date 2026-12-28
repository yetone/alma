//go:build windows && (amd64 || arm64)

package audio

import (
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

// Voice processing on Windows: a communications stream's effects, or the
// Voice Capture DSP (CLSID_CWMAudioAEC, a DirectX Media Object) in source
// mode, which records the default input itself and cancels what the
// default output plays (all of it, the app's sounds among it), and
// suppresses noise. It gives 16 kHz mono, converted to the rate asked for.

var (
	iidIAudioClient2         = guid{0x726778cd, 0xf60a, 0x4eda, [8]byte{0x82, 0xde, 0xe4, 0x76, 0x10, 0xcd, 0x78, 0xaa}}
	iidIAudioEffectsManager  = guid{0x4460b3ae, 0x4b44, 0x4527, [8]byte{0x86, 0x76, 0x75, 0x48, 0xa8, 0xac, 0xd2, 0x60}}
	audioEffectTypeAEC       = guid{0x6f64adbe, 0x8211, 0x11e2, [8]byte{0x8c, 0x70, 0x2c, 0x27, 0xd7, 0xf0, 0x01, 0xfa}}
	audioEffectTypeNS        = guid{0x6f64adbf, 0x8211, 0x11e2, [8]byte{0x8c, 0x70, 0x2c, 0x27, 0xd7, 0xf0, 0x01, 0xfa}}
	audioEffectTypeAGC       = guid{0x6f64adc0, 0x8211, 0x11e2, [8]byte{0x8c, 0x70, 0x2c, 0x27, 0xd7, 0xf0, 0x01, 0xfa}}
	clsidCWMAudioAEC         = guid{0x745057c7, 0xf353, 0x4f2d, [8]byte{0xa7, 0xee, 0x58, 0x43, 0x44, 0x77, 0x73, 0x0e}}
	iidIMediaObject          = guid{0xd8ad0f58, 0x5494, 0x4102, [8]byte{0x97, 0xc5, 0xec, 0x79, 0x8e, 0x59, 0xbc, 0xf4}}
	iidIMediaBuffer          = guid{0x59eff8b9, 0x938c, 0x4a26, [8]byte{0x82, 0xf2, 0x95, 0xcb, 0x84, 0xcd, 0xc8, 0x37}}
	iidIUnknown              = guid{0x00000000, 0x0000, 0x0000, [8]byte{0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIAudioSessionManager2 = guid{0x77aa99a0, 0x1bd6, 0x484f, [8]byte{0x8b, 0xc7, 0x2c, 0x65, 0x4c, 0x9a, 0x9b, 0x6f}}
	iidIAudioSessionControl  = guid{0xf4b1a599, 0x7266, 0x4319, [8]byte{0xa8, 0xca, 0xe7, 0x0a, 0xcb, 0x11, 0xe8, 0xcd}}
	iidIAudioSessionControl2 = guid{0xbfb7ff88, 0x7239, 0x4fc9, [8]byte{0x8f, 0xa2, 0x07, 0xc9, 0x50, 0xbe, 0x9c, 0x6d}}
	iidIPropertyStore        = guid{0x886d8eeb, 0x8cf2, 0x4446, [8]byte{0x8d, 0x02, 0xcd, 0xba, 0x1d, 0xbd, 0xcf, 0x99}}
	mfpkeyWMAAECMA           = guid{0x6f52c567, 0x0360, 0x4bd2, [8]byte{0x96, 0x17, 0xcc, 0xbf, 0x14, 0x21, 0xc9, 0x39}}
	mediatypeAudio           = guid{0x73647561, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mediasubtypePCM          = guid{0x00000001, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	formatWaveFormatEx       = guid{0x05589f81, 0xc356, 0x11ce, [8]byte{0xbf, 0x01, 0x00, 0xaa, 0x00, 0x55, 0x59, 0x5a}}
)

const (
	clsctxInprocServer       = 0x1
	audioCategoryCommunicate = 3 // AudioCategory_Communications
	audioEffectStateOn       = 1
	hrNoInterface            = 0x80004002
	hrInvalidArg             = 0x80070057
	vtI4                     = 3
	aecSystemModeKey         = 2 // MFPKEY_WMAAECMA_SYSTEM_MODE
	aecSingleChannel         = 0 // SINGLE_CHANNEL_AEC
	aecDeviceIndexesKey      = 4 // MFPKEY_WMAAECMA_DEVICE_INDEXES
	deviceStateActive        = 1
	audioSessionStateActive  = 1
	dmoIncomplete            = 0x01000000
	dspRate                  = 16000
	dspBufferBytes           = dspRate * 2 / 10 // 100 ms of 16-bit mono
	dspPoll                  = 10 * time.Millisecond
	audioClientPropsSize     = 16
)

type audioClientProperties struct {
	size     uint32
	offload  int32
	category uint32
	options  uint32
}

type audioEffect struct {
	id          guid
	canSetState int32
	state       uint32
}

// communications makes the stream a communications one, before it is
// initialized.
func (d *wasapiInput) communications() error {
	var c2 uintptr
	if hr := comCall(d.client, 0, uintptr(unsafe.Pointer(&iidIAudioClient2)), uintptr(unsafe.Pointer(&c2))); failed(hr) {
		return hresult("IAudioClient2", hr)
	}
	defer release(c2)
	p := audioClientProperties{size: audioClientPropsSize, category: audioCategoryCommunicate}
	if hr := comCall(c2, 16, uintptr(unsafe.Pointer(&p))); failed(hr) {
		return hresult("IAudioClient2.SetClientProperties", hr)
	}
	return nil
}

// effects reports the started stream's echo cancellation, noise
// suppression and gain control, turning on the ones it can that are off.
// Before Windows 11 22H2, which can't say, it reports none.
func (d *wasapiInput) effects() Processing {
	var m uintptr
	if hr := comCall(d.client, 14, uintptr(unsafe.Pointer(&iidIAudioEffectsManager)), uintptr(unsafe.Pointer(&m))); failed(hr) {
		noteVoiceErr(hresult("IAudioClient.GetService(IAudioEffectsManager)", hr))
		return Processing{}
	}
	defer release(m)
	var list *audioEffect
	var n uint32
	if hr := comCall(m, 5, uintptr(unsafe.Pointer(&list)), uintptr(unsafe.Pointer(&n))); failed(hr) {
		noteVoiceErr(hresult("IAudioEffectsManager.GetAudioEffects", hr))
		return Processing{}
	}
	var p Processing
	if list == nil {
		return p
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(list)))
	for _, e := range unsafe.Slice(list, n) {
		on := e.state == audioEffectStateOn
		if !on && e.canSetState != 0 {
			on = !failed(comCall(m, 6, uintptr(unsafe.Pointer(&e.id)), audioEffectStateOn))
		}
		switch e.id {
		case audioEffectTypeAEC:
			p.EchoCancellation = p.EchoCancellation || on
		case audioEffectTypeNS:
			p.NoiseSuppression = p.NoiseSuppression || on
		case audioEffectTypeAGC:
			p.AutoGainControl = p.AutoGainControl || on
		}
	}
	return p
}

// dmoMediaType is DMO_MEDIA_TYPE.
type dmoMediaType struct {
	majortype, subtype  guid
	fixedSize, temporal int32
	sampleSize          uint32
	formattype          guid
	unk                 uintptr
	formatSize          uint32
	format              *waveFormatEx
}

type waveFormatEx struct {
	formatTag      uint16
	channels       uint16
	samplesPerSec  uint32
	avgBytesPerSec uint32
	blockAlign     uint16
	bitsPerSample  uint16
	size           uint16
}

// dmoOutputBuffer is DMO_OUTPUT_DATA_BUFFER.
type dmoOutputBuffer struct {
	buffer     uintptr
	status     uint32
	timestamp  int64
	timelength int64
}

type propertyKey struct {
	fmtid guid
	pid   uint32
}

type propVariant struct {
	vt  uint16
	_   [3]uint16
	val int64
	_   int64
}

// A dspBuffer is an IMediaBuffer, made in Go, that the DSP writes into.
// The DSP calls it only within ProcessOutput, on the input's thread.
type dspBuffer struct {
	vtbl *[6]uintptr
	data []byte
	n    uint32
}

var (
	dspVtblOnce sync.Once
	dspVtbl     [6]uintptr
	dspBuffers  sync.Map // address -> *dspBuffer, which also keeps it alive
)

func dspBufferAt(this uintptr) *dspBuffer {
	if v, ok := dspBuffers.Load(this); ok {
		return v.(*dspBuffer)
	}
	return nil
}

func newDSPBuffer(size int) (*dspBuffer, uintptr) {
	dspVtblOnce.Do(func() {
		dspVtbl = [6]uintptr{
			syscall.NewCallback(func(this, riid, ppv uintptr) uintptr {
				id := *(*guid)(native(riid))
				if id != iidIMediaBuffer && id != iidIUnknown {
					*(*uintptr)(native(ppv)) = 0
					return hrNoInterface
				}
				*(*uintptr)(native(ppv)) = this
				return 0
			}),
			syscall.NewCallback(func(this uintptr) uintptr { return 2 }), // AddRef
			syscall.NewCallback(func(this uintptr) uintptr { return 1 }), // Release
			syscall.NewCallback(func(this, n uintptr) uintptr { // SetLength
				b := dspBufferAt(this)
				if b == nil || int(n) > len(b.data) {
					return hrInvalidArg
				}
				b.n = uint32(n)
				return 0
			}),
			syscall.NewCallback(func(this, pn uintptr) uintptr { // GetMaxLength
				b := dspBufferAt(this)
				if b == nil || pn == 0 {
					return hrInvalidArg
				}
				*(*uint32)(native(pn)) = uint32(len(b.data))
				return 0
			}),
			syscall.NewCallback(func(this, pp, pn uintptr) uintptr { // GetBufferAndLength
				b := dspBufferAt(this)
				if b == nil {
					return hrInvalidArg
				}
				if pp != 0 {
					*(*uintptr)(native(pp)) = uintptr(unsafe.Pointer(&b.data[0]))
				}
				if pn != 0 {
					*(*uint32)(native(pn)) = b.n
				}
				return 0
			}),
		}
	})
	b := &dspBuffer{vtbl: &dspVtbl, data: make([]byte, size)}
	addr := uintptr(unsafe.Pointer(b))
	dspBuffers.Store(addr, b)
	return b, addr
}

// consoleDeviceIndexes finds the default input and output's indexes
// among the active devices, the way the Voice Capture DSP counts them.
func consoleDeviceIndexes() (mic, spk int, ok bool) {
	var en uintptr
	if hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)), 0, clsctxAll,
		uintptr(unsafe.Pointer(&iidIMMDeviceEnumerator)), uintptr(unsafe.Pointer(&en))); failed(hr) {
		return 0, 0, false
	}
	defer release(en)
	index := func(flow uintptr) int {
		var def uintptr
		if failed(comCall(en, 4, flow, eConsole, uintptr(unsafe.Pointer(&def)))) {
			return -1
		}
		defer release(def)
		want := deviceID(def)
		var col uintptr
		if want == "" || failed(comCall(en, 3, flow, deviceStateActive, uintptr(unsafe.Pointer(&col)))) {
			return -1
		}
		defer release(col)
		var n uint32
		comCall(col, 3, uintptr(unsafe.Pointer(&n)))
		for i := range n {
			var dev uintptr
			if failed(comCall(col, 4, uintptr(i), uintptr(unsafe.Pointer(&dev)))) {
				continue
			}
			id := deviceID(dev)
			release(dev)
			if id == want {
				return int(i)
			}
		}
		return -1
	}
	mic, spk = index(eCapture), index(eRender)
	return mic, spk, mic >= 0 && spk >= 0
}

// deviceID is an IMMDevice's id.
func deviceID(dev uintptr) string {
	var p *uint16
	if failed(comCall(dev, 5, uintptr(unsafe.Pointer(&p)))) || p == nil {
		return ""
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	n := 0
	for *(*uint16)(unsafe.Add(unsafe.Pointer(p), n*2)) != 0 {
		n++
	}
	return syscall.UTF16ToString(unsafe.Slice(p, n))
}

// packAECDeviceIndexes packs the active capture (mic) and render (spk)
// endpoint indexes for MFPKEY_WMAAECMA_DEVICE_INDEXES: the high 16 bits
// are the rendering device and the low 16 bits are the capture device.
func packAECDeviceIndexes(mic, spk int) int64 {
	return int64(int32(uint32(uint16(spk))<<16 | uint32(uint16(mic))))
}

var errNoActiveRender = errors.New("audio: the default output has no active stream")

// endpointHasActiveSession reports whether dev has an audio session in
// AudioSessionStateActive. In source mode the Voice Capture DSP pulls from
// the rendering device and produces no output while nothing plays on it
// (for example an idle Bluetooth A2DP sink).
func endpointHasActiveSession(dev uintptr) (active, ok bool) {
	var mgr uintptr
	if failed(comCall(dev, 3, uintptr(unsafe.Pointer(&iidIAudioSessionManager2)), clsctxAll, 0, uintptr(unsafe.Pointer(&mgr)))) || mgr == 0 {
		return false, false
	}
	defer release(mgr)
	var enum uintptr
	if failed(comCall(mgr, 5, uintptr(unsafe.Pointer(&enum)))) || enum == 0 {
		return false, false
	}
	defer release(enum)
	var count int32
	if failed(comCall(enum, 3, uintptr(unsafe.Pointer(&count)))) {
		return false, false
	}
	for i := range count {
		var ctrl uintptr
		if failed(comCall(enum, 4, uintptr(i), uintptr(unsafe.Pointer(&ctrl)))) || ctrl == 0 {
			continue
		}
		var state uint32
		hr := comCall(ctrl, 3, uintptr(unsafe.Pointer(&state)))
		release(ctrl)
		if !failed(hr) && state == audioSessionStateActive {
			return true, true
		}
	}
	return false, true
}

func defaultRenderActive() (active, ok bool) {
	var en uintptr
	if hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)), 0, clsctxAll,
		uintptr(unsafe.Pointer(&iidIMMDeviceEnumerator)), uintptr(unsafe.Pointer(&en))); failed(hr) {
		return false, false
	}
	defer release(en)
	var def uintptr
	if failed(comCall(en, 4, eRender, eConsole, uintptr(unsafe.Pointer(&def)))) || def == 0 {
		return false, false
	}
	defer release(def)
	return endpointHasActiveSession(def)
}

// openVoiceDSP records through the Voice Capture DSP.
func openVoiceDSP(rate int, onFrames func([]float32)) (func(), Processing, error) {
	opened := make(chan error, 1)
	var stopping atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if hr, _, _ := procCoInitializeEx.Call(0, coinitMultithreaded); failed(hr) {
			opened <- hresult("CoInitializeEx", hr)
			return
		}
		if active, ok := defaultRenderActive(); ok && !active {
			opened <- errNoActiveRender
			return
		}
		var dmo uintptr
		if hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidCWMAudioAEC)), 0, clsctxInprocServer,
			uintptr(unsafe.Pointer(&iidIMediaObject)), uintptr(unsafe.Pointer(&dmo))); failed(hr) {
			opened <- hresult("CoCreateInstance(CWMAudioAEC)", hr)
			return
		}
		defer release(dmo)
		var props uintptr
		if hr := comCall(dmo, 0, uintptr(unsafe.Pointer(&iidIPropertyStore)), uintptr(unsafe.Pointer(&props))); failed(hr) {
			opened <- hresult("CWMAudioAEC IPropertyStore", hr)
			return
		}
		key := propertyKey{fmtid: mfpkeyWMAAECMA, pid: aecSystemModeKey}
		v := propVariant{vt: vtI4, val: aecSingleChannel}
		hr := comCall(props, 6, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&v)))
		if !failed(hr) {
			// The default devices, not the default communications ones,
			// so Windows doesn't take this for a call and turn other
			// apps down.
			if mic, spk, ok := consoleDeviceIndexes(); ok {
				key = propertyKey{fmtid: mfpkeyWMAAECMA, pid: aecDeviceIndexesKey}
				v = propVariant{vt: vtI4, val: packAECDeviceIndexes(mic, spk)}
				hr = comCall(props, 6, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&v)))
			}
		}
		release(props)
		if failed(hr) {
			opened <- hresult("CWMAudioAEC properties", hr)
			return
		}
		wf := waveFormatEx{formatTag: 1, channels: 1, samplesPerSec: dspRate, avgBytesPerSec: dspRate * 2, blockAlign: 2, bitsPerSample: 16}
		mt := dmoMediaType{majortype: mediatypeAudio, subtype: mediasubtypePCM, fixedSize: 1, sampleSize: 2,
			formattype: formatWaveFormatEx, formatSize: uint32(unsafe.Sizeof(wf)), format: &wf}
		if hr := comCall(dmo, 9, 0, uintptr(unsafe.Pointer(&mt)), 0); failed(hr) { // SetOutputType
			opened <- hresult("CWMAudioAEC.SetOutputType", hr)
			return
		}
		if hr := comCall(dmo, 18); failed(hr) { // AllocateStreamingResources
			opened <- hresult("CWMAudioAEC.AllocateStreamingResources", hr)
			return
		}
		defer comCall(dmo, 19) // FreeStreamingResources
		buf, addr := newDSPBuffer(dspBufferBytes)
		defer dspBuffers.Delete(addr)
		rs := linResampler{step: float64(dspRate) / float64(rate)}
		var in, out []float32
		// read drains what the DSP has; the first error ends the input.
		read := func() error {
			for {
				buf.n = 0
				ob := dmoOutputBuffer{buffer: addr}
				var status uint32
				hr := comCall(dmo, 22, 0, 1, uintptr(unsafe.Pointer(&ob)), uintptr(unsafe.Pointer(&status))) // ProcessOutput
				runtime.KeepAlive(buf)
				if failed(hr) {
					return hresult("CWMAudioAEC.ProcessOutput", hr)
				}
				if k := int(buf.n) / 2; k > 0 {
					in = in[:0]
					for i := range k {
						in = append(in, float32(int16(uint16(buf.data[2*i])|uint16(buf.data[2*i+1])<<8))/32768)
					}
					if rate == dspRate {
						out = append(out[:0], in...)
					} else {
						out = rs.run(in, out[:0])
					}
					if len(out) > 0 {
						onFrames(out)
					}
				}
				if ob.status&dmoIncomplete == 0 {
					return nil
				}
			}
		}
		if err := read(); err != nil {
			opened <- err
			return
		}
		opened <- nil
		for !stopping.Load() {
			time.Sleep(dspPoll)
			if read() != nil {
				return
			}
		}
	}()
	if err := <-opened; err != nil {
		<-done
		return nil, Processing{}, err
	}
	return func() {
		stopping.Store(true)
		<-done
	}, Processing{EchoCancellation: true, NoiseSuppression: true}, nil
}

// A linResampler converts a stream's rate by linear interpolation, as
// fits speech coming at 16 kHz, with nothing above 8 kHz to alias.
type linResampler struct {
	step float64 // input samples per output sample
	pos  float64 // where the next output is, 0 being prev
	prev float32 // the last input sample
}

func (r *linResampler) run(in, out []float32) []float32 {
	if len(in) == 0 {
		return out
	}
	for {
		i := int(r.pos)
		if i >= len(in) {
			break
		}
		a := r.prev
		if i > 0 {
			a = in[i-1]
		}
		out = append(out, a+(in[i]-a)*float32(r.pos-float64(i)))
		r.pos += r.step
	}
	r.pos -= float64(len(in))
	r.prev = in[len(in)-1]
	return out
}
