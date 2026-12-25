package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/jackc/pglogrepl"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nixrajput/siphon/internal/canonical"
	"github.com/nixrajput/siphon/internal/driver"
	"github.com/nixrajput/siphon/internal/errs"
)

var _ driver.IncrementalBackuper = (*Conn)(nil)
var _ driver.BasePositioner = (*Conn)(nil)

const slotNotice = "created the replication slot " + siphonSlot + " for incremental backups. The server keeps WAL for it, " +
	"which can fill its disk. If you do not use incremental backups or cdc, drop the slot: " +
	"SELECT pg_drop_replication_slot('" + siphonSlot + "'); and see docs/INCREMENTAL.md"

// CurrentPosition records the resume anchor for the first incremental after a
// base backup. app.Backup calls this right after a full backup so the base
// dump's Envelope carries where the first incremental should resume from.
//
// It also ESTABLISHES the logical replication slot if it does not yet exist. A
// logical slot only retains and decodes WAL produced after the slot's own
// creation, so the slot must exist from the recorded anchor forward or the
// first incremental silently captures nothing (it would resume from an LSN the
// slot never retained). When this call creates the slot, the slot's consistent
// point is the correct anchor — it is the exact LSN from which the slot
// guarantees decodable WAL. When the slot already exists it is already
// retaining WAL, so pg_current_wal_lsn() is a safe anchor.
func (c *Conn) CurrentPosition(ctx context.Context) (canonical.Position, error) {
	consistent, err := c.establishLogicalSlot(ctx)
	if err != nil {
		// The server refused, for example without replication rights. Class 57 is a
		// shutdown or a cancel, so it stays a plain error.
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && !strings.HasPrefix(pgErr.Code, "57") {
			err = fmt.Errorf("%w: %w", errs.ErrNoChangeStream, err)
		}
		return canonical.Position{}, err
	}
	if consistent != "" {
		// Slot freshly created: anchor to its consistent point, the boundary
		// from which it retains every subsequent change.
		return canonical.Position{LSN: consistent, Notice: slotNotice}, nil
	}
	if _, err := c.confirmedLSN(ctx); err != nil {
		return canonical.Position{}, err
	}
	var lsn string
	if err := c.db.QueryRowContext(ctx, "SELECT pg_current_wal_lsn()::text").Scan(&lsn); err != nil {
		return canonical.Position{}, &errs.Error{Op: "postgres.current_position", Code: errs.CodeSystem, Cause: err}
	}
	return canonical.Position{LSN: lsn}, nil
}

// confirmedLSN returns the position up to which the slot has given its changes away.
// All databases of a server share the slot name, but a slot serves only one of them.
func (c *Conn) confirmedLSN(ctx context.Context) (pglogrepl.LSN, error) {
	var database, current, confirmed string
	err := c.db.QueryRowContext(ctx,
		`SELECT coalesce(database, ''), current_database(), coalesce(confirmed_flush_lsn::text, '')
		 FROM pg_replication_slots WHERE slot_name = $1`, siphonSlot).Scan(&database, &current, &confirmed)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return 0, &errs.Error{
			Op:    "postgres.slot",
			Code:  errs.CodeUser,
			Cause: errors.New("the replication slot " + siphonSlot + " does not exist, so the server did not keep the changes since the base"),
			Hint:  "take a new full backup and use that as --base",
		}
	case err != nil:
		return 0, &errs.Error{Op: "postgres.slot", Code: errs.CodeSystem, Cause: err}
	case database != current:
		return 0, &errs.Error{
			Op:    "postgres.slot",
			Code:  errs.CodeUser,
			Cause: fmt.Errorf("the replication slot %s belongs to the database %q: %w", siphonSlot, database, errs.ErrNoChangeStream),
			Hint:  "siphon can take incremental backups of only one database per PostgreSQL server",
		}
	}
	lsn, err := pglogrepl.ParseLSN(confirmed)
	if err != nil {
		return 0, &errs.Error{Op: "postgres.slot", Code: errs.CodeSystem, Cause: err}
	}
	return lsn, nil
}

// requireChangesSince fails if the server no longer has every change after since. It
// would send only the newer ones, without an error.
func (c *Conn) requireChangesSince(ctx context.Context, since canonical.Position) error {
	confirmed, err := c.confirmedLSN(ctx)
	if err != nil {
		return err
	}
	base, err := pglogrepl.ParseLSN(since.LSN)
	if err != nil {
		return &errs.Error{Op: "postgres.backup_incremental", Code: errs.CodeUser, Cause: err, Hint: "invalid position in the base dump"}
	}
	if confirmed > base {
		return &errs.Error{
			Op:    "postgres.backup_incremental",
			Code:  errs.CodeUser,
			Cause: errors.New("the base is too old: a later incremental backup or cdc used its changes, and the server no longer has them all"),
			Hint:  "use the newest incremental backup of this database as --base, or take a new full backup",
		}
	}
	return nil
}

// BackupIncremental captures the BOUNDED change set from `since` to the server's
// current end LSN, serializing each CanonicalChange to w as JSONL, and returns
// the end Position reached.
//
// Bounding mechanism: the end LSN is captured up front via pg_current_wal_lsn()
// and passed to the shared pgoutput decode loop as a stop target. The loop
// advances its client position only AFTER decoding+emitting each XLogData
// message, so every change committed at or before the bound is emitted and none
// past it. The stop fires when either the decoded position reaches the bound OR
// a server keepalive reports the server's WAL end has reached it (catch-up:
// pgoutput delivers XLogData before the keepalive covering its LSN, so all
// changes <= the bound are already emitted, and the keepalive's position is
// tracked separately from the decoded position so it cannot truncate capture).
// This reuses StreamChanges' decode machinery rather than streaming raw WAL
// bytes, so the incremental body is engine-neutral JSONL that the restore path
// replays via ApplyChange.
//
// Before streaming, orphaned siphon replication slots are swept (best-effort) to
// keep WAL retention bounded.
//
// This path is exercised against a live wal_level=logical server only in CI (see
// incremental_integration_test.go); it is not validated locally (no Docker here).
func (c *Conn) BackupIncremental(ctx context.Context, since canonical.Position, w io.Writer) (canonical.Position, error) {
	if err := c.requireChangesSince(ctx, since); err != nil {
		return canonical.Position{}, err
	}

	// Best-effort orphan-slot sweep before we (re)use the logical slot. A failure
	// here must not abort the backup, so the count/err is logged-by-return only
	// where the caller surfaces it; here we ignore a sweep error and proceed.
	_, _ = c.SweepOrphanSlots(ctx)

	var endLSNText string
	if err := c.db.QueryRowContext(ctx, "SELECT pg_current_wal_lsn()::text").Scan(&endLSNText); err != nil {
		return canonical.Position{}, &errs.Error{Op: "postgres.backup_incremental", Code: errs.CodeSystem, Cause: err}
	}
	stopLSN, err := pglogrepl.ParseLSN(endLSNText)
	if err != nil {
		return canonical.Position{}, &errs.Error{Op: "postgres.backup_incremental", Code: errs.CodeSystem, Cause: err}
	}

	emit := func(ch canonical.CanonicalChange) error {
		return canonical.WriteJSONL(w, ch)
	}
	end, err := c.streamWithStop(ctx, since, stopLSN, emit)
	if err != nil {
		return end, err
	}
	// Another run can have moved the slot between the first check and the stream.
	return end, c.requireChangesSince(ctx, since)
}

// SweepOrphanSlots drops inactive siphon-owned PHYSICAL base slots and returns
// the count dropped.
//
// Policy: a base backup creates a non-temporary physical slot named
// siphon_<ulid> (see CreateBaseSlot) to pin WAL for a future incremental; that
// slot must be dropped when the chain is sealed. An active such slot is in use by
// a running backup, but an inactive one is orphaned — a normal run drops its own
// slot, so any inactive siphon_<ulid> left behind belongs to a crashed/aborted
// run and is only pinning WAL. We drop every inactive slot matching the prefix,
// EXCEPT the persistent logical CDC slot (siphonSlot), which is the resume anchor
// for change streaming and is legitimately inactive between runs — sweeping it
// would discard the resume position. Each drop is best-effort: a concurrent run
// that re-activates a slot between the scan and the drop makes
// pg_drop_replication_slot fail with "in use", which we skip.
func (c *Conn) SweepOrphanSlots(ctx context.Context) (int, error) {
	rows, err := c.db.QueryContext(ctx,
		`SELECT slot_name FROM pg_replication_slots
		 WHERE slot_type = 'physical'
		   AND slot_name LIKE 'siphon\_%' AND active = false AND slot_name <> $1`, siphonSlot)
	if err != nil {
		return 0, &errs.Error{Op: "postgres.sweep_slots", Code: errs.CodeSystem, Cause: err}
	}
	var names []string
	for rows.Next() {
		var name string
		if scanErr := rows.Scan(&name); scanErr != nil {
			_ = rows.Close()
			return 0, &errs.Error{Op: "postgres.sweep_slots", Code: errs.CodeSystem, Cause: scanErr}
		}
		names = append(names, name)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return 0, &errs.Error{Op: "postgres.sweep_slots", Code: errs.CodeSystem, Cause: err}
	}

	dropped := 0
	for _, name := range names {
		if _, err := c.db.ExecContext(ctx, "SELECT pg_drop_replication_slot($1)", name); err != nil {
			continue // raced with a re-activation, or already gone: skip
		}
		dropped++
	}
	return dropped, nil
}
