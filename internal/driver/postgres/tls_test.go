package postgres

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/nixrajput/siphon/internal/driver"
)

// fakeTool puts a shell script named after a client tool first on PATH.
func fakeTool(t *testing.T, name, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// TestBackupAndRestore_PassSSLMode checks what the tools receive: the profile's
// sslmode in the conninfo, which libpq prefers over PGSSLMODE and a service file.
func TestBackupAndRestore_PassSSLMode(t *testing.T) {
	out := filepath.Join(t.TempDir(), "args")
	t.Setenv("ARGS_OUT", out)
	t.Setenv("PGSSLMODE", "disable")
	fakeTool(t, "pg_dump", `echo "$@" > "$ARGS_OUT"`)
	fakeTool(t, "pg_restore", `echo "$@" > "$ARGS_OUT"`)
	c := &Conn{p: driver.Profile{Host: "h", Port: 5432, User: "u", Database: "d", SSLMode: "require"}}
	for name, run := range map[string]func() error{
		"backup":  func() error { return c.Backup(context.Background(), driver.BackupOpts{}, &bytes.Buffer{}) },
		"restore": func() error { return c.Restore(context.Background(), driver.RestoreOpts{}, strings.NewReader("")) },
	} {
		if err := run(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		args, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(args), "sslmode=require") {
			t.Errorf("%s args = %q; want sslmode=require", name, args)
		}
	}
}

// TestToolDSN covers the root certificates. pgx falls back to the system store,
// and libpq uses it only when it is told to.
func TestToolDSN(t *testing.T) {
	const base = "host=h port=5432 user=u dbname=d"
	cases := []struct{ mode, host, rootEnv, want string }{
		{"", "h", "", base},
		{"prefer", "h", "", base}, // PGSSLMODE can ask for more
		{"prefer", "h", "system", base},
		{"disable", "h", "", base + " sslmode=disable"},
		{"require", "h", "", base + " sslmode=require"},
		{"verify-ca", "h", "", base + " sslmode=verify-ca"},
		{"verify-full", "h", "", base + " sslmode=verify-full sslrootcert=system"},
		{"verify-full", "h", "system", base + " sslmode=verify-full"},
		{"verify-full", "/run/pg", "", "host=/run/pg port=5432 user=u dbname=d sslmode=verify-full"},
	}
	for _, c := range cases {
		t.Setenv("HOME", t.TempDir()) // no ~/.postgresql/root.crt
		t.Setenv("APPDATA", t.TempDir())
		t.Setenv("PGSSLROOTCERT", c.rootEnv)
		got := toolDSN(driver.Profile{Host: c.host, Port: 5432, User: "u", Password: "secret", Database: "d", SSLMode: c.mode})
		if got != c.want {
			t.Errorf("sslmode %q, host %q, PGSSLROOTCERT %q: got %q; want %q", c.mode, c.host, c.rootEnv, got, c.want)
		}
	}
}

// The hint about old client tools must not appear on an unrelated failure.
func TestToolFailure_HintOnlyWhenItFits(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("PGSSLROOTCERT", "")
	c := &Conn{p: driver.Profile{Host: "h", Port: 5432, User: "u", Database: "d", SSLMode: "verify-full"}}
	for stderr, want := range map[string]bool{
		`permission denied for table x`:                 false,
		`root certificate file "system" does not exist`: true,
	} {
		script := "echo '" + stderr + "' >&2; exit 1"
		fakeTool(t, "pg_dump", script)
		fakeTool(t, "pg_restore", script)
		for name, err := range map[string]error{
			"backup":  c.Backup(context.Background(), driver.BackupOpts{}, &bytes.Buffer{}),
			"restore": c.Restore(context.Background(), driver.RestoreOpts{}, strings.NewReader("")),
		} {
			if err == nil || strings.Contains(err.Error(), "16 or newer") != want {
				t.Errorf("%s, stderr %q: err = %v; want the hint: %v", name, stderr, err, want)
			}
		}
	}
}

func TestBackup_ReportsWhyTheToolFailed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PGSSLROOTCERT", "")
	fakeTool(t, "pg_dump", `echo 'root certificate file "system" does not exist' >&2; exit 1`)
	c := &Conn{p: driver.Profile{Host: "h", Port: 5432, User: "u", Database: "d", SSLMode: "verify-full"}}
	err := c.Backup(context.Background(), driver.BackupOpts{}, &bytes.Buffer{})
	for _, want := range []string{"does not exist", "16 or newer", "PGSSLROOTCERT"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v; want it to contain %q", err, want)
		}
	}
}

// Go allows one call per process, and `go test -count` repeats a test in the same process.
var setFallbackRoots sync.Once

// TestVerifyCA_WithoutCAFileChecksHostName: anyone can get a certificate from a public CA for a host they own.
func TestVerifyCA_WithoutCAFileChecksHostName(t *testing.T) {
	srv := httptest.NewTLSServer(nil) // its certificate is its own CA and names example.com
	srv.Close()
	// The certificate stands in for the system store, so the real one is never read.
	t.Setenv("GODEBUG", "x509usefallbackroots=1")
	setFallbackRoots.Do(func() {
		roots := x509.NewCertPool()
		roots.AddCert(srv.Certificate())
		x509.SetFallbackRoots(roots)
	})
	t.Setenv("HOME", t.TempDir()) // no ~/.postgresql/root.crt
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("PGSSLROOTCERT", "")
	for host, ok := range map[string]bool{"example.com": true, "db.other.test": false} {
		cfg, err := parseConfig(driver.Profile{Host: host, Port: 5432, User: "u", Database: "d", SSLMode: "verify-ca"})
		if err != nil {
			t.Fatal(err)
		}
		client, server := net.Pipe()
		go func() { _ = tls.Server(server, srv.TLS).Handshake(); _ = server.Close() }()
		err = tls.Client(client, cfg.TLSConfig).Handshake()
		_ = client.Close()
		if (err == nil) != ok {
			t.Errorf("host %s: err = %v; want accepted = %v", host, err, ok)
		}
	}
}
