//go:build windows && (amd64 || arm64)

package audio

import (
	"math"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"testing"
	"time"
	"unsafe"
)

func TestPackAECDeviceIndexes(t *testing.T) {
	// MFPKEY_WMAAECMA_DEVICE_INDEXES packs the render (speaker) index in the
	// high 16 bits and the capture (microphone) index in the low 16 bits (#932).
	cases := []struct {
		mic, spk int
		want     uint32
	}{
		{0, 0, 0x00000000},
		{0, 1, 0x00010000},
		{1, 0, 0x00000001},
		{2, 5, 0x00050002},
		{-1, -1, 0xffffffff},
	}
	for _, tc := range cases {
		got := uint32(int32(packAECDeviceIndexes(tc.mic, tc.spk)))
		if got != tc.want {
			t.Fatalf("packAECDeviceIndexes(mic=%d, spk=%d) = %#08x, want %#08x", tc.mic, tc.spk, got, tc.want)
		}
	}

	// Verify CLSID_CWMAudioAEC's IPropertyStore accepts and preserves the packed VT_I4 value.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if failed(firstHR(procCoInitializeEx.Call(0, coinitMultithreaded))) {
		return
	}
	var dmo uintptr
	if hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidCWMAudioAEC)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIMediaObject)), uintptr(unsafe.Pointer(&dmo))); failed(hr) {
		return
	}
	defer release(dmo)
	var props uintptr
	if failed(comCall(dmo, 0, uintptr(unsafe.Pointer(&iidIPropertyStore)), uintptr(unsafe.Pointer(&props)))) {
		return
	}
	defer release(props)
	key := propertyKey{fmtid: mfpkeyWMAAECMA, pid: aecDeviceIndexesKey}
	setVal := propVariant{vt: vtI4, val: packAECDeviceIndexes(0, 1)}
	if hr := comCall(props, 6, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&setVal))); failed(hr) {
		t.Fatalf("IPropertyStore.SetValue(MFPKEY_WMAAECMA_DEVICE_INDEXES): %v", hresult("SetValue", hr))
	}
	var gotVal propVariant
	if hr := comCall(props, 5, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&gotVal))); failed(hr) {
		t.Fatalf("IPropertyStore.GetValue(MFPKEY_WMAAECMA_DEVICE_INDEXES): %v", hresult("GetValue", hr))
	}
	if gotVal.vt != vtI4 || uint32(int32(gotVal.val)) != 0x00010000 {
		t.Fatalf("GetValue = {vt:%d val:%#08x}, want {vt:%d val:0x00010000}", gotVal.vt, uint32(int32(gotVal.val)), vtI4)
	}
}

func firstHR(hr, _ uintptr, _ error) uintptr { return hr }

func TestEndpointHasActiveSession(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if hr, _, _ := procCoInitializeEx.Call(0, coinitMultithreaded); failed(hr) {
		t.Fatal(hresult("CoInitializeEx", hr))
	}
	var en, dev uintptr
	if hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)), 0, clsctxAll,
		uintptr(unsafe.Pointer(&iidIMMDeviceEnumerator)), uintptr(unsafe.Pointer(&en))); failed(hr) {
		t.Fatal(hresult("MMDeviceEnumerator", hr))
	}
	defer release(en)
	if hr := comCall(en, 4, eRender, eConsole, uintptr(unsafe.Pointer(&dev))); failed(hr) || dev == 0 {
		t.Skip("no default audio output endpoint on this machine")
	}
	defer release(dev)

	if _, ok := endpointHasActiveSession(dev); !ok {
		t.Fatal("endpointHasActiveSession failed to enumerate sessions")
	}

	// Start a silent shared-mode render stream and confirm the endpoint reports active.
	var c uintptr
	if hr := comCall(dev, 3, uintptr(unsafe.Pointer(&iidIAudioClient)), clsctxAll, 0, uintptr(unsafe.Pointer(&c))); failed(hr) {
		t.Skipf("Activate(IAudioClient): %v", hresult("Activate", hr))
	}
	defer release(c)
	var mix *waveFormatExtensible
	if hr := comCall(c, 8, uintptr(unsafe.Pointer(&mix))); failed(hr) || mix == nil {
		t.Fatal(hresult("GetMixFormat", hr))
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(mix)))
	if hr := comCall(c, 3, audclntShareModeShared, 0, 200*10000, 0, uintptr(unsafe.Pointer(mix)), 0); failed(hr) {
		t.Skipf("IAudioClient.Initialize: %v", hresult("Initialize", hr))
	}
	var rc uintptr
	if hr := comCall(c, 14, uintptr(unsafe.Pointer(&iidIAudioRenderClient)), uintptr(unsafe.Pointer(&rc))); failed(hr) {
		t.Fatal(hresult("GetService(render)", hr))
	}
	defer release(rc)
	var size uint32
	comCall(c, 4, uintptr(unsafe.Pointer(&size)))
	if size > 0 {
		var p uintptr
		if !failed(comCall(rc, 3, uintptr(size), uintptr(unsafe.Pointer(&p)))) {
			comCall(rc, 4, uintptr(size), audclntBufferFlagSilent)
		}
	}
	if hr := comCall(c, 10); failed(hr) {
		t.Fatal(hresult("IAudioClient.Start", hr))
	}
	defer comCall(c, 11)

	active, ok := endpointHasActiveSession(dev)
	if !ok || !active {
		t.Fatalf("endpointHasActiveSession while stream started = (%v, %v), want (true, true)", active, ok)
	}
}

func TestLinResampler(t *testing.T) {
	// 16 kHz in 160-sample chunks to 48 kHz: three times the samples, and
	// a sine stays a sine across the chunks.
	r := linResampler{step: 16000.0 / 48000}
	var out []float32
	for c := range 100 {
		in := make([]float32, 160)
		for i := range in {
			in[i] = float32(math.Sin(2 * math.Pi * 440 * float64(c*160+i) / 16000))
		}
		out = r.run(in, out)
	}
	if d := len(out) - 48000; d < -3 || d > 3 {
		t.Fatalf("%d samples out of 16000 in, want 48000", len(out))
	}
	for i := 3; i < len(out); i++ {
		want := math.Sin(2 * math.Pi * 440 * float64(i-3) / 48000)
		if math.Abs(float64(out[i])-want) > 0.01 {
			t.Fatalf("sample %d: %v, want %v", i, out[i], want)
		}
	}
}

// TestVoicePathsProbe opens each of Windows' voice paths on its own, and
// says what each gave. It runs only with MYGO_AEC_PROBE set.
func TestVoicePathsProbe(t *testing.T) {
	if os.Getenv("MYGO_AEC_PROBE") == "" {
		t.Skip("set MYGO_AEC_PROBE")
	}
	mic, spk, ok := consoleDeviceIndexes()
	t.Logf("default devices: input %d, output %d, ok %v", mic, spk, ok)
	stop, proc, err := openWasapiInput(48000, true, func([]float32) {})
	t.Logf("communications stream: processing %+v, err %v, effects err %v", proc, err, VoiceProcessingError())
	if err == nil {
		stop()
	}
	n := 0
	stop, proc, err = openVoiceDSP(48000, func(s []float32) { n += len(s) })
	if err == nil {
		time.Sleep(time.Second)
		stop()
	}
	t.Logf("Voice Capture DSP: processing %+v, err %v, %d samples in a second", proc, err, n)
}

// TestDuckTone is the other app for TestDuckingOptOut: a tone, played
// as an ordinary stream, for MYGO_DUCK_TONE seconds.
func TestDuckTone(t *testing.T) {
	secs, _ := strconv.Atoi(os.Getenv("MYGO_DUCK_TONE"))
	if secs == 0 {
		t.Skip("the tone TestDuckingOptOut plays")
	}
	amp := 0.3
	if os.Getenv("MYGO_DUCK_SILENT") != "" {
		amp = 0
	}
	tone := make([]float32, 48000*secs)
	for i := range tone {
		tone[i] = float32(amp * math.Sin(2*math.Pi*440*float64(i)/48000))
	}
	NewSound(48000, 1, tone).Play()
	time.Sleep(time.Duration(secs) * time.Second)
}

// TestDuckStream is a stream for TestDuckingOptOut to measure from
// another process: MYGO_DUCK_STREAM names its kind, and it plays
// silence for four seconds.
func TestDuckStream(t *testing.T) {
	kind := os.Getenv("MYGO_DUCK_STREAM")
	if kind == "" {
		t.Skip("a stream TestDuckingOptOut measures")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procCoInitializeEx.Call(0, coinitMultithreaded)
	var en, dev uintptr
	if hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)), 0, clsctxAll,
		uintptr(unsafe.Pointer(&iidIMMDeviceEnumerator)), uintptr(unsafe.Pointer(&en))); failed(hr) {
		t.Fatal(hresult("MMDeviceEnumerator", hr))
	}
	defer release(en)
	role := uintptr(eConsole)
	if kind == "commsrole" {
		role = 2
	}
	if hr := comCall(en, 4, eRender, role, uintptr(unsafe.Pointer(&dev))); failed(hr) {
		t.Fatal(hresult("GetDefaultAudioEndpoint", hr))
	}
	defer release(dev)
	var c uintptr
	if hr := comCall(dev, 3, uintptr(unsafe.Pointer(&iidIAudioClient)), clsctxAll, 0, uintptr(unsafe.Pointer(&c))); failed(hr) {
		t.Fatal(hresult("Activate(IAudioClient)", hr))
	}
	defer release(c)
	var mix *waveFormatExtensible
	if hr := comCall(c, 8, uintptr(unsafe.Pointer(&mix))); failed(hr) {
		t.Fatal(hresult("GetMixFormat", hr))
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(mix)))
	if kind == "comms" || kind == "optout" {
		if err := (&wasapiInput{client: c}).communications(); err != nil {
			t.Fatal(err)
		}
	}
	if hr := comCall(c, 3, audclntShareModeShared, 0, 200*10000, 0, uintptr(unsafe.Pointer(mix)), 0); failed(hr) {
		t.Fatal(hresult("Initialize", hr))
	}
	if kind == "optout" {
		if err := optOutOfDucking(c); err != nil {
			t.Fatal(err)
		}
	}
	var rc uintptr
	if hr := comCall(c, 14, uintptr(unsafe.Pointer(&iidIAudioRenderClient)), uintptr(unsafe.Pointer(&rc))); failed(hr) {
		t.Fatal(hresult("GetService(render)", hr))
	}
	defer release(rc)
	var size uint32
	comCall(c, 4, uintptr(unsafe.Pointer(&size)))
	feed := func() {
		var pad uint32
		comCall(c, 6, uintptr(unsafe.Pointer(&pad)))
		if n := size - pad; n > 0 {
			var p uintptr
			if !failed(comCall(rc, 3, uintptr(n), uintptr(unsafe.Pointer(&p)))) {
				comCall(rc, 4, uintptr(n), audclntBufferFlagSilent)
			}
		}
	}
	feed()
	comCall(c, 10)
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
		feed()
	}
	comCall(c, 11)
}

// TestDuckingOptOut measures whether Windows turns another app down
// while a stream opened as speech input opens it plays: another process
// plays a tone, and a loopback capture of the output measures it before
// and while each kind of stream runs on the default output (an output
// stands in for the input on machines without a microphone; the ducking
// rule is the same). It runs only with MYGO_AEC_PROBE set.
func TestDuckingOptOut(t *testing.T) {
	if os.Getenv("MYGO_AEC_PROBE") == "" {
		t.Skip("set MYGO_AEC_PROBE")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procCoInitializeEx.Call(0, coinitMultithreaded)
	tone := exec.Command(os.Args[0], "-test.run=^TestDuckTone$")
	tone.Env = append(os.Environ(), "MYGO_DUCK_TONE=40")
	if err := tone.Start(); err != nil {
		t.Fatal(err)
	}
	defer tone.Process.Kill()
	var en, dev uintptr
	if hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)), 0, clsctxAll,
		uintptr(unsafe.Pointer(&iidIMMDeviceEnumerator)), uintptr(unsafe.Pointer(&en))); failed(hr) {
		t.Fatal(hresult("MMDeviceEnumerator", hr))
	}
	defer release(en)
	const eCommunications = 2
	if hr := comCall(en, 4, eRender, eCommunications, uintptr(unsafe.Pointer(&dev))); failed(hr) {
		t.Fatal(hresult("GetDefaultAudioEndpoint(eRender, eCommunications)", hr))
	}
	defer release(dev)
	var console uintptr
	if hr := comCall(en, 4, eRender, eConsole, uintptr(unsafe.Pointer(&console))); failed(hr) {
		t.Fatal(hresult("GetDefaultAudioEndpoint(eRender, eConsole)", hr))
	}
	defer release(console)
	// The loopback capture.
	var lc, cap uintptr
	if hr := comCall(dev, 3, uintptr(unsafe.Pointer(&iidIAudioClient)), clsctxAll, 0, uintptr(unsafe.Pointer(&lc))); failed(hr) {
		t.Fatal(hresult("Activate(IAudioClient)", hr))
	}
	defer release(lc)
	var mix *waveFormatExtensible
	if hr := comCall(lc, 8, uintptr(unsafe.Pointer(&mix))); failed(hr) {
		t.Fatal(hresult("GetMixFormat", hr))
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(mix)))
	if mix.formatTag != waveFormatExtensibleTag || mix.subFormat != ksDataFormatSubtypeFloat {
		t.Skipf("mix format isn't float (tag %#x)", mix.formatTag)
	}
	const loopback = 0x00020000
	if hr := comCall(lc, 3, audclntShareModeShared, loopback, 200*10000, 0, uintptr(unsafe.Pointer(mix)), 0); failed(hr) {
		t.Fatal(hresult("Initialize(loopback)", hr))
	}
	if hr := comCall(lc, 14, uintptr(unsafe.Pointer(&iidIAudioCaptureClient)), uintptr(unsafe.Pointer(&cap))); failed(hr) {
		t.Fatal(hresult("GetService(capture)", hr))
	}
	defer release(cap)
	comCall(lc, 10)
	defer comCall(lc, 11)
	var feeding func()
	// level drains the loopback for d and returns its level in dBFS.
	level := func(d time.Duration) float64 {
		var e float64
		var n int
		for end := time.Now().Add(d); time.Now().Before(end); {
			time.Sleep(10 * time.Millisecond)
			if feeding != nil {
				feeding()
			}
			for {
				var p unsafe.Pointer
				var frames, flags uint32
				if hr := comCall(cap, 3, uintptr(unsafe.Pointer(&p)), uintptr(unsafe.Pointer(&frames)), uintptr(unsafe.Pointer(&flags)), 0, 0); failed(hr) || frames == 0 {
					if frames == 0 && !failed(hr) {
						comCall(cap, 4, 0)
					}
					break
				}
				if flags&audclntBufferFlagSilent == 0 {
					for _, v := range unsafe.Slice((*float32)(p), int(frames)*int(mix.channels)) {
						e += float64(v) * float64(v)
					}
				}
				n += int(frames) * int(mix.channels)
				comCall(cap, 4, uintptr(frames))
			}
		}
		return 10 * math.Log10(e/float64(max(n, 1))+1e-12)
	}
	// run plays a silent stream of the kind given while measuring.
	run := func(dev uintptr, start, comms, optOut bool) (before, during float64) {
		var c uintptr
		if hr := comCall(dev, 3, uintptr(unsafe.Pointer(&iidIAudioClient)), clsctxAll, 0, uintptr(unsafe.Pointer(&c))); failed(hr) {
			t.Fatal(hresult("Activate(IAudioClient)", hr))
		}
		defer release(c)
		if comms {
			if err := (&wasapiInput{client: c}).communications(); err != nil {
				t.Fatal(err)
			}
		}
		if hr := comCall(c, 3, audclntShareModeShared, 0, 200*10000, 0, uintptr(unsafe.Pointer(mix)), 0); failed(hr) {
			t.Fatal(hresult("Initialize", hr))
		}
		if optOut {
			if err := optOutOfDucking(c); err != nil {
				t.Fatal(err)
			}
		}
		var rc uintptr
		if hr := comCall(c, 14, uintptr(unsafe.Pointer(&iidIAudioRenderClient)), uintptr(unsafe.Pointer(&rc))); failed(hr) {
			t.Fatal(hresult("GetService(render)", hr))
		}
		defer release(rc)
		var size uint32
		comCall(c, 4, uintptr(unsafe.Pointer(&size)))
		// feed keeps the stream's buffer full of silence.
		feed := func() {
			var pad uint32
			comCall(c, 6, uintptr(unsafe.Pointer(&pad)))
			if n := size - pad; n > 0 {
				var p uintptr
				if !failed(comCall(rc, 3, uintptr(n), uintptr(unsafe.Pointer(&p)))) {
					comCall(rc, 4, uintptr(n), audclntBufferFlagSilent)
				}
			}
		}
		feed()
		feeding = feed
		defer func() { feeding = nil }()
		before = level(time.Second)
		if start {
			comCall(c, 10)
		}
		level(time.Second) // the duck ramps in
		during = level(time.Second)
		comCall(c, 11)
		level(1500 * time.Millisecond) // and out
		return before, during
	}
	level(2 * time.Second) // the tone starts
	// Each kind of stream again, opened by another process, as an app
	// beside ours would.
	for _, kind := range []string{"ordinary", "comms", "optout", "commsrole"} {
		b := level(time.Second)
		other := exec.Command(os.Args[0], "-test.run=^TestDuckStream$")
		other.Env = append(os.Environ(), "MYGO_DUCK_STREAM="+kind)
		if err := other.Start(); err != nil {
			t.Fatal(err)
		}
		level(2 * time.Second)
		d := level(time.Second)
		other.Wait()
		level(1500 * time.Millisecond)
		t.Logf("another process, %s stream: the other app %.1f dBFS before, %.1f dBFS during (%+.1f dB)", kind, b, d, d-b)
	}
	for _, k := range []struct {
		name                 string
		dev                  uintptr
		start, comms, optOut bool
	}{
		{"no stream", console, false, false, false},
		{"ordinary stream, console role", console, true, false, false},
		{"communications category, console role", console, true, true, false},
		{"communications category, console role, opted out", console, true, true, true},
		{"ordinary stream, communications role", dev, true, false, false},
	} {
		b, d := run(k.dev, k.start, k.comms, k.optOut)
		t.Logf("%s: the other app %.1f dBFS before, %.1f dBFS during (%+.1f dB)", k.name, b, d, d-b)
	}
}

// optOutOfDucking calls IAudioSessionControl2::SetDuckingPreference(TRUE)
// on the initialized stream's session, which TestDuckingOptOut measures.
func optOutOfDucking(client uintptr) error {
	var sc uintptr
	if hr := comCall(client, 14, uintptr(unsafe.Pointer(&iidIAudioSessionControl)), uintptr(unsafe.Pointer(&sc))); failed(hr) {
		return hresult("IAudioClient.GetService(IAudioSessionControl)", hr)
	}
	defer release(sc)
	var sc2 uintptr
	if hr := comCall(sc, 0, uintptr(unsafe.Pointer(&iidIAudioSessionControl2)), uintptr(unsafe.Pointer(&sc2))); failed(hr) {
		return hresult("IAudioSessionControl2", hr)
	}
	defer release(sc2)
	if hr := comCall(sc2, 16, 1); failed(hr) {
		return hresult("IAudioSessionControl2.SetDuckingPreference", hr)
	}
	return nil
}
