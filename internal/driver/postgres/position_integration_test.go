//go:build integration

package postgres

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/nixrajput/siphon/internal/driver"
	"github.com/nixrajput/siphon/internal/errs"
)

func connect(t *testing.T, p driver.Profile) *Conn {
	t.Helper()
	db, err := openDB(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return &Conn{db: db, p: p}
}

func TestCurrentPosition_DefaultServer(t *testing.T) {
	prof, cleanup, _ := startPostgres(t)
	defer cleanup()
	if _, err := connect(t, prof).CurrentPosition(context.Background()); !errors.Is(err, errs.ErrNoChangeStream) {
		t.Errorf("wal_level = replica: err = %v; want ErrNoChangeStream", err)
	}
	gone := connect(t, prof)
	_ = gone.db.Close()
	if _, err := gone.CurrentPosition(context.Background()); err == nil || errors.Is(err, errs.ErrNoChangeStream) {
		t.Errorf("closed connection: err = %v; want a plain error", err)
	}
}

func TestCurrentPosition_LogicalServer(t *testing.T) {
	prof, cleanup := startLogicalPostgres(t)
	defer cleanup()
	ctx := context.Background()
	admin := connect(t, prof)
	if _, err := admin.db.ExecContext(ctx, `CREATE ROLE reader LOGIN PASSWORD 'dummy'; GRANT pg_read_all_data TO reader`); err != nil {
		t.Fatal(err)
	}
	reader := prof
	reader.User, reader.Password = "reader", "dummy"
	if _, err := connect(t, reader).CurrentPosition(ctx); !errors.Is(err, errs.ErrNoChangeStream) {
		t.Errorf("user without replication rights: err = %v; want ErrNoChangeStream", err)
	}

	pos, err := admin.CurrentPosition(ctx)
	if err != nil || !strings.Contains(pos.Notice, siphonSlot) {
		t.Fatalf("first backup: notice %q, err %v; want a notice about the slot", pos.Notice, err)
	}
	// The slot exists now, also for a user who could not create it.
	if _, err := connect(t, reader).CurrentPosition(ctx); !errors.Is(err, errs.ErrNoChangeStream) {
		t.Errorf("user without replication rights, slot exists: err = %v; want ErrNoChangeStream", err)
	}
	if again, err := admin.CurrentPosition(ctx); err != nil || again.Notice != "" {
		t.Errorf("second backup: notice %q, err %v; want none", again.Notice, err)
	}

	if err := admin.DropSlot(ctx, siphonSlot); err != nil {
		t.Fatal(err)
	}
	_, err = admin.BackupIncremental(ctx, pos, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "take a new full backup") {
		t.Errorf("incremental after the slot was dropped: err = %v; want a refusal", err)
	}
	var slots int
	if err := admin.db.QueryRowContext(ctx, "SELECT count(*) FROM pg_replication_slots").Scan(&slots); err != nil || slots != 0 {
		t.Errorf("%d slots, err %v; the refusal must not create one", slots, err)
	}
}
