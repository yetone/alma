// Package inbox is what the user has to decide and to read, over every chat
// (docs/inbox.md): the entries a client lists, and the little that can't be
// read off the chats themselves.
//
// An entry is worked out from what is going on now: a question that waits, an
// agent stopped at a choice, a reply nobody has read. Only three things are
// kept: when a chat last finished (events), what the user did with it here
// (marks), and the questions whose turn is gone (asks).
package inbox

import (
	"context"
	"database/sql"
	"errors"
	"sync"

	"github.com/yetone/alma/server-go/internal/mdline"
)

// Event is a chat's last turn. State is "working" or "blocked" while a coding
// agent is in one: kept, so a round that ends while Alma is not running is
// still told, and a question keeps the time it was asked. "old" is a round that
// had ended long before the inbox first heard of it, "read" one of an agent in
// a terminal the user has looked at since: its pull request may still wait.
type Event struct {
	Key, State         string // working, blocked, finished, failed, read, old
	At                 int64  // Unix ms
	MessageID, Preview string
	// HeldAt and HeldPreview are the reply that was still unread as the next
	// round began: an agent is woken by a task it left running many times an
	// hour, and what it said before is there to be read all the same.
	HeldAt      int64
	HeldPreview string
}

// Unread is the reply to be read in e and when it came, at=0 for none.
func (e Event) Unread() (at int64, preview string) {
	switch e.State {
	case "finished", "failed":
		return e.At, e.Preview
	case "working", "blocked":
		return e.HeldAt, e.HeldPreview
	}
	return 0, ""
}

// Mark is what the user did with a chat here. Read is a time: what finished
// later is news again. Kept is when the user left it as unread. Dismissed is
// the choice on a screen the user won't answer.
type Mark struct {
	Read, Kept int64
	Dismissed  string
	// Done and Seen are the Sign of the card or the pull request the user is
	// done with here, or only looked at.
	Done, Seen string
	// Put is when the row was put off, Later until when: a chat's own list
	// keeps the second for it, a card's row has only this.
	Put, Later int64
}

// Asked is a question or an approval as it was asked. Expired is one that
// nobody waits for any more.
type Asked struct {
	ID, Kind, ThreadID, Request string // Kind: question, approval
	At                          int64
	Expired                     bool
}

// Past is a row that left the inbox: what it was there for, and when the user
// had read or answered it. Only the last of each chat is kept.
type Past struct {
	Key, Kind, Preview string
	At, Left           int64
}

// Store keeps them.
type Store struct {
	DB func() *sql.DB

	mu    sync.Mutex
	ready bool
}

// ErrNoDB is a database that isn't open (yet).
var ErrNoDB = errors.New("inbox: no database")

// The names keep clear of inbox_items, which is the e-mail's.
var tables = []string{
	`CREATE TABLE IF NOT EXISTS attention_events (
		key TEXT PRIMARY KEY,
		state TEXT NOT NULL,
		at INTEGER NOT NULL,
		message_id TEXT NOT NULL DEFAULT '',
		preview TEXT NOT NULL DEFAULT '',
		held_at INTEGER NOT NULL DEFAULT 0,
		held_preview TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE TABLE IF NOT EXISTS attention_marks (
		key TEXT PRIMARY KEY,
		read_at INTEGER NOT NULL DEFAULT 0,
		kept INTEGER NOT NULL DEFAULT 0,
		dismissed TEXT NOT NULL DEFAULT '',
		done TEXT NOT NULL DEFAULT '',
		seen TEXT NOT NULL DEFAULT '',
		later INTEGER NOT NULL DEFAULT 0,
		put INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE TABLE IF NOT EXISTS attention_asks (
		request_id TEXT PRIMARY KEY,
		kind TEXT NOT NULL,
		thread_id TEXT NOT NULL,
		request TEXT NOT NULL,
		at INTEGER NOT NULL,
		expired INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE TABLE IF NOT EXISTS attention_prose (
		key TEXT PRIMARY KEY,
		at INTEGER NOT NULL,
		questions TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE TABLE IF NOT EXISTS attention_past (
		key TEXT PRIMARY KEY,
		kind TEXT NOT NULL,
		at INTEGER NOT NULL,
		preview TEXT NOT NULL DEFAULT '',
		left_at INTEGER NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS attention_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
}

func (s *Store) db(ctx context.Context) (*sql.DB, error) {
	db := s.DB()
	if db == nil {
		return nil, ErrNoDB
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready {
		return db, nil
	}
	for _, q := range tables {
		if _, err := db.ExecContext(ctx, q); err != nil {
			return nil, err
		}
	}
	// Migration: a table made before these columns gets them. An error is one
	// that has them.
	for _, c := range []string{`held_at INTEGER NOT NULL DEFAULT 0`, `held_preview TEXT NOT NULL DEFAULT ''`} {
		_, _ = db.ExecContext(ctx, `ALTER TABLE attention_events ADD COLUMN `+c)
	}
	for _, c := range []string{`done TEXT NOT NULL DEFAULT ''`, `seen TEXT NOT NULL DEFAULT ''`,
		`later INTEGER NOT NULL DEFAULT 0`, `put INTEGER NOT NULL DEFAULT 0`} {
		_, _ = db.ExecContext(ctx, `ALTER TABLE attention_marks ADD COLUMN `+c)
	}
	// What was asked before this start waits for nobody. An approval's
	// command is gone with its turn, so there is nothing left to allow.
	for _, q := range []string{
		`DELETE FROM attention_asks WHERE kind = 'approval' AND expired = 0`,
		`UPDATE attention_asks SET expired = 1`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			return nil, err
		}
	}
	if err := plainPreviews(ctx, db); err != nil {
		return nil, err
	}
	s.ready = true
	return db, nil
}

// plainPreviews takes the Markdown out of the replies kept before they were
// kept as plain words. Once. An error's words are no Markdown.
func plainPreviews(ctx context.Context, db *sql.DB) error {
	const done = "plain_previews"
	var one int
	if err := db.QueryRowContext(ctx, `SELECT 1 FROM attention_meta WHERE key = ?`, done).Scan(&one); !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	for _, c := range []struct{ table, column, replies string }{
		{"attention_events", "preview", `state IN ('finished', 'read', 'old')`},
		{"attention_events", "held_preview", `1`},
		{"attention_past", "preview", `kind IN ('reply', 'card')`},
	} {
		was := map[string]string{}
		rows, err := db.QueryContext(ctx, `SELECT key, `+c.column+` FROM `+c.table+` WHERE `+c.column+` <> '' AND `+c.replies)
		if err != nil {
			return err
		}
		for rows.Next() {
			var key, preview string
			if err := rows.Scan(&key, &preview); err != nil {
				rows.Close()
				return err
			}
			was[key] = preview
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for key, preview := range was {
			plain := mdline.Kept(preview)
			if plain == preview {
				continue
			}
			if _, err := db.ExecContext(ctx, `UPDATE `+c.table+` SET `+c.column+` = ? WHERE key = ?`, plain, key); err != nil {
				return err
			}
		}
	}
	_, err := db.ExecContext(ctx, `INSERT INTO attention_meta (key, value) VALUES (?, '1')`, done)
	return err
}

// Open makes the tables: what was still asked when Alma last stopped is from
// then on expired.
func (s *Store) Open(ctx context.Context) error {
	_, err := s.db(ctx)
	return err
}

// Meta is a kept value, "" for none.
func (s *Store) Meta(ctx context.Context, key string) string {
	db, err := s.db(ctx)
	if err != nil {
		return ""
	}
	var v string
	_ = db.QueryRowContext(ctx, `SELECT value FROM attention_meta WHERE key = ?`, key).Scan(&v)
	return v
}

func (s *Store) SetMeta(ctx context.Context, key, value string) error {
	return s.exec(ctx, `INSERT INTO attention_meta (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
}

func (s *Store) exec(ctx context.Context, q string, args ...any) error {
	db, err := s.db(ctx)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, q, args...)
	return err
}

// Events is every chat's last turn, by key.
func (s *Store) Events(ctx context.Context) (map[string]Event, error) {
	db, err := s.db(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT key, state, at, message_id, preview, held_at, held_preview FROM attention_events`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Event{}
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.Key, &e.State, &e.At, &e.MessageID, &e.Preview, &e.HeldAt, &e.HeldPreview); err != nil {
			return nil, err
		}
		out[e.Key] = e
	}
	return out, rows.Err()
}

// Event is one chat's last turn, empty for none.
func (s *Store) Event(ctx context.Context, key string) (Event, error) {
	db, err := s.db(ctx)
	if err != nil {
		return Event{}, err
	}
	e := Event{}
	err = db.QueryRowContext(ctx, `SELECT key, state, at, message_id, preview, held_at, held_preview FROM attention_events WHERE key = ?`, key).
		Scan(&e.Key, &e.State, &e.At, &e.MessageID, &e.Preview, &e.HeldAt, &e.HeldPreview)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return e, err
}

func (s *Store) SetEvent(ctx context.Context, e Event) error {
	return s.exec(ctx, `INSERT INTO attention_events (key, state, at, message_id, preview, held_at, held_preview) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET state = excluded.state, at = excluded.at, message_id = excluded.message_id, preview = excluded.preview,
			held_at = excluded.held_at, held_preview = excluded.held_preview`,
		e.Key, e.State, e.At, e.MessageID, e.Preview, e.HeldAt, e.HeldPreview)
}

func (s *Store) DropEvent(ctx context.Context, key string) error {
	return s.exec(ctx, `DELETE FROM attention_events WHERE key = ?`, key)
}

// Marks is what the user did, by key.
func (s *Store) Marks(ctx context.Context) (map[string]Mark, error) {
	db, err := s.db(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT key, read_at, kept, dismissed, done, seen, later, put FROM attention_marks`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Mark{}
	for rows.Next() {
		var k string
		var m Mark
		if err := rows.Scan(&k, &m.Read, &m.Kept, &m.Dismissed, &m.Done, &m.Seen, &m.Later, &m.Put); err != nil {
			return nil, err
		}
		out[k] = m
	}
	return out, rows.Err()
}

// SetMark changes one chat's mark.
func (s *Store) SetMark(ctx context.Context, key string, change func(*Mark)) error {
	db, err := s.db(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var m Mark
	err = db.QueryRowContext(ctx, `SELECT read_at, kept, dismissed, done, seen, later, put FROM attention_marks WHERE key = ?`, key).
		Scan(&m.Read, &m.Kept, &m.Dismissed, &m.Done, &m.Seen, &m.Later, &m.Put)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	was := m
	change(&m)
	if m == was {
		return nil
	}
	_, err = db.ExecContext(ctx, `INSERT INTO attention_marks (key, read_at, kept, dismissed, done, seen, later, put) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET read_at = excluded.read_at, kept = excluded.kept, dismissed = excluded.dismissed,
			done = excluded.done, seen = excluded.seen, later = excluded.later, put = excluded.put`,
		key, m.Read, m.Kept, m.Dismissed, m.Done, m.Seen, m.Later, m.Put)
	return err
}

// Asked is every question and approval kept, oldest first.
func (s *Store) Asked(ctx context.Context) ([]Asked, error) {
	db, err := s.db(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT request_id, kind, thread_id, request, at, expired FROM attention_asks ORDER BY at, request_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Asked
	for rows.Next() {
		var a Asked
		if err := rows.Scan(&a.ID, &a.Kind, &a.ThreadID, &a.Request, &a.At, &a.Expired); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) AddAsked(ctx context.Context, a Asked) error {
	return s.exec(ctx, `INSERT OR REPLACE INTO attention_asks (request_id, kind, thread_id, request, at, expired) VALUES (?, ?, ?, ?, ?, 0)`,
		a.ID, a.Kind, a.ThreadID, a.Request, a.At)
}

// ExpireAsked is an ask whose time ran out.
func (s *Store) ExpireAsked(ctx context.Context, id string) error {
	return s.exec(ctx, `UPDATE attention_asks SET expired = 1 WHERE request_id = ?`, id)
}

func (s *Store) DropAsked(ctx context.Context, id string) error {
	return s.exec(ctx, `DELETE FROM attention_asks WHERE request_id = ?`, id)
}

// DropExpired forgets a chat's expired asks: the user wrote there again.
func (s *Store) DropExpired(ctx context.Context, threadID string) error {
	return s.exec(ctx, `DELETE FROM attention_asks WHERE thread_id = ? AND expired = 1`, threadID)
}

// Prose is what the reply that came At asks in its own words, as the inbox
// wrote it down; "" for one that was read and asks nothing.
type Prose struct {
	At        int64
	Questions string
}

// Proses is each chat's last reply that was read for a question, by its key.
func (s *Store) Proses(ctx context.Context) (map[string]Prose, error) {
	db, err := s.db(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT key, at, questions FROM attention_prose`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Prose{}
	for rows.Next() {
		var k string
		var p Prose
		if err := rows.Scan(&k, &p.At, &p.Questions); err != nil {
			return nil, err
		}
		out[k] = p
	}
	return out, rows.Err()
}

func (s *Store) SetProse(ctx context.Context, key string, at int64, questions string) error {
	return s.exec(ctx, `INSERT INTO attention_prose (key, at, questions) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET at = excluded.at, questions = excluded.questions`, key, at, questions)
}

// Pasts is the rows that left, the last first.
func (s *Store) Pasts(ctx context.Context) ([]Past, error) {
	db, err := s.db(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT key, kind, at, preview, left_at FROM attention_past ORDER BY left_at DESC, key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Past
	for rows.Next() {
		var p Past
		if err := rows.Scan(&p.Key, &p.Kind, &p.At, &p.Preview, &p.Left); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) SetPast(ctx context.Context, p Past) error {
	return s.exec(ctx, `INSERT INTO attention_past (key, kind, at, preview, left_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET kind = excluded.kind, at = excluded.at, preview = excluded.preview, left_at = excluded.left_at`,
		p.Key, p.Kind, p.At, p.Preview, p.Left)
}

// DropPasts forgets the rows that left before then.
func (s *Store) DropPasts(ctx context.Context, before int64) error {
	return s.exec(ctx, `DELETE FROM attention_past WHERE left_at < ?`, before)
}

// Forget drops all that is kept of a chat that is gone.
func (s *Store) Forget(ctx context.Context, key, threadID string) error {
	for _, q := range []string{`DELETE FROM attention_events WHERE key = ?`, `DELETE FROM attention_marks WHERE key = ?`,
		`DELETE FROM attention_prose WHERE key = ?`, `DELETE FROM attention_past WHERE key = ?`} {
		if err := s.exec(ctx, q, key); err != nil {
			return err
		}
	}
	if threadID == "" {
		return nil
	}
	return s.exec(ctx, `DELETE FROM attention_asks WHERE thread_id = ?`, threadID)
}
