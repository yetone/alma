//go:build js

package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sync"
	"syscall/js"

	"github.com/egoist/mygo/audio"

	"github.com/yetone/alma/desktop-native/internal/api"
)

var (
	vcWebMu    sync.Mutex
	vcWebBytes = map[string][]byte{}
)

// vcCanPlay reports true on Web/WASM: browsers decode .mp3, .m4a, .wav, .ogg,
// and .webm via Web Audio's AudioContext.decodeAudioData.
func vcCanPlay(string) bool { return true }

func vcLoad(a *App, ctx context.Context, v api.Voice) (*audio.Player, bool, error) {
	vcWebMu.Lock()
	b := vcWebBytes[v.URL]
	vcWebMu.Unlock()
	if len(b) == 0 {
		if a.client == nil {
			return nil, false, errors.New("voice: not connected")
		}
		var err error
		b, err = a.client.ArtFetchBytes(ctx, v.URL, vcFetchMax)
		if err != nil {
			return nil, false, err
		}
		if len(b) == 0 {
			return nil, false, errors.New("voice: empty audio")
		}
		vcWebMu.Lock()
		if len(vcWebBytes) >= 32 {
			clear(vcWebBytes)
		}
		vcWebBytes[v.URL] = b
		vcWebMu.Unlock()
	}
	if d, _, err := audio.NewDecoder(bytes.NewReader(b)); err == nil {
		return audio.NewPlayer(d), false, nil
	}
	s, err := vcDecodeWebAudio(ctx, b)
	if err != nil {
		vcWebMu.Lock()
		delete(vcWebBytes, v.URL)
		vcWebMu.Unlock()
		return nil, true, err
	}
	return s.NewPlayer(), false, nil
}

func vcDecodeWebAudio(ctx context.Context, b []byte) (*audio.Sound, error) {
	ctor := js.Global().Get("AudioContext")
	if !ctor.Truthy() {
		ctor = js.Global().Get("webkitAudioContext")
	}
	if !ctor.Truthy() {
		return nil, errors.New("voice: Web Audio unavailable")
	}
	ac := ctor.New()
	defer func() {
		if ac.Get("close").Truthy() {
			ac.Call("close")
		}
	}()

	u8 := js.Global().Get("Uint8Array").New(len(b))
	js.CopyBytesToJS(u8, b)

	type decodeResult struct {
		buf js.Value
		err error
	}
	ch := make(chan decodeResult, 1)
	var onResolve, onReject js.Func
	var releaseOnce sync.Once
	release := func() {
		releaseOnce.Do(func() {
			onResolve.Release()
			onReject.Release()
		})
	}
	onResolve = js.FuncOf(func(_ js.Value, args []js.Value) any {
		defer release()
		if len(args) == 0 || !args[0].Truthy() {
			ch <- decodeResult{err: errors.New("voice: empty decoded audio")}
			return nil
		}
		ch <- decodeResult{buf: args[0]}
		return nil
	})
	onReject = js.FuncOf(func(_ js.Value, args []js.Value) any {
		defer release()
		msg := "decodeAudioData failed"
		if len(args) > 0 && !args[0].IsUndefined() && !args[0].IsNull() {
			msg = js.Global().Get("String").Invoke(args[0]).String()
		}
		ch <- decodeResult{err: fmt.Errorf("voice: %s", msg)}
		return nil
	})

	ac.Call("decodeAudioData", u8.Get("buffer")).Call("then", onResolve, onReject)

	var audioBuf js.Value
	select {
	case res := <-ch:
		if res.err != nil {
			return nil, res.err
		}
		audioBuf = res.buf
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	sampleRate := int(audioBuf.Get("sampleRate").Int())
	channels := audioBuf.Get("numberOfChannels").Int()
	frames := audioBuf.Get("length").Int()
	if sampleRate <= 0 || channels <= 0 || frames <= 0 {
		return nil, errors.New("voice: invalid decoded audio")
	}

	uint8Ctor := js.Global().Get("Uint8Array")
	raw := make([]byte, frames*4)
	pcm := make([]float32, frames*channels)
	for c := 0; c < channels; c++ {
		f32 := audioBuf.Call("getChannelData", c)
		view := uint8Ctor.New(f32.Get("buffer"), f32.Get("byteOffset"), f32.Get("byteLength"))
		if n := js.CopyBytesToGo(raw, view); n != len(raw) {
			return nil, fmt.Errorf("voice: short audio channel copy (%d/%d)", n, len(raw))
		}
		for i := 0; i < frames; i++ {
			pcm[i*channels+c] = math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4 : i*4+4]))
		}
	}
	return audio.NewSound(sampleRate, channels, pcm), nil
}
