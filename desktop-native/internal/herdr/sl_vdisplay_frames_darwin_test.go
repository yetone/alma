//go:build darwin

package herdr

import (
	"os"
	"slices"
	"testing"
	"time"
)

func TestSlVDStageManagerRestore(t *testing.T) {
	original := slCGRect{89, 31, 2286, 1409}
	thumb := slCGRect{2384, 559, 161, 161}
	largeThumb := slCGRect{2097, 623, 463, 288} // 超过了普通窗口的尺寸门槛
	panel := slCGRect{200, 150, 161, 161}
	listed := []slVDWindow{
		{pid: 1, id: 10, bounds: thumb},
		{pid: 2, id: 20, bounds: largeThumb},
		{pid: 1, id: 11, bounds: panel},
		{pid: 3, id: 30, bounds: largeThumb}, // 没有对应的辅助功能窗口
	}
	reader := func(first slCGRect) func(int32, map[uint32]bool) map[uint32]slCGRect {
		return func(pid int32, ids map[uint32]bool) map[uint32]slCGRect {
			switch pid {
			case 1:
				if !ids[10] || !ids[11] || len(ids) != 2 {
					t.Errorf("同一应用的窗口应合并查询，得到 %v", ids)
				}
				return map[uint32]slCGRect{10: first, 11: panel}
			case 2:
				return map[uint32]slCGRect{20: original}
			}
			return nil
		}
	}
	before := slVDWindowFrames(listed, false, reader(original))
	want := []slVDWindow{{pid: 1, id: 10, bounds: original}, {pid: 2, id: 20, bounds: original}, listed[2]}
	if !slices.Equal(before, want) {
		t.Fatalf("应按屏幕顺序记录真实窗口，得到 %v", before)
	}
	if front := slVDWindowFrames(listed, true, reader(original)); !slices.Equal(front, listed[2:3]) {
		t.Fatalf("自动选择应排除两张缩略图并保留同样大小的真实小窗口，得到 %v", front)
	}
	// 侧边栏重排，但真实窗口没有动，不应向应用发任何写操作。
	listed[0].bounds, listed[1].bounds = largeThumb, thumb
	if got := slVDRestoreFrames(before, slVDWindowFrames(listed, false, reader(original))); len(got) != 0 {
		t.Fatalf("仅缩略图变化却移动了窗口 %v", got)
	}
	// 即使缩略图没变，真正移到虚拟屏的窗口仍要复原。
	moved := slCGRect{-1786, 31, 1786, 1169}
	now := slVDWindowFrames(listed, false, reader(moved))
	got := slVDRestoreFrames(before, now)
	if len(got) != 1 || len(got[1]) != 1 || got[1][10] != original {
		t.Fatalf("应仅还原被移动的窗口到真实原位，得到 %v", got)
	}
	now[0].pid = 4
	if got := slVDRestoreFrames(before, now); len(got) != 0 {
		t.Fatalf("窗口编号被其他进程复用，不能还原 %v", got)
	}
}

func TestSlVDDisconnectDuringFrameRead(t *testing.T) {
	d := SlVirtualDisplayInfo{ID: 9, X: -393, Width: 393, Height: 852}
	showing := true
	f := &fakeFront{
		online:  func(time.Duration) bool { return true },
		bounds:  func(time.Duration) slCGRect { return slCGRect{-393, 0, 393, 852} },
		trusted: func(time.Duration) bool { return true },
		keep:    func() bool { return showing },
	}
	env := f.env()
	env.windows = func() []slVDWindow {
		showing = false
		return []slVDWindow{{pid: 4, id: 40, bounds: slCGRect{0, 0, 800, 600}}}
	}
	slVDBringFrontWith(d, env)
	if f.moves != 0 {
		t.Fatalf("断开后仍然移动了窗口 %v", f.moved)
	}
}

func TestSlVDWindowFramesTimeout(t *testing.T) {
	blocked := make(chan struct{})
	defer close(blocked)
	own := int32(os.Getpid())
	prev := SlVDOnMain
	t.Cleanup(func() { SlVDOnMain = prev })
	onMain := make(chan struct{})
	SlVDOnMain = func(f func()) { close(onMain); f() }
	wins := []slVDWindow{{pid: own + 1, id: 1}, {pid: own, id: 2, bounds: slCGRect{100, 50, 800, 600}}}
	got := slVDWindowFrames(wins, false, func(pid int32, _ map[uint32]bool) map[uint32]slCGRect {
		if pid != own {
			<-blocked
			return map[uint32]slCGRect{1: {0, 0, 1, 1}}
		}
		select {
		case <-onMain:
		default:
			t.Error("Alma 自身的窗口没有通过主线程读取")
		}
		return map[uint32]slCGRect{2: wins[1].bounds}
	})
	if !slices.Equal(got, wins[1:]) {
		t.Fatalf("无响应的应用不得影响其他应用或回退到缩略图，得到 %v", got)
	}
}

// 只读取当前 Mac 的窗口，不创建虚拟屏，不移动任何窗口。
func TestSlVDLiveWindowFrames(t *testing.T) {
	if os.Getenv("ALMA_VD_READ_FRAMES") != "1" {
		t.Skip("需要已授权辅助功能的 Mac")
	}
	if err := slLoadVD(); err != nil {
		t.Fatal(err)
	}
	if !slVD.axTrusted() {
		t.Fatal("缺少辅助功能权限")
	}
	listed := slVDListedWindows()
	start := time.Now()
	frames := slVDWindowFrames(listed, false, slVDReadFrames)
	if len(frames) == 0 {
		t.Fatal("未读到真实窗口")
	}
	different := 0
	for _, w := range frames {
		for _, cg := range listed {
			if w.id == cg.id && w.bounds != cg.bounds {
				different++
			}
		}
	}
	t.Logf("读到 %d 个真实窗口，其中 %d 个与屏幕显示位置或大小不同，用时 %v", len(frames), different, time.Since(start))
}
