package herdr

import "syscall/js"

// A background tab can keep receiving socket events while its UI is
// suspended. Drop them here so they cannot wait for the next visible frame.
func init() {
	clipboardVisible = func() bool {
		doc := js.Global().Get("document")
		return doc.Truthy() && !doc.Get("hidden").Bool() && doc.Call("hasFocus").Bool()
	}
}
