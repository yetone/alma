package acptelemetry

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type wave21Vectors struct {
	Sentinels map[string]string `json:"sentinels"`
	V01       struct {
		TurnID        string           `json:"turnId"`
		ThreadID      string           `json:"threadId"`
		SessionID     string           `json:"sessionId"`
		Source        string           `json:"source"`
		Timestamps    map[string]int64 `json:"timestamps"`
		SessionPrepMs int64            `json:"sessionPrepMs"`
		Expected      struct {
			QueuedMs            int64  `json:"queuedMs"`
			PrepareMs           int64  `json:"prepareMs"`
			SessionPrepMs       int64  `json:"sessionPrepMs"`
			FirstEventMs        int64  `json:"firstEventMs"`
			FirstTextMs         int64  `json:"firstTextMs"`
			FirstVisibleMs      int64  `json:"firstVisibleMs"`
			ToolExecMs          *int64 `json:"toolExecMs"`
			ToolCount           int    `json:"toolCount"`
			PermissionWaitMs    *int64 `json:"permissionWaitMs"`
			TotalMs             int64  `json:"totalMs"`
			StopReason          string `json:"stopReason"`
			ObservationComplete bool   `json:"observationComplete"`
		} `json:"expected"`
	} `json:"v01_fresh_plain"`
	V06 struct {
		ContextTokens    int    `json:"contextTokens"`
		ContextWindow    int    `json:"contextWindow"`
		HasReportedUsage bool   `json:"hasReportedUsage"`
		ExpectedSource   string `json:"expectedUsageSource"`
	} `json:"v06_context_only"`
	V07 struct {
		ContextTokens    int    `json:"contextTokens"`
		ContextWindow    int    `json:"contextWindow"`
		HasReportedUsage bool   `json:"hasReportedUsage"`
		ExpectedSource   string `json:"expectedUsageSource"`
	} `json:"v07_reported_and_context"`
	V08 struct {
		TurnID     string           `json:"turnId"`
		ThreadID   string           `json:"threadId"`
		SessionID  string           `json:"sessionId"`
		Timestamps map[string]int64 `json:"timestamps"`
		Expected   struct {
			FirstEventMs   int64 `json:"firstEventMs"`
			FirstTextMs    int64 `json:"firstTextMs"`
			FirstVisibleMs int64 `json:"firstVisibleMs"`
			ToolExecMs     int64 `json:"toolExecMs"`
			ToolCount      int   `json:"toolCount"`
			TotalMs        int64 `json:"totalMs"`
		} `json:"expected"`
	} `json:"v08_tool_first_parallel_union"`
	V09 struct {
		TurnID     string           `json:"turnId"`
		ThreadID   string           `json:"threadId"`
		SessionID  string           `json:"sessionId"`
		Timestamps map[string]int64 `json:"timestamps"`
		Expected   struct {
			PermissionWaitMs int64 `json:"permissionWaitMs"`
			ToolExecMs       int64 `json:"toolExecMs"`
			ToolCount        int   `json:"toolCount"`
			FirstTextMs      int64 `json:"firstTextMs"`
			TotalMs          int64 `json:"totalMs"`
		} `json:"expected"`
	} `json:"v09_permission_wait"`
	V10 struct {
		TurnID     string           `json:"turnId"`
		ThreadID   string           `json:"threadId"`
		SessionID  string           `json:"sessionId"`
		Timestamps map[string]int64 `json:"timestamps"`
		Expected   struct {
			FirstEventMs int64  `json:"firstEventMs"`
			ToolExecMs   int64  `json:"toolExecMs"`
			ToolCount    int    `json:"toolCount"`
			StopReason   string `json:"stopReason"`
			TotalMs      int64  `json:"totalMs"`
		} `json:"expected"`
	} `json:"v10_cancel_no_text"`
}

func loadVectors(t *testing.T) wave21Vectors {
	t.Helper()
	p := filepath.Join("..", "..", "..", "shared", "testdata", "dsh-acp-wave21-vectors.json")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read shared vectors %s: %v", p, err)
	}
	var v wave21Vectors
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("parse shared vectors: %v", err)
	}
	return v
}

func fakeClock(ms *int64) func() float64 {
	return func() float64 { return float64(*ms) }
}

func TestWave21SharedVectorsParity(t *testing.T) {
	v := loadVectors(t)
	noopLog := func(string) {}

	t.Run("V01_P0_10_fresh_plain", func(t *testing.T) {
		now := v.V01.Timestamps["turnAccepted"]
		tel := NewTurnTelemetry(Meta{
			TurnID:    v.V01.TurnID,
			Attempt:   1,
			Runtime:   "go",
			Profile:   "dsh",
			Source:    v.V01.Source,
			ThreadID:  v.V01.ThreadID,
			SessionID: v.V01.SessionID,
			Log:       noopLog,
		}, fakeClock(&now))
		tel.Mark(StageAccepted)
		prepDur := v.V01.Timestamps["prepareDone"] - v.V01.Timestamps["turnAccepted"]
		tel.SetPrepareMs(&prepDur)
		now = v.V01.Timestamps["execStart"]
		tel.Mark(StageExecStart)
		sp := v.V01.SessionPrepMs
		tel.SetSessionPrep(&sp, "fresh", false)
		now = v.V01.Timestamps["promptSent"]
		tel.Mark(StagePromptSent)
		now = v.V01.Timestamps["firstEvent"]
		tel.NoteText("hello", Scope{SessionID: v.V01.SessionID, ThreadID: v.V01.ThreadID})
		now = v.V01.Timestamps["firstVisible"]
		tel.NoteVisible(Scope{SessionID: v.V01.SessionID, ThreadID: v.V01.ThreadID})
		now = v.V01.Timestamps["done"]
		rec := tel.Finish("end_turn")
		now += 5000
		rec2 := tel.Finish("error")
		b1, _ := json.Marshal(rec)
		b2, _ := json.Marshal(rec2)
		if string(b1) != string(b2) {
			t.Fatalf("Finish not idempotent:\n%s\nvs\n%s", b1, b2)
		}
		if rec.QueuedMs == nil || *rec.QueuedMs != v.V01.Expected.QueuedMs {
			t.Fatalf("queuedMs=%v want %d", rec.QueuedMs, v.V01.Expected.QueuedMs)
		}
		if rec.PrepareMs == nil || *rec.PrepareMs != v.V01.Expected.PrepareMs {
			t.Fatalf("prepareMs=%v want %d", rec.PrepareMs, v.V01.Expected.PrepareMs)
		}
		if rec.SessionPrepMs == nil || *rec.SessionPrepMs != v.V01.Expected.SessionPrepMs {
			t.Fatalf("sessionPrepMs=%v want %d", rec.SessionPrepMs, v.V01.Expected.SessionPrepMs)
		}
		if rec.FirstEventMs == nil || *rec.FirstEventMs != v.V01.Expected.FirstEventMs {
			t.Fatalf("firstEventMs=%v want %d", rec.FirstEventMs, v.V01.Expected.FirstEventMs)
		}
		if rec.FirstTextMs == nil || *rec.FirstTextMs != v.V01.Expected.FirstTextMs {
			t.Fatalf("firstTextMs=%v want %d", rec.FirstTextMs, v.V01.Expected.FirstTextMs)
		}
		if rec.FirstVisibleMs == nil || *rec.FirstVisibleMs != v.V01.Expected.FirstVisibleMs {
			t.Fatalf("firstVisibleMs=%v want %d", rec.FirstVisibleMs, v.V01.Expected.FirstVisibleMs)
		}
		if rec.TotalMs != v.V01.Expected.TotalMs || !rec.ObservationComplete {
			t.Fatalf("totalMs=%d complete=%v want %d true", rec.TotalMs, rec.ObservationComplete, v.V01.Expected.TotalMs)
		}
	})

	t.Run("V06_V07_P0_01_02_03_usage_separation", func(t *testing.T) {
		var now int64 = 0
		t6 := NewTurnTelemetry(Meta{TurnID: "v06", Runtime: "go", Profile: "dsh", ThreadID: "t6", Log: noopLog}, fakeClock(&now))
		t6.Mark(StagePromptSent)
		t6.NoteUsage(v.V06.HasReportedUsage, v.V06.ContextTokens, v.V06.ContextWindow, Scope{ThreadID: "t6"})
		now = 100
		r6 := t6.Finish("end_turn")
		if r6.UsageSource != v.V06.ExpectedSource || r6.ContextTokens == nil || *r6.ContextTokens != v.V06.ContextTokens {
			t.Fatalf("V06 got source=%s ctx=%v", r6.UsageSource, r6.ContextTokens)
		}

		t7 := NewTurnTelemetry(Meta{TurnID: "v07", Runtime: "go", Profile: "dsh", ThreadID: "t7", Log: noopLog}, fakeClock(&now))
		t7.Mark(StagePromptSent)
		t7.NoteUsage(v.V07.HasReportedUsage, v.V07.ContextTokens, v.V07.ContextWindow, Scope{ThreadID: "t7"})
		now = 250
		r7 := t7.Finish("end_turn")
		if r7.UsageSource != v.V07.ExpectedSource || r7.ContextTokens == nil || *r7.ContextTokens != v.V07.ContextTokens {
			t.Fatalf("V07 got source=%s ctx=%v", r7.UsageSource, r7.ContextTokens)
		}
	})

	t.Run("V08_P0_05_07_08_tool_first_and_parallel_union", func(t *testing.T) {
		now := v.V08.Timestamps["turnAccepted"]
		tel := NewTurnTelemetry(Meta{
			TurnID: v.V08.TurnID, Runtime: "go", Profile: "dsh", ThreadID: v.V08.ThreadID, SessionID: v.V08.SessionID, Log: noopLog,
		}, fakeClock(&now))
		tel.Mark(StageAccepted)
		now = v.V08.Timestamps["execStart"]
		tel.Mark(StageExecStart)
		now = v.V08.Timestamps["promptSent"]
		tel.Mark(StagePromptSent)

		sc := Scope{SessionID: v.V08.SessionID, ThreadID: v.V08.ThreadID}
		now = v.V08.Timestamps["toolAStart"]
		tel.NoteToolStart("call-A", sc)
		now = v.V08.Timestamps["toolAUpdate"]
		tel.NoteToolStart("call-A", sc)
		now = v.V08.Timestamps["toolBStart"]
		tel.NoteToolStart("call-B", sc)
		now = v.V08.Timestamps["toolAEnd"]
		tel.NoteToolEnd("call-A", sc)
		now = v.V08.Timestamps["toolBEnd"]
		tel.NoteToolEnd("call-B", sc)
		now = v.V08.Timestamps["firstText"]
		tel.NoteText("done", sc)
		now = v.V08.Timestamps["firstVisible"]
		tel.NoteVisible(sc)
		now = v.V08.Timestamps["done"]
		rec := tel.Finish("end_turn")

		if rec.FirstEventMs == nil || *rec.FirstEventMs != v.V08.Expected.FirstEventMs {
			t.Fatalf("firstEventMs=%v want %d", rec.FirstEventMs, v.V08.Expected.FirstEventMs)
		}
		if rec.FirstTextMs == nil || *rec.FirstTextMs != v.V08.Expected.FirstTextMs {
			t.Fatalf("firstTextMs=%v want %d", rec.FirstTextMs, v.V08.Expected.FirstTextMs)
		}
		if rec.ToolExecMs == nil || *rec.ToolExecMs != v.V08.Expected.ToolExecMs || rec.ToolCount != v.V08.Expected.ToolCount {
			t.Fatalf("toolExecMs=%v count=%d want %d %d", rec.ToolExecMs, rec.ToolCount, v.V08.Expected.ToolExecMs, v.V08.Expected.ToolCount)
		}
		if rec.TotalMs != v.V08.Expected.TotalMs {
			t.Fatalf("totalMs=%d want %d", rec.TotalMs, v.V08.Expected.TotalMs)
		}
	})

	t.Run("V09_permission_wait_independent", func(t *testing.T) {
		now := v.V09.Timestamps["turnAccepted"]
		tel := NewTurnTelemetry(Meta{
			TurnID: v.V09.TurnID, Runtime: "go", Profile: "dsh", ThreadID: v.V09.ThreadID, SessionID: v.V09.SessionID, Log: noopLog,
		}, fakeClock(&now))
		tel.Mark(StageAccepted)
		now = v.V09.Timestamps["execStart"]
		tel.Mark(StageExecStart)
		now = v.V09.Timestamps["promptSent"]
		tel.Mark(StagePromptSent)
		sc := Scope{SessionID: v.V09.SessionID, ThreadID: v.V09.ThreadID}
		now = v.V09.Timestamps["permStart"]
		tel.NotePermissionStart("perm-1", sc)
		now = v.V09.Timestamps["permEnd"]
		tel.NotePermissionEnd("perm-1", sc)
		now = v.V09.Timestamps["toolStart"]
		tel.NoteToolStart("tool-1", sc)
		now = v.V09.Timestamps["toolEnd"]
		tel.NoteToolEnd("tool-1", sc)
		now = v.V09.Timestamps["firstText"]
		tel.NoteText("ok", sc)
		now = v.V09.Timestamps["done"]
		rec := tel.Finish("end_turn")

		if rec.PermissionWaitMs == nil || *rec.PermissionWaitMs != v.V09.Expected.PermissionWaitMs || rec.ToolExecMs == nil || *rec.ToolExecMs != v.V09.Expected.ToolExecMs {
			t.Fatalf("perm=%v tool=%v want %d %d", rec.PermissionWaitMs, rec.ToolExecMs, v.V09.Expected.PermissionWaitMs, v.V09.Expected.ToolExecMs)
		}
	})

	t.Run("V10_P0_04_06_11_cancel_null_and_intermediate", func(t *testing.T) {
		now := v.V10.Timestamps["turnAccepted"]
		tel := NewTurnTelemetry(Meta{
			TurnID: v.V10.TurnID, Runtime: "go", Profile: "dsh", ThreadID: v.V10.ThreadID, SessionID: v.V10.SessionID, Log: noopLog,
		}, fakeClock(&now))
		tel.Mark(StageAccepted)
		now = v.V10.Timestamps["execStart"]
		tel.Mark(StageExecStart)
		now = v.V10.Timestamps["promptSent"]
		tel.Mark(StagePromptSent)
		sc := Scope{SessionID: v.V10.SessionID, ThreadID: v.V10.ThreadID}
		now = v.V10.Timestamps["toolStart"]
		tel.NoteToolStart("tool-c", sc)

		inter := tel.SnapshotIntermediate("in_progress")
		if !inter.IsIntermediate || inter.FirstTextMs != nil {
			t.Fatalf("intermediate mismatch: %+v", inter)
		}

		now = v.V10.Timestamps["cancelAt"]
		rec := tel.Finish("cancelled")
		if rec.IsIntermediate || rec.FirstTextMs != nil || rec.FirstVisibleMs != nil {
			t.Fatalf("cancel record must have nil text/visible: %+v", rec)
		}
		if rec.StopReason != "cancelled" || rec.ToolExecMs == nil || *rec.ToolExecMs != v.V10.Expected.ToolExecMs || rec.TotalMs != v.V10.Expected.TotalMs {
			t.Fatalf("cancel mismatch: %+v", rec)
		}
		raw, _ := json.Marshal(rec)
		if !strings.Contains(string(raw), `"firstTextMs":null`) {
			t.Fatalf("expected JSON null for firstTextMs: %s", string(raw))
		}
		for _, reason := range []string{"end_turn", "cancelled", "timeout", "protocol_error"} {
			var clk int64 = 0
			tr := NewTurnTelemetry(Meta{TurnID: "term-" + reason, Runtime: "go", Profile: "dsh", Log: noopLog}, fakeClock(&clk))
			tr.Mark(StagePromptSent)
			clk = 50
			first := tr.Finish(reason)
			clk = 999
			second := tr.Finish("error")
			if first.StopReason != reason || second.TotalMs != 50 || second.StopReason != reason {
				t.Fatalf("terminal reason %s not idempotent: %+v vs %+v", reason, first, second)
			}
		}
	})

	t.Run("P0_09_scope_and_subagent_filtering", func(t *testing.T) {
		var now int64 = 0
		tel := NewTurnTelemetry(Meta{TurnID: "sc", Runtime: "go", Profile: "dsh", ThreadID: "th-main", SessionID: "sess-active", Log: noopLog}, fakeClock(&now))
		tel.Mark(StagePromptSent)
		now = 50
		tel.NoteText("sub", Scope{SessionID: "sess-active", ThreadID: "th-main", IsSubagent: true})
		tel.NoteToolStart("sub-t", Scope{SessionID: "sess-active", ThreadID: "th-main", IsSubagent: true})
		tel.NoteText("stale", Scope{SessionID: "sess-old", ThreadID: "th-main"})
		tel.NoteText("other", Scope{SessionID: "sess-active", ThreadID: "th-other"})
		now = 200
		rec := tel.Finish("end_turn")
		if rec.FirstEventMs != nil || rec.FirstTextMs != nil || rec.ToolCount != 0 {
			t.Fatalf("foreign/subagent events polluted record: %+v", rec)
		}
	})

	t.Run("V17_P0_12_secret_sentinels_zero_hits", func(t *testing.T) {
		var now int64 = 0
		tel := NewTurnTelemetry(Meta{
			TurnID: "t " + v.Sentinels["secretToken"], Runtime: "go", Profile: "dsh",
			Source: v.Sentinels["bearerHeader"], ThreadID: "th", SessionID: "s1", Log: noopLog,
		}, fakeClock(&now))
		tel.Mark(StagePromptSent)
		tel.NoteText(v.Sentinels["privatePrompt"], Scope{SessionID: "s1", ThreadID: "th"})
		rec := tel.Finish("error " + v.Sentinels["toolResultSecret"])
		raw, _ := json.Marshal(rec)
		logLine := FormatStageLog(rec)
		if !strings.HasPrefix(logLine, "[ACP.Stage] ") {
			t.Fatalf("unexpected log prefix: %s", logLine)
		}
		for k, sentinel := range v.Sentinels {
			if strings.Contains(string(raw), sentinel) || strings.Contains(logLine, sentinel) {
				t.Fatalf("sentinel %s leaked into telemetry/log", k)
			}
		}
	})
}
