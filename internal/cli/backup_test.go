package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBackup_Incremental checks what a user sees. Port 1 has no server, so an accepted
// backup fails at the connection.
func TestBackup_Incremental(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SIPHON_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	body := "profiles:\n  pg: {driver: postgres, host: 127.0.0.1, port: 1}\n  my: {driver: mysql, host: 127.0.0.1, port: 1}\n"
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args    []string
		warns   int
		wantErr string
	}{
		{[]string{"backup", "pg", "--incremental", "--base", "x"}, 0, "switched off in this version"},
		{[]string{"backup", "my", "--incremental", "--base", "x"}, 1, "connection failed"},
		{[]string{"backup", "my"}, 0, "connection failed"},
	} {
		var out, errb strings.Builder
		root := NewRoot(&out, &errb)
		root.SetArgs(c.args)
		err := root.Execute()
		if err == nil || !strings.Contains(err.Error(), c.wantErr) {
			t.Errorf("%v: err = %v; want %q", c.args, err, c.wantErr)
		}
		if out.Len() != 0 || strings.Count(errb.String(), "backups are experimental") != c.warns {
			t.Errorf("%v: stdout %q, stderr %q; want %d warnings on stderr only", c.args, out.String(), errb.String(), c.warns)
		}
	}
}
