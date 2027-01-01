package app

import (
	"strings"
	"sync"
)

// Line diff hot path: prefix/suffix trimming, then Myers O((N+M)D)
// shortest edit script on the middle, with bounded trace memory and a
// whole-file fallback for inputs too large or too different to align.

const (
	diffMaxProduct = 4_000_000 // old full-matrix cutoff, kept as the big-file fallback
	diffMaxD       = 512       // ponytail: bounded trace (~0.5 MB); raise if large rewrites need exact alignment
)

// hdcDiffCache keeps the last Herdr diff line lists, so a frame redraw
// of an unchanged Edit does not re-diff its files.
type hdcDiffSourceKey struct{ old, new string }

var hdcDiffs = struct {
	mu sync.Mutex
	c  *sourceLRU[hdcDiffSourceKey, []msgDiffLine]
}{c: newSourceLRU[hdcDiffSourceKey, []msgDiffLine](32, nil)}

// hdcDiffLines is msgLineDiff cached for herdr's diff view. The returned
// slice is shared and must not be mutated.
func hdcDiffLines(oldS, newS string) []msgDiffLine {
	k := hdcDiffSourceKey{oldS, newS}
	hdcDiffs.mu.Lock()
	if lines, ok := hdcDiffs.c.get(k); ok {
		hdcDiffs.mu.Unlock()
		return lines
	}
	hdcDiffs.mu.Unlock()
	lines := msgLineDiff(oldS, newS)
	hdcDiffs.mu.Lock()
	hdcDiffs.c.put(k, lines)
	hdcDiffs.mu.Unlock()
	return lines
}

// lineOffsets records where each line starts: off[0..n-1] are starts
// and off[n] is len(s), with the same lines strings.Split(s, "\n") gives
// for non-empty s. Offsets avoid allocating a []string header per line.
func lineOffsets(s string) []int32 {
	if s == "" {
		return nil
	}
	capHint := len(s)/24 + 4
	if capHint > 4096 {
		capHint = 4096
	}
	off := make([]int32, 1, capHint)
	for i := 0; ; {
		j := strings.IndexByte(s[i:], '\n')
		if j < 0 {
			break
		}
		i += j + 1
		off = append(off, int32(i))
	}
	return append(off, int32(len(s)))
}

// lineAt returns line i of s (0-based) from its offsets.
func lineAt(s string, off []int32, i int) string {
	if i+1 < len(off)-1 {
		return s[off[i] : off[i+1]-1]
	}
	return s[off[i]:off[len(off)-1]]
}

// lineView is a slice of lines of s starting at line lo.
type lineView struct {
	s   string
	off []int32
	lo  int
	n   int
}

func (v lineView) at(i int) string { return lineAt(v.s, v.off, v.lo+i) }

func lineDiff(a, b string) []msgDiffLine {
	if a == b {
		if a == "" {
			return nil
		}
		off := lineOffsets(a)
		n := len(off) - 1
		out := make([]msgDiffLine, n)
		for i := range n {
			out[i] = msgDiffLine{op: ' ', old: int32(i + 1), new: int32(i + 1), text: lineAt(a, off, i)}
		}
		return out
	}
	x := lineView{s: a, off: lineOffsets(a)}
	y := lineView{s: b, off: lineOffsets(b)}
	x.n, y.n = len(x.off)-1, len(y.off)-1
	n, m := x.n, y.n
	if n*m > diffMaxProduct {
		return diffAll(x, y)
	}
	p := 0
	for p < n && p < m && x.at(p) == y.at(p) {
		p++
	}
	s := 0
	for s < n-p && s < m-p && x.at(n-1-s) == y.at(m-1-s) {
		s++
	}
	nMid, mMid := n-p-s, m-p-s
	if nMid == 0 && mMid == 0 {
		out := make([]msgDiffLine, 0, n)
		for i := range n {
			out = append(out, msgDiffLine{op: ' ', old: int32(i + 1), new: int32(i + 1), text: x.at(i)})
		}
		return out
	}
	if nMid == 0 || mMid == 0 {
		out := make([]msgDiffLine, 0, p+nMid+mMid+s)
		for i := range p {
			out = append(out, msgDiffLine{op: ' ', old: int32(i + 1), new: int32(i + 1), text: x.at(i)})
		}
		for i := range nMid {
			out = append(out, msgDiffLine{op: '-', old: int32(p + i + 1), text: x.at(p + i)})
		}
		for j := range mMid {
			out = append(out, msgDiffLine{op: '+', new: int32(p + j + 1), text: y.at(p + j)})
		}
		for k := range s {
			oldI, newI := n-s+k, m-s+k
			out = append(out, msgDiffLine{op: ' ', old: int32(oldI + 1), new: int32(newI + 1), text: x.at(oldI)})
		}
		return out
	}
	xm := lineView{s: x.s, off: x.off, lo: p, n: nMid}
	ym := lineView{s: y.s, off: y.off, lo: p, n: mMid}
	trace, d, ok := myersTrace(xm, ym, diffMaxD)
	if !ok {
		return diffMiddleFallback(x, y, p, s)
	}
	ins := (d + mMid - nMid) / 2
	midLen := nMid + ins
	out := make([]msgDiffLine, p+midLen+s)
	for i := range p {
		out[i] = msgDiffLine{op: ' ', old: int32(i + 1), new: int32(i + 1), text: x.at(i)}
	}
	myersFill(out, p+midLen, xm, ym, trace, p, p)
	for k := range s {
		oldI, newI := n-s+k, m-s+k
		out[p+midLen+k] = msgDiffLine{op: ' ', old: int32(oldI + 1), new: int32(newI + 1), text: x.at(oldI)}
	}
	return out
}

func diffAll(x, y lineView) []msgDiffLine {
	out := make([]msgDiffLine, 0, x.n+y.n)
	for i := range x.n {
		out = append(out, msgDiffLine{op: '-', old: int32(i + 1), text: x.at(i)})
	}
	for j := range y.n {
		out = append(out, msgDiffLine{op: '+', new: int32(j + 1), text: y.at(j)})
	}
	return out
}

func diffMiddleFallback(x, y lineView, p, s int) []msgDiffLine {
	n, m := x.n, y.n
	nMid, mMid := n-p-s, m-p-s
	out := make([]msgDiffLine, 0, p+nMid+mMid+s)
	for i := range p {
		out = append(out, msgDiffLine{op: ' ', old: int32(i + 1), new: int32(i + 1), text: x.at(i)})
	}
	for i := range nMid {
		out = append(out, msgDiffLine{op: '-', old: int32(p + i + 1), text: x.at(p + i)})
	}
	for j := range mMid {
		out = append(out, msgDiffLine{op: '+', new: int32(p + j + 1), text: y.at(p + j)})
	}
	for k := range s {
		oldI, newI := n-s+k, m-s+k
		out = append(out, msgDiffLine{op: ' ', old: int32(oldI + 1), new: int32(newI + 1), text: x.at(oldI)})
	}
	return out
}

// myersTrace runs Myers' greedy forward pass up to maxD edits,
// returning the per-d V snapshots (cur[k+d] = furthest x on diagonal k).
func myersTrace(x, y lineView, maxD int) ([][]int32, int, bool) {
	n, m := x.n, y.n
	if maxD > n+m {
		maxD = n + m
	}
	trace := make([][]int32, 0, 8)
	var prev []int32
	for d := 0; d <= maxD; d++ {
		cur := make([]int32, 2*d+1)
		found := false
		for k := -d; k <= d; k += 2 {
			var vx int
			switch {
			case d == 0:
				vx = 0
			case k == -d:
				vx = int(prev[0])
			case k == d:
				vx = int(prev[len(prev)-1]) + 1
			case prev[k+d-2] < prev[k+d]:
				vx = int(prev[k+d])
			default:
				vx = int(prev[k+d-2]) + 1
			}
			vy := vx - k
			for vx < n && vy < m && x.at(vx) == y.at(vy) {
				vx++
				vy++
			}
			cur[k+d] = int32(vx)
			if vx >= n && vy >= m {
				found = true
			}
		}
		trace = append(trace, cur)
		if found {
			return trace, d, true
		}
		prev = cur
	}
	return nil, 0, false
}

// myersFill walks trace backwards and writes the middle's diff lines
// into out[..end] (end is exclusive), numbering from offOld/offNew.
func myersFill(out []msgDiffLine, end int, x, y lineView, trace [][]int32, offOld, offNew int) {
	cx, cy := x.n, y.n
	pos := end
	for d := len(trace) - 1; d >= 0; d-- {
		if d == 0 {
			for cx > 0 && cy > 0 {
				pos--
				out[pos] = msgDiffLine{op: ' ', old: int32(offOld + cx), new: int32(offNew + cy), text: x.at(cx - 1)}
				cx--
				cy--
			}
			break
		}
		prev := trace[d-1]
		k := cx - cy
		var prevK int
		if k == -d || (k != d && prev[k+d-2] < prev[k+d]) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}
		prevX := int(prev[prevK+d-1])
		prevY := prevX - prevK
		if prevK == k+1 { // insertion of y[prevY]
			sx, sy := prevX, prevY+1
			for cx > sx && cy > sy {
				pos--
				out[pos] = msgDiffLine{op: ' ', old: int32(offOld + cx), new: int32(offNew + cy), text: x.at(cx - 1)}
				cx--
				cy--
			}
			pos--
			out[pos] = msgDiffLine{op: '+', new: int32(offNew + prevY + 1), text: y.at(prevY)}
			cx, cy = prevX, prevY
		} else { // deletion of x[prevX]
			sx, sy := prevX+1, prevY
			for cx > sx && cy > sy {
				pos--
				out[pos] = msgDiffLine{op: ' ', old: int32(offOld + cx), new: int32(offNew + cy), text: x.at(cx - 1)}
				cx--
				cy--
			}
			pos--
			out[pos] = msgDiffLine{op: '-', old: int32(offOld + prevX + 1), text: x.at(prevX)}
			cx, cy = prevX, prevY
		}
	}
}
