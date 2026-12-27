package postgres

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/nixrajput/siphon/internal/driver"
)

// TestMain lets a copy of the test binary stand in for pg_restore, so that the test also runs on Windows.
func TestMain(m *testing.M) {
	if out := os.Getenv("FAKE_PG_RESTORE_OUT"); out != "" {
		_, _ = os.Stdin.Seek(0, io.SeekStart) // like pg_restore: move in the input if it is a file
		got, err := io.ReadAll(os.Stdin)
		if err != nil || os.WriteFile(out, got, 0o600) != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestRestore_ToolCannotSeekToTheHeader(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	tool := filepath.Join(dir, "pg_restore")
	if runtime.GOOS == "windows" {
		tool += ".exe"
	}
	if err := os.WriteFile(tool, bin, 0o700); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	t.Setenv("PATH", dir)
	t.Setenv("FAKE_PG_RESTORE_OUT", out)

	const headerSize = 4096
	want := bytes.Repeat([]byte("dump"), 100_000) // more than a pipe holds
	dump := filepath.Join(dir, "x.dump")
	if err := os.WriteFile(dump, append(make([]byte, headerSize), want...), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(dump)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := io.CopyN(io.Discard, f, headerSize); err != nil {
		t.Fatal(err)
	}

	if err := (&Conn{}).Restore(context.Background(), driver.RestoreOpts{}, f); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("pg_restore read %d bytes; want exactly the %d bytes after the header", len(got), len(want))
	}
}

func TestBuildRestoreArgs_Defaults(t *testing.T) {
	got := buildRestoreArgs(
		driver.Profile{Host: "h", Port: 5432, User: "u", Database: "d"},
		driver.RestoreOpts{},
	)
	want := []string{
		"-d", "host=h port=5432 user=u dbname=d",
		"--no-owner", "--no-acl", "--verbose",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v; want %v", got, want)
	}
}

func TestBuildRestoreArgs_CleanAndTables(t *testing.T) {
	got := buildRestoreArgs(
		driver.Profile{Host: "h", Port: 5432, User: "u", Database: "d"},
		driver.RestoreOpts{
			Clean:        true,
			TargetTables: []string{"users", "orders"},
		},
	)
	want := []string{
		"-d", "host=h port=5432 user=u dbname=d",
		"--no-owner", "--no-acl", "--verbose",
		"--clean", "--if-exists",
		"-t", "users", "-t", "orders",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v; want %v", got, want)
	}
}
