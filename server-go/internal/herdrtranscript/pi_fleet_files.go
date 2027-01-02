package herdrtranscript

import (
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// v0.91.0 stores run metadata in a per-user temp directory. Follow only
// its per-call indices, never a scan of all sessions or a tool-supplied dir.
func piRunsDir() string {
	root := os.Getenv("PI_SUBAGENTS_TEMP_ROOT")
	if root == "" {
		scope := "uid-" + strconv.Itoa(os.Getuid())
		if os.Getuid() < 0 {
			name := os.Getenv("USERNAME")
			if name == "" {
				return ""
			}
			scope = "user-" + strings.Trim(piScopeChars.ReplaceAllString(name, "-"), "-")
		}
		root = filepath.Join(os.TempDir(), "pi-subagents-"+scope)
	}
	return filepath.Join(root, "async-subagent-runs")
}

var piScopeChars = re(`[^a-zA-Z0-9._-]+`)

func piRunStatus(parent, call, run string) any {
	root := piRunsDir()
	if parent == "" || root == "" {
		return nil
	}
	read := func(id string) any {
		if !piRunID(id) {
			return nil
		}
		v, ok := parseJSONString(readFileHead(filepath.Join(root, id, "status.json"), 256<<10))
		if !ok || !is(v, "runId", id) {
			return nil
		}
		owner := piField(v, "sessionId")
		if !piSamePath(owner, parent) && (owner == "" || !is(piSessionHeader(parent), "id", owner)) {
			return nil
		}
		if run == "" && !is(v, "toolCallId", call) {
			return nil
		}
		return v
	}
	if run != "" {
		return read(run)
	}
	key := strings.ReplaceAll(url.QueryEscape(call), "+", "%20")
	if key == "" || key == "." || key == ".." || len(key) > 255 {
		return nil
	}
	for _, index := range []string{".active-runs/tool-calls", ".terminal-runs/@tool-calls"} {
		entries, _ := os.ReadDir(filepath.Join(root, index, key))
		for _, entry := range entries {
			if v := read(strings.TrimSuffix(entry.Name(), ".json")); v != nil {
				return v
			}
		}
	}
	return nil
}

func piRunID(id string) bool {
	return id != "" && id != "." && id != ".." && len(id) <= 200 && !piScopeChars.MatchString(id)
}

func piSamePath(a, b string) bool {
	return filepath.IsAbs(a) && filepath.Clean(a) == filepath.Clean(b)
}

func piSessionHeader(path string) any {
	line, _, _ := strings.Cut(readFileHead(path, 8192), "\n")
	h, ok := parseJSONString(line)
	if !ok || !is(h, "type", "session") {
		return nil
	}
	return h
}

func piRegularFile(path string) bool {
	if !filepath.IsAbs(path) || filepath.Ext(path) != ".jsonl" {
		return false
	}
	st, err := os.Lstat(path)
	return err == nil && st.Mode().IsRegular()
}

func (it *Item) piSubagent(parent string) *Subagent {
	ch := it.piChild
	file := ch.file
	// Workflow tasks are independent single launches, each with run-0.
	// Their durable session directories outlive temporary status files.
	if file == "" || !piRegularFile(file) {
		root := strings.TrimSuffix(parent, ".jsonl")
		if piRunID(ch.childRun) && ch.childRun != "unavailable" && ch.childRun != ch.run {
			file = filepath.Join(root, ch.childRun, "run-0", "session.jsonl")
		} else if piRunID(ch.run) {
			file = filepath.Join(root, ch.run, "run-"+strconv.Itoa(ch.index), "session.jsonl")
		}
	}
	if !piRegularFile(file) || piSamePath(file, parent) || !piSamePath(piField(piSessionHeader(file), "parentSession"), parent) {
		return nil
	}
	return &Subagent{File: file, Finished: it.Tool.Done(), AgentType: piOr(get(it.Tool.Input(), "subagent_type")), Description: piOr(get(it.Tool.Input(), "description"))}
}
