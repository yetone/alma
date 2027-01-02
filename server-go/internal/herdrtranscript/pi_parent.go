package herdrtranscript

import (
	"bytes"
	"io"
	"os"
	"sync"
)

// The activity view asks once per child, often for the same large parent.
// Cache only offsets. Status files and child headers are read afresh.
const (
	piParentLimit = 32
	piRowLimit    = 4096
)

type piRow struct{ at, size int64 }

type piParent struct {
	sync.Mutex
	info    os.FileInfo
	end     int64 // last newline
	tail    []byte
	rows    []piRow
	evicted int64 // prefix to search on a miss
}

var piParents = struct {
	sync.Mutex
	files map[string]*piParent
	order []string
}{files: make(map[string]*piParent)}

func piParentFor(path string) *piParent {
	piParents.Lock()
	defer piParents.Unlock()
	if entry := piParents.files[path]; entry != nil {
		for i, name := range piParents.order {
			if name == path {
				copy(piParents.order[i:], piParents.order[i+1:])
				piParents.order[len(piParents.order)-1] = path
				break
			}
		}
		return entry
	}
	if len(piParents.order) == piParentLimit {
		delete(piParents.files, piParents.order[0])
		piParents.order = piParents.order[1:]
	}
	entry := &piParent{}
	piParents.files[path] = entry
	piParents.order = append(piParents.order, path)
	return entry
}

func piAgentLine(line []byte) bool {
	return bytes.Contains(line, []byte(`"subagent`)) || bytes.Contains(line, []byte(`"codemode"`)) ||
		bytes.Contains(line, []byte(`"Agent"`)) || bytes.Contains(line, []byte(`"Task"`)) || bytes.Contains(line, []byte(`"agentId"`))
}

// Scan only complete lines, using the same pooled buffer as other JSONL
// readers. The unfinished suffix is not retained between reads.
func piScan(f *os.File, from, end int64, visit func([]byte, int64)) (int64, error) {
	scan := lineScan[struct{}]{offset: from}
	buf := scanBuffers.Get().(*[lineChunk]byte)
	defer scanBuffers.Put(buf)
	for scan.offset < end {
		chunk, err := readInto(f, buf[:min(lineChunk, end-scan.offset)], scan.offset)
		if err != nil {
			return 0, err
		}
		if len(chunk) == 0 {
			return 0, io.ErrUnexpectedEOF
		}
		scan.fold(chunk, func(_ struct{}, line []byte, at int64) {
			if at == 0 || piAgentLine(line) {
				visit(line, at)
			}
		})
	}
	return scan.offset - int64(len(scan.rest)), nil
}

func (idx *piParent) update(f *os.File) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if prev := idx.info; prev != nil {
		tail, err := readAt(f, idx.end-int64(len(idx.tail)), int64(len(idx.tail)))
		if err != nil {
			return err
		}
		if !os.SameFile(info, prev) || info.Size() < prev.Size() || !bytes.Equal(tail, idx.tail) ||
			info.Size() == prev.Size() && !info.ModTime().Equal(prev.ModTime()) {
			idx.end, idx.evicted, idx.rows = 0, 0, nil
		} else if info.Size() == prev.Size() {
			return nil
		}
	}
	end, err := piScan(f, idx.end, info.Size(), func(line []byte, at int64) {
		if len(idx.rows) == piRowLimit {
			// Preserve the header. Older calls are still available by
			// streaming the evicted prefix on a miss.
			idx.evicted = idx.rows[piRowLimit/2+1].at
			copy(idx.rows[1:], idx.rows[piRowLimit/2+1:])
			idx.rows = idx.rows[:piRowLimit/2]
		}
		idx.rows = append(idx.rows, piRow{at, int64(len(line))})
	})
	if err == nil {
		n := min(end, 256)
		idx.tail, err = readAt(f, end-n, n)
	}
	if err != nil {
		idx.info, idx.end, idx.evicted, idx.rows = nil, 0, 0, nil
		return err
	}
	idx.info, idx.end = info, end
	return nil
}

// piParentRows selects the requested launch and its possible completions.
// An empty call asks for fleet events before a page, never later rows.
func piParentRows(path string, before int64, call string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	idx := piParentFor(path)
	idx.Lock()
	defer idx.Unlock()
	if err := idx.update(f); err != nil {
		return nil, err
	}
	limit := idx.info.Size()
	if before >= 0 {
		limit = min(limit, before)
	}
	key := []byte(jsQuote(call))
	var out, scratch []byte
	found := false
	keep := func(line []byte, at int64) {
		if call != "" && bytes.Contains(line, key) && bytes.Contains(line, []byte(`"toolCall"`)) {
			found = true
		}
		if at == 0 || call == "" || bytes.Contains(line, key) || bytes.Contains(line, []byte(`"subagent-notify"`)) || bytes.Contains(line, []byte(`"subagents:record"`)) {
			out = append(out, line...)
			out = append(out, '\n')
		}
	}
	for _, row := range idx.rows {
		if row.at+row.size > limit {
			break
		}
		line, err := readInto(f, sized(&scratch, row.size), row.at)
		if err != nil {
			return nil, err
		}
		keep(line, row.at)
	}
	if !found && idx.evicted > 0 {
		recent := out
		out = nil
		if _, err := piScan(f, 0, min(limit, idx.evicted), keep); err != nil {
			return nil, err
		}
		// The cached window and the prefix both include the session header.
		_, recent, _ = bytes.Cut(recent, []byte{'\n'})
		out = append(out, recent...)
	}
	// FindPiSubagent historically accepts a valid final object without
	// a newline. Let the JSON parser reject partial objects as before.
	if before < 0 && idx.end < limit {
		last, err := readAt(f, idx.end, limit-idx.end)
		if err != nil {
			return nil, err
		}
		keep(last, idx.end)
	}
	return out, nil
}
