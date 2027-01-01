//go:build windows && (amd64 || arm64)

package windows

import (
	"bytes"
	"image"
	"image/png"
	"runtime"
	"testing"
	"unsafe"
)

func TestWindowIconResolution(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hwnd := createWindow(0, "STATIC", "icon", wsPopup, 0, 0, 100, 100, 0)
	if hwnd == 0 {
		t.Skip("no window")
	}
	w := &window{b: &Backend{}, hwnd: hwnd}
	defer w.freeIcons()
	defer procDestroyWindow.Call(hwnd)
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, 512, 512))); err != nil {
		t.Fatal(err)
	}
	if err := w.SetIcon(data.Bytes()); err != nil {
		t.Fatal(err)
	}
	width := func(kind uintptr) int32 {
		const wmGetIcon = 0x7f
		h, _, _ := procSendMessageW.Call(hwnd, wmGetIcon, kind, 0)
		var info struct {
			icon, x, y  uint32
			mask, color uintptr
		}
		if ok, _, _ := user32.NewProc("GetIconInfo").Call(h, uintptr(unsafe.Pointer(&info))); ok == 0 {
			t.Fatal("GetIconInfo")
		}
		defer procDeleteObject.Call(info.mask)
		defer procDeleteObject.Call(info.color)
		var ds dibSection
		if ok, _, _ := procGetObjectW.Call(info.color, unsafe.Sizeof(ds), uintptr(unsafe.Pointer(&ds))); ok == 0 {
			t.Fatal("GetObjectW")
		}
		return ds.bmWidth
	}
	small, big := width(0), width(1)
	if small <= 0 || small >= big || big != 512 {
		t.Errorf("small=%d big=%d", small, big)
	}
}
