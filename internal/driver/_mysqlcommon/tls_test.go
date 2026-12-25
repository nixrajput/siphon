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
				fakeTool(t, tool, `printf '%s\n' "$@" > "$ARGS_OUT"`)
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
		fakeTool(t, "mysqldump", `echo "`+stderr+`" >&2; exit 2`)
		err := BackupWith(context.Background(), "mysqldump", p, driver.BackupOpts{}, io.Discard)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v; want it to contain %q", err, want)
		}
	}
	// A statement error can quote row data.
	fakeTool(t, "mysql", `echo "ERROR 1064 (42000) at line 9: near 'ssl row data'" >&2; exit 1`)
	err := RestoreWith(context.Background(), "mysql", p, driver.RestoreOpts{}, strings.NewReader(""))
	if err == nil || strings.Contains(err.Error(), "row data") {
		t.Errorf("err = %v; want an error without the statement", err)
	}
}
