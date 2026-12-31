package threadshttp

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/routetest"
	"github.com/yetone/alma/server-go/internal/store"
)

// bigSettled is settled with a reply of 200 steps, 6,000 characters each.
func bigSettled(t *testing.T, db *sql.DB) {
	t.Helper()
	thread(t, db, "t", "T", `{"activePath":["u","a"],"_activePathRebuilt":true,"chronology":`+chron0+`}`)
	row(t, db, "u", "t", "", t0, userHello)
	step := `{"type":"tool-Bash","toolCallId":"c","state":"output-available","output":"` + strings.Repeat(`line\n`, 1000) + `"}`
	row(t, db, "a", "t", "u", t1, `{"id":"a","role":"assistant","parts":[`+strings.Repeat(step+",", 199)+step+`]}`)
}

// bytesOf is what one f allocates.
func bytesOf(f func()) int64 {
	r := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			f()
		}
	})
	return r.AllocedBytesPerOp()
}

// The look for repairs reads the whole chat; the read behind it did so again.
func TestReadThreadRepairedReadsOnce(t *testing.T) {
	db, _, _ := setupB22(t, nil)
	bigSettled(t, db)
	ctx := context.Background()
	var plain, repaired *jsonx.Object
	once := bytesOf(func() {
		if err := readTx(ctx, db, func(tx dbtx) (err error) { plain, err = readThread(tx, "t", true); return err }); err != nil {
			t.Fatal(err)
		}
	})
	got := bytesOf(func() {
		var err error
		if repaired, err = ReadThreadRepaired(ctx, db, "t"); err != nil {
			t.Fatal(err)
		}
	})
	if js(plain) != js(repaired) {
		t.Fatal("the thread handed over is not the thread read")
	}
	if got > once*14/10 {
		t.Fatalf("ReadThreadRepaired allocates %d KB, one read %d KB", got>>10, once>>10)
	}
}

// Part 5: readTx honors caller ctx cancellation/timeout while waiting on a
// saturated pool, while keeping queries/ROLLBACK on Background after acquire.
func TestReadTxHonorsCallerContextOnPoolWait(t *testing.T) {
	db := routetest.DB(t, schema)
	db.SetMaxOpenConns(1)

	held, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	released := false
	defer func() {
		if !released {
			_ = held.Close()
		}
	}()

	t.Run("already_canceled_ctx", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		done := make(chan error, 1)
		called := false
		go func() {
			done <- readTx(ctx, db, func(tx dbtx) error {
				called = true
				return nil
			})
		}()
		select {
		case err := <-done:
			if !errors.Is(err, errDefer) {
				t.Fatalf("err = %v, want errDefer", err)
			}
			if called {
				t.Fatal("fn ran despite canceled ctx")
			}
		case <-time.After(200 * time.Millisecond):
			t.Fatal("readTx ignored canceled caller ctx while waiting for pool connection")
		}
	})

	t.Run("short_deadline_ctx", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		done := make(chan error, 1)
		called := false
		go func() {
			done <- readTx(ctx, db, func(tx dbtx) error {
				called = true
				return nil
			})
		}()
		select {
		case err := <-done:
			if !errors.Is(err, errDefer) {
				t.Fatalf("err = %v, want errDefer", err)
			}
			if called {
				t.Fatal("fn ran despite timed-out ctx")
			}
		case <-time.After(250 * time.Millisecond):
			t.Fatal("readTx ignored short deadline caller ctx while waiting for pool connection")
		}
	})

	_ = held.Close()
	released = true

	t.Run("nil_ctx_defaults_to_background", func(t *testing.T) {
		var one int
		if err := readTx(nil, db, func(tx dbtx) error {
			return tx.QueryRow(`SELECT 1`).Scan(&one)
		}); err != nil {
			t.Fatalf("readTx(nil): %v", err)
		}
		if one != 1 {
			t.Fatalf("one = %d, want 1", one)
		}
	})

	t.Run("post_acquire_cancel_still_completes_and_rolls_back", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		var one int
		if err := readTx(ctx, db, func(tx dbtx) error {
			cancel()
			return tx.QueryRow(`SELECT 1`).Scan(&one)
		}); err != nil {
			t.Fatalf("readTx post-acquire cancel failed: %v", err)
		}
		if one != 1 {
			t.Fatalf("one = %d, want 1", one)
		}
	})
}

type countConnector struct {
	drv     driver.Driver
	dsn     string
	onQuery func(string)
}

func (c *countConnector) Connect(context.Context) (driver.Conn, error) {
	dc, err := c.drv.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return &countConn{Conn: dc, onQuery: c.onQuery}, nil
}

func (c *countConnector) Driver() driver.Driver { return c.drv }

type countConn struct {
	driver.Conn
	onQuery func(string)
}

func (c *countConn) Prepare(query string) (driver.Stmt, error) {
	c.onQuery(query)
	return c.Conn.Prepare(query)
}

func (c *countConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	c.onQuery(query)
	if pc, ok := c.Conn.(driver.ConnPrepareContext); ok {
		return pc.PrepareContext(ctx, query)
	}
	return c.Conn.Prepare(query)
}

func (c *countConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	ec, ok := c.Conn.(driver.ExecerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	c.onQuery(query)
	return ec.ExecContext(ctx, query, args)
}

func (c *countConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	qc, ok := c.Conn.(driver.QueryerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	c.onQuery(query)
	return qc.QueryContext(ctx, query, args)
}

func (c *countConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if bt, ok := c.Conn.(driver.ConnBeginTx); ok {
		return bt.BeginTx(ctx, opts)
	}
	return c.Conn.Begin() //nolint:staticcheck
}

func (c *countConn) CheckNamedValue(nv *driver.NamedValue) error {
	if vc, ok := c.Conn.(driver.NamedValueChecker); ok {
		return vc.CheckNamedValue(nv)
	}
	return driver.ErrSkip
}

// Part 6: repairAndRead memoizes lightRows with lightMemo and folds clean-path
// readThread into the single readTx (1 BEGIN, 1 lightRows scan).
func TestRepairAndReadReadsOnceWithLightMemo(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), store.DBFile)
	seedDB, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = seedDB.Close() })
	if _, err := seedDB.Exec(schema); err != nil {
		t.Fatal(err)
	}
	bigSettled(t, seedDB)

	var begins, lightScans atomic.Int64
	countedDB := sql.OpenDB(&countConnector{
		drv: seedDB.Driver(),
		dsn: store.DSN(dbPath),
		onQuery: func(q string) {
			if q == "BEGIN" {
				begins.Add(1)
			}
			if strings.Contains(q, `SELECT "id", "slot_id", "parent_id", "parent_tool_call_id", "created_at" FROM "chat_messages"`) {
				lightScans.Add(1)
			}
		},
	})
	t.Cleanup(func() { _ = countedDB.Close() })

	ctx := context.Background()
	var plain *jsonx.Object
	if err := readTx(ctx, seedDB, func(tx dbtx) (err error) {
		plain, err = readThread(tx, "t", false)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	repaired, err := repairAndRead(ctx, countedDB, "t", false)
	if err != nil {
		t.Fatalf("repairAndRead: %v", err)
	}
	if js(plain) != js(repaired) {
		t.Fatal("repairAndRead returned different thread than readThread")
	}
	if b, ls := begins.Load(), lightScans.Load(); b != 1 || ls != 1 {
		t.Fatalf("repairAndRead ran %d readTx BEGINs and %d lightRows scans, want 1 and 1", b, ls)
	}

	once := bytesOf(func() {
		if err := readTx(ctx, seedDB, func(tx dbtx) (err error) { _, err = readThread(tx, "t", true); return err }); err != nil {
			t.Fatal(err)
		}
	})
	got := bytesOf(func() {
		if _, err := repairAndRead(ctx, seedDB, "t", true); err != nil {
			t.Fatal(err)
		}
	})
	if got > once*14/10 {
		t.Fatalf("repairAndRead allocates %d KB, one read %d KB", got>>10, once>>10)
	}
}
