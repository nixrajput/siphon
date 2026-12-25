package cli

import (
	"strings"
	"testing"
)

func TestBackup_IncrementalWarnsOnStderr(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SIPHON_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	const warning = "incremental backups are experimental"
	for _, c := range []struct {
		args []string
		want int
	}{
		{[]string{"backup", "ghost", "--incremental", "--base", "x"}, 1},
		{[]string{"backup", "ghost"}, 0},
	} {
		var out, errb strings.Builder
		root := NewRoot(&out, &errb)
		root.SetArgs(c.args)
		err := root.Execute()
		if err == nil || !strings.Contains(err.Error(), "profile not found") {
			t.Errorf("%v: err = %v; the warning must not change the result", c.args, err)
		}
		if out.Len() != 0 || strings.Count(errb.String(), warning) != c.want {
			t.Errorf("%v: stdout %q, stderr %q; want %d warnings on stderr only", c.args, out.String(), errb.String(), c.want)
		}
	}
}
