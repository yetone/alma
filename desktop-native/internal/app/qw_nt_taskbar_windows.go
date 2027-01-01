//go:build windows

package app

import (
	"math"
	"syscall"
	"unsafe"

	"github.com/egoist/mygo"
)

var (
	qwNtShell32         = syscall.NewLazyDLL("shell32.dll")
	qwNtUser32          = syscall.NewLazyDLL("user32.dll")
	qwNtSHAppBarMessage = qwNtShell32.NewProc("SHAppBarMessage")
	qwNtMonitorFromRect = qwNtUser32.NewProc("MonitorFromRect")
)

const qwNtABMGetTaskbarPos = 5

type qwNtWinRect struct{ Left, Top, Right, Bottom int32 }

type qwNtAppBarData struct {
	Size            uint32
	Hwnd            uintptr
	CallbackMessage uint32
	Edge            uint32
	Rect            qwNtWinRect
	LParam          uintptr
}

func init() {
	qwNtTaskbarPos = qwNtWinTaskbarPos
}

// qwNtWinTaskbarPos queries the Windows taskbar edge and bounding box in DIPs
// for d when the primary taskbar (Shell_TrayWnd) resides on that monitor.
func qwNtWinTaskbarPos(d mygo.Display) (qwNtTaskbar, bool) {
	abd := qwNtAppBarData{Size: uint32(unsafe.Sizeof(qwNtAppBarData{}))}
	if r, _, _ := qwNtSHAppBarMessage.Call(qwNtABMGetTaskbarPos, uintptr(unsafe.Pointer(&abd))); r == 0 {
		return qwNtTaskbar{}, false
	}
	if abd.Rect.Right <= abd.Rect.Left || abd.Rect.Bottom <= abd.Rect.Top {
		return qwNtTaskbar{}, false
	}
	if d.ID != 0 {
		const (
			monitorDefaultToNull    = 0
			monitorDefaultToNearest = 2
		)
		mon, _, _ := qwNtMonitorFromRect.Call(uintptr(unsafe.Pointer(&abd.Rect)), monitorDefaultToNull)
		if mon == 0 {
			// Taskbar slid past the monitor edge while auto-hidden.
			mon, _, _ = qwNtMonitorFromRect.Call(uintptr(unsafe.Pointer(&abd.Rect)), monitorDefaultToNearest)
		}
		if int64(mon) != d.ID {
			return qwNtTaskbar{}, false
		}
	}
	dpi := int(math.Round(d.ScaleFactor * 96))
	if dpi <= 0 {
		dpi = 96
	}
	return qwNtTaskbar{
		edge: abd.Edge,
		rect: mygo.Rectangle{
			X:      qwNtPxToDIP(abd.Rect.Left, dpi),
			Y:      qwNtPxToDIP(abd.Rect.Top, dpi),
			Width:  qwNtPxToDIP(abd.Rect.Right-abd.Rect.Left, dpi),
			Height: qwNtPxToDIP(abd.Rect.Bottom-abd.Rect.Top, dpi),
		},
	}, true
}

func qwNtPxToDIP(v int32, dpi int) int {
	return int(math.Round(float64(v) * 96 / float64(dpi)))
}
