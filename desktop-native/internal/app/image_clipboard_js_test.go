package app

import (
	"syscall/js"
	"testing"
	"time"
)

// Use a private clipboard so tests never read or replace the user's.
func TestWebWritePNG(t *testing.T) {
	newFunc := js.Global().Get("Function")
	item := newFunc.New("data", "this.png = data['image/png']")
	for _, tc := range []struct {
		name, write string
		data        []byte
		want        bool
	}{
		{"accept", `return items[0].png.then(async blob => {
			const bytes = new Uint8Array(await blob.arrayBuffer())
			if (blob.type !== "image/png" || bytes.length !== 2 || bytes[1] !== 255) throw Error()
		})`, []byte{0, 255}, true},
		{"encode failure", "return items[0].png", nil, false},
		{"denied", "return Promise.reject(Error())", []byte{1}, false},
		{"blocked", "throw Error()", []byte{1}, false},
		{"unavailable", "", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cb := js.Undefined()
			if tc.write != "" {
				cb = js.ValueOf(map[string]any{"write": newFunc.New("items", tc.write)})
			}
			result := make(chan bool, 1)
			nav := js.ValueOf(map[string]any{"clipboard": cb})
			writePNGTo(nav, item, func() []byte { return tc.data }, func(ok bool) { result <- ok })
			select {
			case ok := <-result:
				if ok != tc.want {
					t.Fatalf("write result %v, want %v", ok, tc.want)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("write never completed")
			}
		})
	}
}
