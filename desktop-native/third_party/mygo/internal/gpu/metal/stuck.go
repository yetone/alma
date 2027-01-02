//go:build darwin

package metal

import (
	"errors"
	"sync/atomic"
	"time"
)

// A GPU can take a frame and never finish it: a Haswell one on macOS 12 did,
// and waitUntilCompleted, which has no deadline, held the main thread for
// good. Alma took no click, and the update it was to restart into never went
// in (yetone/alma#1661). So the wait has an end, after which the renderer
// fails, and the window draws on the CPU until the GPU is done with that
// frame (ui's windowHost.render and retryLater).

// gpuPatience is how long the GPU has for a frame. A busy one, shared with a
// model that runs on it, takes its time; one that hangs never answers. The
// clock stops while the Mac sleeps.
var gpuPatience = 3 * time.Second

// stuck counts the command buffers the GPU has not finished in its time.
var stuck atomic.Int32

var errStuck = errors.New("metal: the GPU has not finished a frame")

const (
	statusScheduled = 3
	statusCompleted = 4
)

// await waits for the GPU with selector (waitUntilCompleted or
// waitUntilScheduled) and reports whether it got there in time.
func await(cb id, selector string) bool {
	there := statusCompleted
	if selector == "waitUntilScheduled" {
		there = statusScheduled
	}
	if int(send(cb, "status")) >= there {
		return true
	}
	patience := gpuPatience
	if stuck.Load() > 0 {
		patience /= 10 // it hangs already: another window's frame won't do better
	}
	// 0: waiting, 1: done, 2: given up.
	var state atomic.Int32
	done := make(chan struct{})
	send(cb, "retain")
	go func() {
		pool(func() {
			send(cb, selector)
			send(cb, "release")
		})
		if !state.CompareAndSwap(0, 1) {
			stuck.Add(-1)
		}
		close(done)
	}()
	late := time.NewTimer(patience)
	defer late.Stop()
	select {
	case <-done:
		return true
	case <-late.C:
	}
	stuck.Add(1)
	if !state.CompareAndSwap(0, 2) { // done meanwhile
		stuck.Add(-1)
	}
	return state.Load() == 1
}
