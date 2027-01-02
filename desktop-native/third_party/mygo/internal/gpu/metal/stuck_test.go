//go:build darwin

package metal

import (
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/internal/scene"
)

// A frame the GPU never finishes does not hold the caller: the renderer
// fails in time, lets go without waiting, and no other is made until the
// GPU is done with that frame.
func TestStuckGPU(t *testing.T) {
	if _, err := DefaultDevice(); err != nil {
		t.Skipf("no Metal device: %v", err)
	}
	defer func(d time.Duration) { gpuPatience = d }(gpuPatience)
	gpuPatience = 300 * time.Millisecond
	r, err := newRenderer()
	if err != nil {
		t.Fatal(err)
	}
	var layer, event id
	pool(func() {
		if err = r.initGPU(); err != nil {
			return
		}
		layer = send(send(class("CALayer"), "alloc"), "init")
		event = send(r.device, "newSharedEvent")
		// The GPU waits for an event nobody signals.
		for i := range r.inflight {
			cb := send(r.queue, "commandBuffer")
			send(cb, "encodeWaitForEvent:value:", event, 1)
			send(cb, "commit")
			r.inflight[i] = send(cb, "retain")
		}
	})
	if err != nil || event == 0 {
		t.Skipf("no shared event: %v", err)
	}
	took := func(what string, most time.Duration, fn func()) {
		t.Helper()
		done := make(chan struct{})
		go func() { fn(); close(done) }()
		select {
		case <-done:
		case <-time.After(most):
			t.Fatalf("%s still waits after %v", what, most)
		}
	}
	s := &scene.Scene{Width: 8, Height: 8, Scale: 1}
	took("a frame", 2*time.Second, func() {
		pool(func() { _, _, err = r.prepare(s) })
	})
	if !errors.Is(err, errStuck) {
		t.Fatalf("the frame gave %v", err)
	}
	if _, err := New(layer); !errors.Is(err, errStuck) {
		t.Fatalf("a renderer was made on a GPU that hangs: %v", err)
	}
	took("letting go of the renderer", 2*time.Second, r.Release)
	// The GPU comes back.
	pool(func() { send(event, "setSignaledValue:", 1) })
	for end := time.Now().Add(10 * time.Second); stuck.Load() != 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d frames still count as stuck", stuck.Load())
		}
	}
	again, err := New(layer)
	if err != nil {
		t.Fatalf("no renderer once the GPU is back: %v", err)
	}
	again.Release()
}

// A frame in time is waited for as before.
func TestAwaitFinishes(t *testing.T) {
	r, err := newRenderer()
	if err != nil {
		t.Skipf("no Metal device: %v", err)
	}
	defer r.Release()
	for range 50 {
		pix, err := r.renderOffscreen(&scene.Scene{Width: 64, Height: 64, Scale: 1})
		if err != nil || len(pix) != 64*64*4 {
			t.Fatalf("%d bytes, %v", len(pix), err)
		}
	}
	if n := stuck.Load(); n != 0 {
		t.Fatalf("%d frames count as stuck", n)
	}
}
