//go:build darwin

package herdr

import (
	"math"
	"time"
	"unsafe"
)

// 台前调度下，同一窗口在 CoreGraphics 里可能只有侧栏缩略图那么大。
// 只用与移动窗口相同的 AXPosition 和 AXSize 记录原位，任一读不到就跳过。
func slVDReadFrames(pid int32, ids map[uint32]bool) map[uint32]slCGRect {
	frames := make(map[uint32]slCGRect)
	slVDWithAXWindows(pid, func(id uint32, el, pos, size uintptr) {
		if !ids[id] {
			return
		}
		read := func(attr uintptr, kind uint32, dst unsafe.Pointer) bool {
			var value uintptr
			if slVD.axCopy(el, attr, &value) != 0 || value == 0 {
				return false
			}
			defer slVD.cfRelease(value)
			return slVD.axValueGet(value, kind, dst)
		}
		var p slCGPoint
		var s slCGSize
		if read(pos, slVDAXPoint, unsafe.Pointer(&p)) && read(size, slVDAXSize, unsafe.Pointer(&s)) && s.W > 0 && s.H > 0 {
			frames[id] = slCGRect{p.X, p.Y, s.W, s.H}
		}
	})
	return frames
}

// 自动选择前台窗口时，缩略图不参与竞争。保存、恢复、跨屏交接和用户
// 明确指定窗口时则保留其真实尺寸，避免丢失台前调度中暂时收起的应用。
func slVDFrontWindows() []slVDWindow {
	return slVDWindowFrames(slVDListedWindows(), true, slVDReadFrames)
}

func slVDWindows() []slVDWindow {
	return slVDWindowFrames(slVDListedWindows(), false, slVDReadFrames)
}

// 本机点击和手机 Dock 只需要查询目标应用，避免每次切换都访问整个桌面。
func slVDTargetWindows(pid int32, wid uint32) []slVDWindow {
	var target []slVDWindow
	for _, w := range slVDListedWindows() {
		if (pid == 0 || w.pid == pid) && (wid == 0 || w.id == wid) {
			target = append(target, w)
		}
	}
	return slVDWindowFrames(target, wid == 0, slVDReadFrames)
}

// 各应用独立应答。给整批读取一个共同的时限，避免某个无响应的应用
// 卡住远控连接。超时后返回的结果只写入带缓冲的通道，不再修改快照。
func slVDWindowFrames(listed []slVDWindow, visibleOnly bool, read func(int32, map[uint32]bool) map[uint32]slCGRect) []slVDWindow {
	ids := make(map[int32]map[uint32]bool)
	for _, w := range listed {
		if ids[w.pid] == nil {
			ids[w.pid] = make(map[uint32]bool)
		}
		ids[w.pid][w.id] = true
	}
	type result struct {
		pid    int32
		frames map[uint32]slCGRect
	}
	results := make(chan result, len(ids))
	for pid, wanted := range ids {
		go slVDRunForPID(pid, func() { results <- result{pid, read(pid, wanted)} })
	}
	byPID := make(map[int32]map[uint32]slCGRect)
	deadline := time.After(350 * time.Millisecond)
collect:
	for range ids {
		select {
		case r := <-results:
			byPID[r.pid] = r.frames
		case <-deadline:
			break collect
		}
	}
	var out []slVDWindow
	for _, w := range listed {
		f, ok := byPID[w.pid][w.id]
		if !ok {
			continue
		}
		// CoreGraphics 将窗口边缘取整，留出一两个点的误差。
		if visibleOnly && (math.Abs(w.bounds.W-f.W) > 2 || math.Abs(w.bounds.H-f.H) > 2) {
			continue
		}
		w.bounds = f
		out = append(out, w)
	}
	return out
}
