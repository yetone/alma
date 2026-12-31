package herdrtranscript

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/klauspost/compress/zstd"
)

const sampleDshJSONL = `{"type":"session","version":4,"id":"sess-1","createdAt":1700000000000,"cwd":"/tmp/demo"}
{"type":"model/selection","seq":1,"time":1700000000100,"data":{"provider":"magpie","model":"deepseek-v4-1-flash-1017","reasoningEffort":"high"}}
{"type":"user/message","seq":2,"time":1700000000200,"data":{"id":"u-sys","role":"user","source":{"kind":"runtime-context"},"content":[{"type":"text","text":"<system-reminder>cwd</system-reminder>"}]}}
{"type":"user/message","seq":3,"time":1700000000300,"data":{"id":"u-1","role":"user","source":{"kind":"user"},"content":[{"type":"text","text":"list files"}]}}
{"type":"assistant/message","seq":4,"time":1700000001000,"data":{"turn":1,"step":1,"message":{"id":"a-1","content":[{"type":"reasoning","text":"Need to list directory."},{"type":"tool-call","id":"call-1","name":"Bash","arguments":"{\"command\":\"ls\"}"}]}}}
{"type":"tool/result","seq":5,"time":1700000001100,"data":{"turn":1,"step":1,"message":{"role":"tool","toolCallId":"call-1","isError":false,"id":"tr-1","content":[{"type":"text","text":"main.go\n"}]}}}
{"type":"assistant/message","seq":6,"time":1700000002000,"data":{"turn":1,"step":2,"message":{"id":"a-2","content":[{"type":"text","text":"Found main.go."}]}}}
{"type":"compaction/end","seq":7,"time":1700000003000,"data":{}}
`

func TestParseDshPlainAndZstd(t *testing.T) {
	tr := &Transcript{Format: Dsh}
	items, err := tr.Parse([]byte(sampleDshJSONL), nil)
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	if len(items) != 5 {
		t.Fatalf("got %d items, want 5: %+v", len(items), items)
	}
	if items[0].Kind != "user" || items[0].Text != "list files" {
		t.Fatalf("item[0] = %+v, want user 'list files'", items[0])
	}
	if items[1].Kind != "thinking" || items[1].Text != "Need to list directory." {
		t.Fatalf("item[1] = %+v, want thinking", items[1])
	}
	if items[2].Kind != "tool" || items[2].Tool == nil || items[2].Tool.name() != "Bash" {
		t.Fatalf("item[2] = %+v, want Bash tool", items[2])
	}
	if items[2].Tool.vals["done"] != true || items[2].Tool.vals["result"] != "main.go\n" {
		t.Fatalf("tool result not attached: %+v", items[2].Tool.vals)
	}
	if items[3].Kind != "assistant" || items[3].Text != "Found main.go." {
		t.Fatalf("item[3] = %+v, want assistant", items[3])
	}
	if items[4].Kind != "notice" || items[4].Text != "Context compacted" {
		t.Fatalf("item[4] = %+v, want compaction notice", items[4])
	}

	s := readDshSettings([]byte(sampleDshJSONL))
	if s.Cwd == nil || *s.Cwd != "/tmp/demo" {
		t.Fatalf("cwd = %v, want /tmp/demo", s.Cwd)
	}
	if s.Model == nil || *s.Model != "deepseek-v4-1-flash-1017" {
		t.Fatalf("model = %v", s.Model)
	}
	if s.Provider == nil || *s.Provider != "magpie" {
		t.Fatalf("provider = %v", s.Provider)
	}
	if s.Effort == nil || *s.Effort != "high" {
		t.Fatalf("effort = %v", s.Effort)
	}

	enc, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatalf("zstd.NewWriter: %v", err)
	}
	compressed := enc.EncodeAll([]byte(sampleDshJSONL), nil)
	enc.Close()

	dir := t.TempDir()
	path := filepath.Join(dir, "session.v4.jsonl.zstd")
	if err := os.WriteFile(path, compressed, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	ztr := &Transcript{Path: path, Format: Dsh}
	page, err := ztr.ReadBefore(-1, 50)
	if err != nil {
		t.Fatalf("ReadBefore(zstd) error: %v", err)
	}
	if len(page.Items) != 5 {
		t.Fatalf("zstd ReadBefore got %d items, want 5", len(page.Items))
	}
}
