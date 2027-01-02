package server

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/server-go/internal/genreg"
	"github.com/yetone/alma/server-go/internal/store"
	"github.com/yetone/alma/server-go/internal/threads"
	"github.com/yetone/alma/server-go/internal/threadshttp"
)

// A room's private thinking must have the same memory policy before the
// orchestrator receives a lane id. Incognito still stores both histories.
func TestRoomLaneInheritsIncognitoAndKeepsHistory(t *testing.T) {
	for _, tc := range []struct {
		name, title string
		private     bool
	}{
		{"ordinary", "Room lane", false},
		{"incognito", "Room lane", true},
		{"ordinary fallback", "", false},
		{"incognito fallback", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			private := tc.private
			ctx := context.Background()
			db, dir := openBotsServerTestDB(t)
			t.Setenv("ALMA_USER_DATA_DIR", dir)
			s := &Server{cfg: Config{DataDir: dir}, db: db}
			s.Threads = threads.New(func() string { return "" }, "", nil, nil, nil)
			s.Threads.EnableControls(&threads.Controls{Gen: &genreg.Registry{}, DB: s.DB})
			s.Threads.LocalHub = func() bool { return true }
			created := map[string]bool{}
			s.Threads.OnBroadcast = func(frame []byte) {
				var event struct {
					Type string
					Data struct {
						ID          string
						IsIncognito bool
					}
				}
				if err := json.Unmarshal(frame, &event); err != nil {
					t.Error(err)
					return
				}
				if event.Type == "thread_created" {
					created[event.Data.ID] = event.Data.IsIncognito
				}
			}
			h := &serverBotHost{s: s, ths: &threadshttp.Service{DB: s.DB}}
			room, err := h.CreateRoomThread(ctx, "Test room", "openai:gpt", "")
			if err != nil {
				t.Fatal(err)
			}
			if private {
				if _, err := db.Exec(`UPDATE chat_threads SET is_incognito = 1 WHERE id = ?`, room); err != nil {
					t.Fatal(err)
				}
			}
			lane, err := h.CreateRoomLane(ctx, room, "test-bot", tc.title, "openai:gpt")
			if err != nil {
				t.Fatal(err)
			}
			var incognito bool
			if err := db.QueryRow(`SELECT is_incognito FROM chat_threads WHERE id = ?`, lane).Scan(&incognito); err != nil || incognito != private {
				t.Fatalf("lane privacy at return = %v, want %v: %v", incognito, private, err)
			}
			if got, ok := created[lane]; !ok || got != private {
				t.Fatalf("lane privacy at first broadcast = %v (seen %v), want %v", got, ok, private)
			}
			if !s.lanes.Has(lane) || s.lanes.Has(room) || s.shownThread(lane) != room {
				t.Fatal("the lane must remain hidden under its visible room")
			}
			publicID := h.PostRoomMessage(ctx, room, "public result", nil, nil, "bot-room")
			draftID := h.PostRoomMessage(ctx, lane, "private draft", nil, nil, "bot-room")
			if publicID == "" || draftID == "" {
				t.Fatal("incognito must not suppress message persistence")
			}

			// A new database connection and host read the persisted histories;
			// no in-memory thread or room cache supplies either message.
			reopened, err := store.Open(filepath.Join(dir, "chat_threads.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			s2 := &Server{cfg: Config{DataDir: dir}, db: reopened}
			h2 := &serverBotHost{s: s2}
			for tid, want := range map[string]string{room: publicID, lane: draftID} {
				lines := h2.RoomLog(ctx, tid, 10)
				if len(lines) != 1 || lines[0].ID != want {
					t.Fatalf("persisted history for %s = %+v, want message %s", tid, lines, want)
				}
			}
		})
	}
}

// A failed policy write rolls the creation transaction back even when a
// compensating deletion would fail. It must leave no lane to reuse.
func TestRoomLaneIncognitoWriteFailureLeavesNoReusableLane(t *testing.T) {
	ctx := context.Background()
	db, dir := openBotsServerTestDB(t)
	t.Setenv("ALMA_USER_DATA_DIR", dir)
	s := &Server{cfg: Config{DataDir: dir}, db: db}
	h := &serverBotHost{s: s}
	room, err := h.CreateRoomThread(ctx, "Private room", "openai:gpt", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE chat_threads SET is_incognito = 1 WHERE id = ?`, room); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TRIGGER reject_lane_incognito BEFORE UPDATE OF is_incognito ON chat_threads
		WHEN json_extract(NEW.metadata, '$.botLane') IS NOT NULL
		BEGIN SELECT RAISE(ABORT, 'injected privacy write failure'); END;
		CREATE TRIGGER reject_lane_cleanup BEFORE DELETE ON chat_threads
		WHEN json_extract(OLD.metadata, '$.botLane') IS NOT NULL
		BEGIN SELECT RAISE(ABORT, 'injected cleanup failure'); END`); err != nil {
		t.Fatal(err)
	}
	if lane, err := h.CreateRoomLane(ctx, room, "test-bot", "Room lane", "openai:gpt"); err == nil || lane != "" {
		t.Fatalf("failed policy write returned lane %q, error %v", lane, err)
	}
	if lanes := h.RoomLanes(ctx, room); len(lanes) != 0 {
		t.Fatalf("failed policy write left reusable lanes: %v", lanes)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM chat_threads`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("failed policy write left %d threads, want only original room: %v", count, err)
	}
}

// Failed creation must not leave a row for ensureLane to reuse, including
// a failure after the initial insert but before its metadata is written.
func TestRoomLaneCreationFailureLeavesNoReusableLane(t *testing.T) {
	for _, failure := range []string{"insert", "metadata", "missing parent"} {
		t.Run(failure, func(t *testing.T) {
			ctx := context.Background()
			db, dir := openBotsServerTestDB(t)
			t.Setenv("ALMA_USER_DATA_DIR", dir)
			s := &Server{cfg: Config{DataDir: dir}, db: db}
			h := &serverBotHost{s: s}
			room, err := h.CreateRoomThread(ctx, "Private room", "openai:gpt", "")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`UPDATE chat_threads SET is_incognito = 1 WHERE id = ?`, room); err != nil {
				t.Fatal(err)
			}
			var trigger string
			switch failure {
			case "insert":
				trigger = `CREATE TRIGGER reject_lane_insert BEFORE INSERT ON chat_threads
					BEGIN SELECT RAISE(ABORT, 'injected insert failure'); END`
			case "metadata":
				trigger = `CREATE TRIGGER reject_lane_metadata BEFORE UPDATE OF metadata ON chat_threads
					WHEN json_extract(NEW.metadata, '$.botLane') IS NOT NULL
					BEGIN SELECT RAISE(ABORT, 'injected metadata failure'); END`
			case "missing parent":
				room = "missing-room"
			}
			if trigger != "" {
				if _, err := db.Exec(trigger); err != nil {
					t.Fatal(err)
				}
			}
			if lane, err := h.CreateRoomLane(ctx, room, "test-bot", "Room lane", "openai:gpt"); err == nil || lane != "" {
				t.Fatalf("failed creation returned lane %q, error %v", lane, err)
			}
			if lanes := h.RoomLanes(ctx, room); len(lanes) != 0 {
				t.Fatalf("failed creation left reusable lanes: %v", lanes)
			}
			var count int
			if err := db.QueryRow(`SELECT COUNT(*) FROM chat_threads`).Scan(&count); err != nil || count != 1 {
				t.Fatalf("failed creation left %d threads, want only original room: %v", count, err)
			}
		})
	}
}
