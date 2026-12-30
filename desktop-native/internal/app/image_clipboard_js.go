package app

import "syscall/js"

// Start the write in the click handler. WebKit can drop user activation
// if we wait for a large image to encode before calling clipboard.write.
// The ClipboardItem accepts a promise for the PNG instead.
func webWritePNG(encode func() []byte, done func(bool)) {
	g := js.Global()
	writePNGTo(g.Get("navigator"), g.Get("ClipboardItem"), encode, done)
}

func writePNGTo(nav, item js.Value, encode func() []byte, done func(bool)) {
	var success, failure js.Func
	finish := func(ok bool) {
		success.Release()
		failure.Release()
		go done(ok)
	}
	defer func() {
		if recover() != nil { // browser policy or a synchronous JS exception
			finish(false)
		}
	}()
	g := js.Global()
	cb := nav.Get("clipboard")
	if !cb.Truthy() || cb.Get("write").Type() != js.TypeFunction || item.Type() != js.TypeFunction {
		go done(false)
		return
	}

	var makeBlob js.Func
	makeBlob = js.FuncOf(func(js.Value, []js.Value) (result any) {
		defer makeBlob.Release()
		defer func() {
			if recover() != nil {
				result = g.Get("Promise").Call("reject", "PNG creation failed")
			}
		}()
		data := encode()
		if len(data) == 0 {
			return g.Get("Promise").Call("reject", "PNG encoding failed")
		}
		buf := g.Get("Uint8Array").New(len(data))
		js.CopyBytesToJS(buf, data)
		return g.Get("Blob").New([]any{buf}, map[string]any{"type": "image/png"})
	})
	blob := g.Get("Promise").Call("resolve").Call("then", makeBlob)
	// A refused write may never consume the data promise.
	blob.Call("catch", g.Get("Boolean"))
	entry := item.New(map[string]any{"image/png": blob})
	success = js.FuncOf(func(js.Value, []js.Value) any { finish(true); return nil })
	failure = js.FuncOf(func(js.Value, []js.Value) any { finish(false); return nil })
	cb.Call("write", []any{entry}).Call("then", success, failure)
}
