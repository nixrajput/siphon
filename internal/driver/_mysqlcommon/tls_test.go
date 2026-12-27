package mysqlcommon

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nixrajput/siphon/internal/driver"
)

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

// TestTools_ReceiveSSLMode checks the arguments that each dump and client tool gets.
func TestTools_ReceiveSSLMode(t *testing.T) {
	out := filepath.Join(t.TempDir(), "args")
	t.Setenv("ARGS_OUT", out)
	verify := []string{"--ssl", "--ssl-verify-server-cert"}
	cases := map[string]map[string][]string{
		"mysqldump": {
			"": nil, "prefer": nil, "disable": nil,
			"require":     {"--ssl-mode=REQUIRED"},
			"verify-ca":   {"--ssl-mode=VERIFY_CA"},
			"verify-full": {"--ssl-mode=VERIFY_IDENTITY"},
		},
		"mariadb-dump": {
			"": nil, "prefer": nil, "disable": {"--skip-ssl"},
			"require": verify, "verify-ca": verify, "verify-full": verify,
		},
	}
	clients := map[string]string{"mysqldump": "mysql", "mariadb-dump": "mariadb"}
	for dumpTool, modes := range cases {
		for mode, want := range modes {
			p := driver.Profile{Host: "h", Port: 3306, User: "u", Database: "d", SSLMode: mode}
			for tool, run := range map[string]func() error{
				dumpTool: func() error {
					return BackupWith(context.Background(), dumpTool, p, driver.BackupOpts{}, io.Discard)
				},
				clients[dumpTool]: func() error {
					return RestoreWith(context.Background(), clients[dumpTool], p, driver.RestoreOpts{}, strings.NewReader(""))
				},
			} {
				fakeTool(t, tool, `if [ "$1" = --version ]; then echo "$0  Ver 8.0.46-0ubuntu1 for Linux on x86_64 ((Ubuntu))"; exit; fi
printf '%s\n' "$@" > "$ARGS_OUT"`)
				if err := run(); err != nil {
					t.Fatalf("%s: %v", tool, err)
				}
				b, err := os.ReadFile(out)
				if err != nil {
					t.Fatal(err)
				}
				var got []string
				for _, a := range strings.Fields(string(b)) {
					if strings.Contains(a, "ssl") {
						got = append(got, a)
					}
				}
				if !slices.Equal(got, want) {
					t.Errorf("%s with sslmode %q got TLS flags %q; want %q", tool, mode, got, want)
				}
			}
		}
	}
}

func TestTools_ReportTLSFailure(t *testing.T) {
	p := driver.Profile{Host: "h", Port: 3306, User: "u", Database: "d", SSLMode: "verify-full"}
	for stderr, want := range map[string]string{
		"SSL connection error: CA certificate is required if ssl-mode is VERIFY_CA": "set ssl-ca",
		"unknown variable 'ssl-mode=VERIFY_IDENTITY'":                               "unknown variable",
	} {
		fakeTool(t, "mysqldump", `[ "$1" = --version ] && echo "mysqldump  Ver 9.5.0 for macos26.1 on arm64 (Homebrew)" && exit
echo "`+stderr+`" >&2; exit 2`)
		err := BackupWith(context.Background(), "mysqldump", p, driver.BackupOpts{}, io.Discard)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v; want it to contain %q", err, want)
		}
	}
	// A statement error can quote row data.
	p.SSLMode = "prefer"
	fakeTool(t, "mysql", `echo "ERROR 1064 (42000) at line 9: near 'ssl row data'" >&2; exit 1`)
	err := RestoreWith(context.Background(), "mysql", p, driver.RestoreOpts{}, strings.NewReader(""))
	if err == nil || strings.Contains(err.Error(), "row data") {
		t.Errorf("err = %v; want an error without the statement", err)
	}
}

// Debian installs MariaDB's tools under the MySQL names. They reject --ssl-mode.
func TestTools_MariaDBUnderMySQLName(t *testing.T) {
	out := filepath.Join(t.TempDir(), "args")
	t.Setenv("ARGS_OUT", out)
	for _, version := range []string{
		"mysqldump from 11.8.3-MariaDB, client 10.19 for debian-linux-gnu (x86_64)",
		"mysqldump  Ver 10.19 Distrib 10.11.14-MariaDB, for debian-linux-gnu (x86_64)",
	} {
		fakeTool(t, "mysqldump", `[ "$1" = --version ] && echo "`+version+`" && exit
echo "$@" > "$ARGS_OUT"`)
		p := driver.Profile{Host: "h", Port: 3306, User: "u", Database: "d", SSLMode: "require"}
		if err := BackupWith(context.Background(), "mysqldump", p, driver.BackupOpts{}, io.Discard); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		if got := string(b); !strings.HasPrefix(got, "--ssl --ssl-verify-server-cert ") {
			t.Errorf("args = %q; want the MariaDB flags", got)
		}
	}
	for _, script := range []string{`exit 1`, `[ "$1" = --version ] && echo "something else"`} {
		fakeTool(t, "mysqldump", script)
		p := driver.Profile{Host: "h", Port: 3306, User: "u", Database: "d", SSLMode: "verify-full"}
		err := BackupWith(context.Background(), "mysqldump", p, driver.BackupOpts{}, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "driver: mariadb") {
			t.Errorf("err = %v; want one that names driver: mariadb", err)
		}
	}
}

// A typing error must not turn into "prefer".
func TestNewConn_RejectsUnknownSSLMode(t *testing.T) {
	p := driver.Profile{Host: "127.0.0.1", Port: 1, User: "u", Database: "d", SSLMode: "verify_full"}
	_, err := NewConn(context.Background(), p, "mysqldump", "mysql", "mysqlbinlog", "mysql.connect", "mysql")
	if err == nil || !strings.Contains(err.Error(), `"verify_full"`) || !strings.Contains(err.Error(), "verify-full") {
		t.Errorf("err = %v; want one that names the value and the valid ones", err)
	}
}
