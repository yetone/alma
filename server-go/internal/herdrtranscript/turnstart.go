package herdrtranscript

import (
	"bytes"
	"math"
	"os"
)

// turnStartMaxBytes caps how far back LatestTurnStart scans before the
// loaded tail page on multi-gigabyte transcripts.
const turnStartMaxBytes int64 = 64 * mb

// LatestTurnStart returns the timestamp of the most recent non-queued user
// item in the transcript, or "" if none is found. When page is non-nil and
// reaches the end of the transcript (not a historical `before=` slice), it
// checks page.Items first and only scans backwards before page.Start when the
// latest turn's user message has scrolled past the loaded page.
func (t *Transcript) LatestTurnStart(page *Page) (ts string, err error) {
	defer guard(&err)
	if page != nil {
		if ts := latestUserItemTime(page.Items); ts != "" {
			return ts, nil
		}
		if page.Start <= 0 {
			return "", nil
		}
		return t.scanTurnStartBefore(page.Start)
	}
	return t.scanTurnStartBefore(-1)
}

func latestUserItemTime(items []*Item) string {
	for i := len(items) - 1; i >= 0; i-- {
		if it := items[i]; it != nil && it.Kind == "user" && !it.Queued && it.Time != "" {
			return it.Time
		}
	}
	return ""
}

func (t *Transcript) agyCutAt() func(at int64, step float64) bool {
	b, err := t.agyScan()
	if err != nil {
		unsure()
		return nil
	}
	agyParseMu.Lock()
	ceiling, has := agyCeilings[t.Path]
	agyParseMu.Unlock()
	top := math.Inf(1)
	if has && ceiling.size == b.size {
		top = ceiling.step
	}
	if len(b.rewinds) == 0 && math.IsInf(top, 1) {
		return nil
	}
	return func(at int64, step float64) bool {
		if step >= top {
			return true
		}
		for _, r := range b.rewinds {
			if r.at > at && r.step <= step {
				return true
			}
		}
		return false
	}
}

func (t *Transcript) scanTurnStartBefore(end int64) (string, error) {
	f, err := os.Open(t.Path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sz, err := size(f)
	if err != nil {
		return "", err
	}
	if end < 0 || end > sz {
		end = sz
		if end, err = completeLinesEnd(f, end); err != nil {
			return "", err
		}
	}
	if end <= 0 {
		if t.format() == Agy {
			head, err := t.agyHead()
			if err != nil {
				return "", err
			}
			return latestUserItemTime(head), nil
		}
		return "", nil
	}

	isAgy := t.format() == Agy
	var cutAt func(int64, float64) bool
	var words *Transcript
	if isAgy {
		cutAt = t.agyCutAt()
	} else {
		w := *t.Words()
		w.Images = nil
		words = &w
	}

	floor := max(int64(0), end-turnStartMaxBytes)
	stretch := int64(64 * 1024)
	chunk := stretch
	over := false
	var buf []byte
	for end > 0 && end > floor {
		lo := max(int64(0), end-chunk)
		n := end - lo
		if int64(cap(buf)) < n {
			buf = make([]byte, n)
		}
		b := buf[:n]
		if _, err := readInto(f, b, lo); err != nil {
			return "", err
		}
		if over {
			i := bytes.LastIndexByte(b, '\n')
			over, end = i < 0, lo+int64(i+1)
			continue
		}
		first := 0
		if lo > 0 {
			i := bytes.IndexByte(b[:max(0, len(b)-1)], '\n')
			if i < 0 {
				if chunk *= 4; chunk > linesBackLine {
					over, chunk, end = true, stretch, lo
				}
				continue
			}
			first = i + 1
		}
		hi := len(b)
		if hi > 0 && b[hi-1] == '\n' {
			hi--
		}
		for hi >= first {
			from := max(first, bytes.LastIndexByte(b[:hi], '\n')+1)
			if from < hi {
				line := bytes.TrimSuffix(b[from:hi], []byte{'\r'})
				if ts := t.turnStartFromLine(line, lo+int64(from), isAgy, cutAt, words); ts != "" {
					return ts, nil
				}
			}
			hi = from - 1
		}
		end = lo + int64(first)
		if stretch < linesBackChunk {
			stretch = min(linesBackChunk, stretch*4)
		}
		chunk = stretch
	}

	if end == 0 && isAgy {
		head, err := t.agyHead()
		if err != nil {
			return "", err
		}
		return latestUserItemTime(head), nil
	}
	return "", nil
}

func (t *Transcript) turnStartFromLine(line []byte, at int64, isAgy bool, cutAt func(int64, float64) bool, words *Transcript) string {
	if isAgy {
		if !bytes.Contains(line, []byte(`"USER_INPUT"`)) {
			return ""
		}
		step := agyStepOf(line)
		if step < 0 || (cutAt != nil && cutAt(at, step)) {
			return ""
		}
		e, ok := parseJSON(line)
		if !ok || !isObj(e) || get(e, "type") != "USER_INPUT" {
			return ""
		}
		if agyTruncated(e) {
			if full := agyFullStep(t.Path, e); full != nil {
				e = full
			}
		}
		when := orStr(get(e, "created_at"))
		if when == "" {
			return ""
		}
		if AgyUserText(nz(get(e, "content"), "")) == "" {
			return ""
		}
		return when
	}
	if !words.MayHoldUser(line) {
		return ""
	}
	items, err := words.Parse(line, nil)
	if err != nil {
		return ""
	}
	return latestUserItemTime(items)
}
