//go:build integration

package app

import (
	"context"
	"testing"

	"github.com/nixrajput/siphon/internal/jobs"
)

// TestPostgres_RestoreCleanFromLocalStorage restores from a dump file on disk, where siphon's header is in
// front of the dump, into a target that already has rows.
func TestPostgres_RestoreCleanFromLocalStorage(t *testing.T) {
	t.Setenv("SIPHON_STATE_HOME", t.TempDir())
	host, port, cleanup := startLogicalPGImage(t, "postgres:18-alpine")
	defer cleanup()
	srcDB, dstDB := openPG(t, host, port), openPGDatabase(t, host, port, "dst")
	defer func() { _, _ = srcDB.Close(), dstDB.Close() }()
	if _, err := srcDB.Exec("CREATE DATABASE dst"); err != nil {
		t.Fatal(err)
	}
	const seed = `CREATE TABLE a(id int PRIMARY KEY, x text); CREATE TABLE b(id int PRIMARY KEY, x text);`
	if _, err := srcDB.Exec(seed + `INSERT INTO a SELECT n, 'new' FROM generate_series(1, 5) n; INSERT INTO b SELECT * FROM a`); err != nil {
		t.Fatal(err)
	}
	if _, err := dstDB.Exec(seed + `INSERT INTO a VALUES (77, 'old')`); err != nil {
		t.Fatal(err)
	}
	src, dst := pgProfile(host, port), pgProfile(host, port)
	dst.Database = "dst"
	deps := cdcDeps(t, src, dst)
	wait := func(ch <-chan jobs.Event, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		for e := range ch {
			if e.Err != nil {
				t.Fatal(e.Err)
			}
		}
	}

	ctx := context.Background()
	ch, _, err := Backup(ctx, deps, BackupOpts{Profile: "src"})
	wait(ch, err)
	entries, err := deps.Dumps.List(ctx)
	if err != nil || len(entries) != 1 {
		t.Fatalf("got %d dumps, err %v; want 1", len(entries), err)
	}
	ch, _, err = Restore(ctx, deps, RestoreOpts{Profile: "dst", DumpID: entries[0].ID, Clean: true})
	wait(ch, err)

	var a, b int
	if err := dstDB.QueryRow(`SELECT (SELECT count(*) FROM a WHERE x = 'new'), (SELECT count(*) FROM b WHERE x = 'new')`).Scan(&a, &b); err != nil {
		t.Fatal(err)
	}
	if a != 5 || b != 5 {
		t.Errorf("the target has %d and %d restored rows; want 5 and 5", a, b)
	}
}
