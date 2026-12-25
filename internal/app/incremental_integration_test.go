//go:build integration

package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/nixrajput/siphon/internal/dumps"
	"github.com/nixrajput/siphon/internal/jobs"
)

// brokenStore fails to store a dump while broken is set.
type brokenStore struct {
	*recordingStore
	broken bool
}

func (s *brokenStore) Put(ctx context.Context, key string, r io.Reader) error {
	if s.broken {
		return errors.New("disk full")
	}
	return s.recordingStore.Put(ctx, key, r)
}

// TestIncremental_NeverMissesAChange takes incrementals on every kind of base and
// restores each one. A base whose changes the server no longer has must be refused.
func TestIncremental_NeverMissesAChange(t *testing.T) {
	// The restore needs a server as new as pg_restore, see startPostgres in the driver tests.
	host, port, cleanup := startLogicalPGImage(t, "postgres:18-alpine")
	defer cleanup()
	db := openPG(t, host, port)
	defer func() { _ = db.Close() }()
	exec := func(q string) {
		t.Helper()
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec("CREATE TABLE w(id int primary key)")
	exec("CREATE DATABASE dst")
	exec("CREATE DATABASE other")

	src, dst, other := pgProfile(host, port), pgProfile(host, port), pgProfile(host, port)
	dst.Database, other.Database = "dst", "other"
	deps := cdcDeps(t, src, dst)
	if err := deps.Profiles.Add("other", other); err != nil {
		t.Fatal(err)
	}
	store := &brokenStore{recordingStore: newRecordingStore()}
	deps.Dumps = dumps.New(store)

	run := func(ch <-chan jobs.Event, _ string, err error) (warning string, _ error) {
		if err != nil {
			return "", err
		}
		for e := range ch {
			if e.Phase == jobs.PhaseWarn {
				warning = e.Message
			}
			if e.Err != nil {
				err = e.Err
			}
		}
		return warning, err
	}
	next := 0
	insert := func() {
		next++
		exec(fmt.Sprintf("INSERT INTO w VALUES (%d)", next))
	}
	backup := func(base string) (string, error) {
		_, err := run(Backup(context.Background(), deps, BackupOpts{Profile: "src", Incremental: base != "", BaseID: base}))
		if err != nil {
			return "", err
		}
		all, err := deps.Dumps.List(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return all[0].ID, nil
	}
	mustBackup := func(what, base string) string {
		t.Helper()
		id, err := backup(base)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		return id
	}
	dstConn := openPGDatabase(t, host, port, "dst")
	defer func() { _ = dstConn.Close() }()
	checkRows := func(what, id string) {
		t.Helper()
		if _, err := run(Restore(context.Background(), deps, RestoreOpts{Profile: "dst", DumpID: id, Clean: true})); err != nil {
			t.Fatalf("%s: restore: %v", what, err)
		}
		var got int
		if err := dstConn.QueryRow("SELECT count(*) FROM w").Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != next {
			t.Errorf("%s: the restore has %d of %d rows", what, got, next)
		}
	}

	insert()
	a := mustBackup("full A", "")
	insert()
	mustBackup("first incremental on A", a)
	insert()
	a2 := mustBackup("second incremental on A", a)
	checkRows("second incremental on A", a2)
	insert()
	a3 := mustBackup("incremental on the incremental before it", a2)
	checkRows("incremental on the incremental before it", a3)

	b := mustBackup("full B", "")
	insert()
	b1 := mustBackup("incremental on B", b)
	checkRows("incremental on B", b1)
	insert()
	count := len(store.objects)
	if id, err := backup(a); err == nil {
		t.Error("an incremental on A was accepted after the slot moved past A")
		checkRows("incremental on A, after B", id)
	} else if !strings.Contains(err.Error(), "newest incremental") || !strings.Contains(err.Error(), "full backup") {
		t.Errorf("refusal = %v; want one that names what works", err)
	} else if len(store.objects) != count {
		t.Error("the refused incremental stored something")
	}
	b2 := mustBackup("newest incremental as the base", b1)
	checkRows("newest incremental as the base", b2)

	// A run that captured the changes but could not store them must not use them up.
	insert()
	store.broken = true
	if _, err := backup(b2); err == nil {
		t.Fatal("the store did not fail")
	}
	store.broken = false
	b3 := mustBackup("retry after a failed store", b2)
	checkRows("retry after a failed store", b3)

	// The slot belongs to one database of the server.
	warning, err := run(Backup(context.Background(), deps, BackupOpts{Profile: "other"}))
	if err != nil || !strings.Contains(warning, "cannot be the base") || !strings.Contains(warning, `"test"`) {
		t.Errorf("full backup of a second database: err = %v, warning = %q", err, warning)
	}
}
