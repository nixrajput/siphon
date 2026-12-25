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

	t.Setenv("HOME", t.TempDir()) // no ~/.postgresql/root.crt
	t.Setenv("PGSSLROOTCERT", "")
	t.Setenv("PGSSLMODE", "disable") // the profile must win
	var dump bytes.Buffer
	for _, mode := range []string{"prefer", "require"} {
		dump.Reset()
		if err := conn(mode).Backup(ctx, driver.BackupOpts{}, &dump); err != nil {
			t.Errorf("backup with %s: %v", mode, err)
		}
		if err := conn(mode).Restore(ctx, driver.RestoreOpts{}, bytes.NewReader(dump.Bytes())); err != nil {
			t.Errorf("restore with %s: %v", mode, err)
		}
	}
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
