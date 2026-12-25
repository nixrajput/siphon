//go:build integration

package postgres

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/testcontainers/testcontainers-go"
	pgctr "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/nixrajput/siphon/internal/driver"
)

// TestTLS_ToolsHonorSSLMode uses a server with a self-made certificate (the
// snakeoil one in the Debian image). It calls Backup and Restore directly,
// because Connect already refuses this server for verify-full.
func TestTLS_ToolsHonorSSLMode(t *testing.T) {
	ctx := context.Background()
	c, err := pgctr.Run(ctx, "postgres:18",
		pgctr.WithDatabase("test"),
		pgctr.WithUsername("postgres"),
		pgctr.WithPassword("postgres"),
		pgctr.BasicWaitStrategies(),
		testcontainers.WithCmd("postgres", "-c", "ssl=on",
			"-c", "ssl_cert_file=/etc/ssl/certs/ssl-cert-snakeoil.pem",
			"-c", "ssl_key_file=/etc/ssl/private/ssl-cert-snakeoil.key"),
	)
	if err != nil {
		t.Fatalf("start postgres container: %v", err)
	}
	defer func() { _ = c.Terminate(ctx) }()
	host, err := c.Host(ctx)
	if err != nil {
		t.Fatal(err)
	}
	port, err := c.MappedPort(ctx, "5432/tcp")
	if err != nil {
		t.Fatal(err)
	}
	conn := func(mode string) *Conn {
		return &Conn{p: driver.Profile{
			Host: host, Port: int(port.Num()), User: "postgres", Password: "postgres", Database: "test", SSLMode: mode,
		}}
	}

	// Refuse plain text from outside, so that a tool without TLS cannot pass.
	hba := `sed -i 's/^host all all all/hostssl all all all/' "$PGDATA/pg_hba.conf" && kill -HUP 1`
	if code, _, err := c.Exec(ctx, []string{"bash", "-c", hba}); err != nil || code != 0 {
		t.Fatalf("require TLS on the server: exit %d, %v", code, err)
	}

	t.Setenv("HOME", t.TempDir()) // no ~/.postgresql/root.crt
	t.Setenv("PGSSLROOTCERT", "")
	var dump bytes.Buffer
	for _, c := range []struct {
		mode, env string
		ok        bool
	}{
		{"require", "disable", true}, // the profile wins
		{"prefer", "prefer", true},
		{"prefer", "disable", false}, // PGSSLMODE stays in force
		{"prefer", "verify-ca", false},
		{"", "verify-ca", false},
	} {
		t.Setenv("PGSSLMODE", c.env)
		var out bytes.Buffer
		backupErr := conn(c.mode).Backup(ctx, driver.BackupOpts{}, &out)
		if c.ok {
			dump = out
		}
		restoreErr := conn(c.mode).Restore(ctx, driver.RestoreOpts{}, bytes.NewReader(dump.Bytes()))
		if (backupErr == nil) != c.ok || (restoreErr == nil) != c.ok {
			t.Errorf("sslmode %q, PGSSLMODE %q: backup %v, restore %v; want success %v", c.mode, c.env, backupErr, restoreErr, c.ok)
		}
	}
	t.Setenv("PGSSLMODE", "disable")
	for _, mode := range []string{"verify-ca", "verify-full"} {
		err := conn(mode).Backup(ctx, driver.BackupOpts{}, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "certificate") {
			t.Errorf("backup with %s: err = %v; want a certificate error", mode, err)
		}
		if err := conn(mode).Restore(ctx, driver.RestoreOpts{}, bytes.NewReader(dump.Bytes())); err == nil {
			t.Errorf("restore with %s accepted a certificate that nobody trusts", mode)
		}
	}
}
