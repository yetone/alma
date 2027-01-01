//go:build windows

package app

import (
	"testing"
	"unsafe"

	"github.com/egoist/mygo"
)

func TestQwNtAppBarDataLayoutAndDIP(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) == 8 && unsafe.Sizeof(qwNtAppBarData{}) != 48 {
		t.Fatalf("sizeof(qwNtAppBarData) = %d, want 48 on 64-bit Windows", unsafe.Sizeof(qwNtAppBarData{}))
	}
	if got := qwNtPxToDIP(984, 96); got != 984 {
		t.Fatalf("984px @ 96 DPI = %d, want 984", got)
	}
	if got := qwNtPxToDIP(984, 144); got != 656 {
		t.Fatalf("984px @ 144 DPI = %d, want 656", got)
	}
	if got := qwNtPxToDIP(96, 120); got != 77 {
		t.Fatalf("96px @ 120 DPI = %d, want 77", got)
	}
}

func TestQwNtWinTaskbarPosLive(t *testing.T) {
	tb, ok := qwNtWinTaskbarPos(mygo.Display{ScaleFactor: 1})
	if !ok {
		t.Skip("no taskbar reported by SHAppBarMessage(ABM_GETTASKBARPOS)")
	}
	if tb.rect.Width <= 0 || tb.rect.Height <= 0 {
		t.Fatalf("invalid taskbar rect: %+v", tb)
	}
	if tb.edge > qwNtEdgeBottom {
		t.Fatalf("unexpected taskbar edge %d", tb.edge)
	}
}
