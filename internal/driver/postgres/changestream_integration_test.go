//go:build integration

package postgres

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	tc "github.com/testcontainers/testcontainers-go"
	pgctr "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/nixrajput/siphon/internal/canonical"
	"github.com/nixrajput/siphon/internal/driver"
)

// startLogicalPostgres starts a Postgres container configured for logical
// decoding (wal_level=logical), the prerequisite for StreamChanges.
func startLogicalPostgres(t *testing.T) (driver.Profile, func()) {
	t.Helper()
	ctx := context.Background()
	c, err := pgctr.Run(ctx, "postgres:16-alpine",
		pgctr.WithDatabase("test"),
		pgctr.WithUsername("postgres"),
		pgctr.WithPassword("postgres"),
		pgctr.BasicWaitStrategies(),
		tc.WithCmdArgs("-c", "wal_level=logical", "-c", "max_wal_senders=10", "-c", "max_replication_slots=10"),
	)
	if err != nil {
		t.Fatalf("start postgres container: %v", err)
	}
	host, err := c.Host(ctx)
	if err != nil {
		t.Fatalf("container host: %v", err)
	}
	port, err := c.MappedPort(ctx, "5432/tcp")
	if err != nil {
		t.Fatalf("container mapped port: %v", err)
	}
	prof := driver.Profile{
		Driver:   "postgres",
		Host:     host,
		Port:     int(port.Num()),
		User:     "postgres",
		Password: "postgres",
		Database: "test",
		SSLMode:  "disable",
	}
	return prof, func() { _ = c.Terminate(ctx) }
}

// TestStreamChanges_Bounded seeds a table, captures the current LSN, performs
// insert/update/delete, then streams changes bounded to those three events
// (emit cancels ctx after the third). It asserts op + table + key/values.
func TestStreamChanges_Bounded(t *testing.T) {
	prof, cleanup := startLogicalPostgres(t)
	defer cleanup()

	ctx := context.Background()
	db, err := openDB(prof)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()

	if _, err := db.ExecContext(ctx,
		`CREATE TABLE widgets(id int primary key, name text);`); err != nil {
		t.Fatalf("create table: %v", err)
	}

	conn := &Conn{db: db, p: prof}

	// Capture the start position before any DML so the stream sees exactly our
	// changes. CurrentPosition also establishes the logical slot — a slot only
	// retains WAL produced after its creation, so it must exist before the DML.
	startPos, err := conn.CurrentPosition(ctx)
	if err != nil {
		t.Fatalf("capture start position: %v", err)
	}

	// Apply the three operations.
	if _, err := db.ExecContext(ctx, `INSERT INTO widgets VALUES (1,'wrench')`); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE widgets SET name='spanner' WHERE id=1`); err != nil {
		t.Fatalf("update: %v", err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM widgets WHERE id=1`); err != nil {
		t.Fatalf("delete: %v", err)
	}

	streamCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var mu sync.Mutex
	var got []canonical.CanonicalChange
	emit := func(ch canonical.CanonicalChange) error {
		mu.Lock()
		got = append(got, ch)
		n := len(got)
		mu.Unlock()
		if n >= 3 {
			cancel() // bounded: stop after the three expected changes
		}
		return nil
	}

	if _, err := conn.StreamChanges(streamCtx, startPos, emit); err != nil {
		t.Fatalf("StreamChanges: %v", err)
	}

	if len(got) < 3 {
		t.Fatalf("expected at least 3 changes, got %d: %+v", len(got), got)
	}

	ins, upd, del := got[0], got[1], got[2]
	if ins.Op != canonical.OpInsert || ins.Table != "widgets" {
		t.Errorf("change[0] = %+v, want insert into widgets", ins)
	}
	if ins.Values["name"] != "wrench" {
		t.Errorf("insert values name = %v, want wrench", ins.Values["name"])
	}
	if upd.Op != canonical.OpUpdate || upd.Values["name"] != "spanner" {
		t.Errorf("change[1] = %+v, want update name=spanner", upd)
	}
	if del.Op != canonical.OpDelete {
		t.Errorf("change[2] = %+v, want delete", del)
	}
	// id is the PK; every op must carry it in Key.
	for i, ch := range []canonical.CanonicalChange{ins, upd, del} {
		if _, ok := ch.Key["id"]; !ok {
			t.Errorf("change[%d] key missing id: %+v", i, ch.Key)
		}
	}
}

// TestStreamChanges_ResumeMissesNothing stops a stream and starts it again from the
// position that it returned, as cdc does. The position must never be ahead of what the
// server sent, or the server skips the transactions in between.
func TestStreamChanges_ResumeMissesNothing(t *testing.T) {
	prof, cleanup := startLogicalPostgres(t)
	defer cleanup()
	ctx := context.Background()
	db, err := openDB(prof)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	conn := &Conn{db: db, p: prof}
	exec := func(q string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%.60s: %v", q, err)
		}
	}
	// stream collects ids until it saw want of them, or for 10 seconds.
	stream := func(from canonical.Position, want int) (canonical.Position, map[string]bool) {
		t.Helper()
		streamCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		seen := map[string]bool{}
		pos, err := conn.StreamChanges(streamCtx, from, func(ch canonical.CanonicalChange) error {
			seen[fmt.Sprint(ch.Values["id"])] = true
			if len(seen) == want {
				time.AfterFunc(time.Second, cancel) // let the commit message arrive
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return pos, seen
	}
	exec("CREATE TABLE w(id int primary key, body text)")
	pos, err := conn.CurrentPosition(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// Two writers: the open transaction commits right after the stream stopped.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO w SELECT g, 'open' FROM generate_series(1, 11) g"); err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO w VALUES (100, 'other writer')")
	pos, seen := stream(pos, 1)
	if !seen["100"] || len(seen) != 1 {
		t.Fatalf("first stream saw %v; want only 100", seen)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if pos, seen = stream(pos, 11); len(seen) < 11 {
		t.Errorf("two writers: the resumed stream delivered %d of 11 rows", len(seen))
	}

	// A value that compresses well is much larger in the message than in the WAL.
	exec("INSERT INTO w SELECT 200, repeat('x', 5000000)")
	pos, seen = stream(pos, 1)
	if !seen["200"] {
		t.Fatalf("large value: saw %v; want 200", seen)
	}
	exec("INSERT INTO w VALUES (201, 'a'), (202, 'b'), (203, 'c')")
	if _, seen = stream(pos, 3); !seen["201"] || !seen["202"] || !seen["203"] {
		t.Errorf("after a large value: the resumed stream delivered %v; want 201, 202 and 203", seen)
	}
}
