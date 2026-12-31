package herdrtranscript

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"os"
	"strconv"
	"time"

	"github.com/klauspost/compress/zstd"
)

// zstdMagic is the 4-byte frame magic defined by RFC 8878.
var zstdMagic = []byte{0x28, 0xb5, 0x2f, 0xfd}

// maxDshDecodedBytes bounds decompression of a single dsh session log.
const maxDshDecodedBytes = 64 * mb

func dshTimestamp(e any) string {
	ms, ok := get(e, "time").(float64)
	if !ok || ms <= 0 || math.IsNaN(ms) || math.IsInf(ms, 0) {
		return ""
	}
	return time.UnixMilli(int64(ms)).UTC().Format("2006-01-02T15:04:05.000Z")
}

func dshSeqID(e any, fallback string) string {
	if fallback != "" {
		return fallback
	}
	if seq, ok := get(e, "seq").(float64); ok && seq >= 0 && seq == math.Trunc(seq) && seq <= 1<<53-1 {
		return "dsh:" + strconv.FormatInt(int64(seq), 10)
	}
	return ""
}

func dshTextBlocks(raw any) string {
	blocks := blocksOf(raw)
	if len(blocks) == 0 {
		return ""
	}
	var out []string
	for _, b := range blocks {
		if get(b, "type") == "text" {
			if s, ok := get(b, "text").(string); ok {
				out = append(out, s)
			}
		}
	}
	return join(out, "\n")
}

func dshToolInput(raw any) any {
	s, ok := raw.(string)
	if !ok {
		return raw
	}
	if trim(s) == "" {
		return obj()
	}
	var v any
	if err := json.Unmarshal([]byte(s), &v); err == nil && isObj(v) {
		return v
	}
	return obj("raw", s)
}

// decodeDshBytes decompresses zstd-framed dsh v4 logs and passes plain JSONL
// bytes through unchanged.
func decodeDshBytes(raw []byte) ([]byte, error) {
	if !bytes.HasPrefix(raw, zstdMagic) {
		return raw, nil
	}
	dec, err := zstd.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	defer dec.Close()
	out, err := io.ReadAll(io.LimitReader(dec, maxDshDecodedBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(out)) > maxDshDecodedBytes {
		return out[:maxDshDecodedBytes], nil
	}
	return out, nil
}

func readDshFile(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return decodeDshBytes(raw)
}

func (t *Transcript) readDshBefore(end int64, _ int) (*Page, error) {
	buf, err := readDshFile(t.Path)
	if err != nil {
		return nil, err
	}
	sz := int64(len(buf))
	if end < 0 || end > sz {
		end = sz
	}
	src := memSpan(buf[:end])
	items := t.parseDsh(src, nil)
	return &Page{Items: items, Start: 0, End: end}, nil
}

func (t *Transcript) dshAgentSettings() (*Settings, error) {
	buf, err := readDshFile(t.Path)
	if err != nil {
		return nil, err
	}
	s := readDshSettings(buf)
	if s.Cwd != nil {
		if b := gitBranchOf(*s.Cwd); b != "" {
			s.GitBranch = ptr(b)
		}
	}
	return s, nil
}

// readDshSettings reads the session cwd and the latest model/selection event.
func readDshSettings(buf []byte) *Settings {
	out := &Settings{}
	lines(buf, func(line []byte) {
		if !has(line, `"session"`) && !has(line, `"model/selection"`) {
			return
		}
		e, ok := parseJSON(line)
		if !ok {
			return
		}
		switch get(e, "type") {
		case "session":
			if cwd, ok := get(e, "cwd").(string); ok && trim(cwd) != "" {
				out.Cwd = ptr(cwd)
			}
		case "model/selection":
			d := get(e, "data")
			if !isObj(d) {
				return
			}
			if m, ok := get(d, "model").(string); ok && trim(m) != "" {
				out.Model = ptr(m)
			}
			if p, ok := get(d, "provider").(string); ok && trim(p) != "" {
				out.Provider = ptr(p)
			}
			if ef, ok := get(d, "reasoningEffort").(string); ok && trim(ef) != "" {
				out.Effort = ptr(ef)
			}
		}
	})
	return out
}

// parseDsh reads a DeepSeek Harness (dsh / dsh-tui) v4 JSONL session stream:
// user/message (filtered to source.kind == "user"), assistant/message (text,
// reasoning, and tool-call blocks), tool/result, and compaction/end notices.
func (t *Transcript) parseDsh(src *span, tools map[string]*Item) []*Item {
	p := t.newParser(tools)
	src.each(func(line []byte, _ int) {
		if len(bytes.TrimSpace(line)) == 0 {
			return
		}
		if !bytes.Contains(line, []byte(`"user/message"`)) &&
			!bytes.Contains(line, []byte(`"assistant/message"`)) &&
			!bytes.Contains(line, []byte(`"tool/result"`)) &&
			!bytes.Contains(line, []byte(`"compaction/end"`)) {
			return
		}
		e, ok := parseJSON(line)
		if !ok {
			return
		}
		ts := dshTimestamp(e)
		d := get(e, "data")
		switch get(e, "type") {
		case "user/message":
			if !isObj(d) {
				return
			}
			// Skip system-reminder injections (agent-instructions, runtime-context, skill-catalog, etc.).
			if srcObj := get(d, "source"); !isObj(srcObj) || get(srcObj, "kind") != "user" {
				return
			}
			text := dshTextBlocks(get(d, "content"))
			if trim(text) == "" {
				return
			}
			id := dshSeqID(e, nz(get(d, "id"), ""))
			for _, item := range userItems(id, ts, text, nil) {
				p.push(item)
			}
		case "assistant/message":
			if !isObj(d) {
				return
			}
			msg := get(d, "message")
			if !isObj(msg) {
				return
			}
			base := dshSeqID(e, nz(get(msg, "id"), ""))
			for i, b := range blocksOf(get(msg, "content")) {
				if !isObj(b) {
					continue
				}
				id := blockID(base, i)
				switch get(b, "type") {
				case "text":
					if text := trim(nz(get(b, "text"), "")); text != "" {
						p.push(&Item{ID: id, Kind: "assistant", Time: ts, Text: text})
					}
				case "reasoning":
					if text := trim(nz(get(b, "text"), "")); text != "" {
						p.push(&Item{ID: id, Kind: "thinking", Time: ts, Text: truncate(text, 8000)})
					}
				case "tool-call":
					callID := nz(get(b, "id"), "")
					name := nz(get(b, "name"), "")
					input := dshToolInput(get(b, "arguments"))
					item := &Item{ID: id, Kind: "tool", Time: ts, Tool: newTool(
						"id", callID, "name", name, "summary", summaryOrUndef(name, input),
						"input", trimInput(input), "done", false)}
					if callID != "" {
						p.local[callID] = item
					}
					p.push(item)
				}
			}
		case "tool/result":
			if !isObj(d) {
				return
			}
			msg := get(d, "message")
			if !isObj(msg) {
				return
			}
			item := p.call(nz(get(msg, "toolCallId"), ""))
			if item == nil || item.Tool == nil {
				return
			}
			text := dshTextBlocks(get(msg, "content"))
			setResult(item.Tool, text, nil, orFalsy(get(msg, "isError")))
		case "compaction/end":
			p.push(&Item{ID: dshSeqID(e, ""), Kind: "notice", Time: ts, Text: "Context compacted"})
		}
	})
	return p.done()
}
