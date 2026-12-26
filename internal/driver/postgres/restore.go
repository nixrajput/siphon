package postgres

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"

	"github.com/nixrajput/siphon/internal/driver"
)

func (c *Conn) Restore(ctx context.Context, opt driver.RestoreOpts, r io.Reader) error {
	args := buildRestoreArgs(c.p, opt)
	cmd := exec.CommandContext(ctx, "pg_restore", args...)
	cmd.Env = append(os.Environ(), "PGPASSWORD="+c.p.Password)
	// Always a pipe: in a file, pg_restore seeks to offsets that do not count siphon's header.
	cmd.Stdin = struct{ io.Reader }{r}
	var stderr bytes.Buffer
	cmd.Stderr = io.MultiWriter(os.Stderr, &stderr) // surface pg_restore diagnostics directly; Phase F captures these for structured progress

	if err := cmd.Run(); err != nil {
		return toolMissingOrSystemErr("postgres.restore", err, oldToolHint(stderr.String()))
	}
	return nil
}

func buildRestoreArgs(p driver.Profile, opt driver.RestoreOpts) []string {
	args := []string{
		"-d", toolDSN(p),
		"--no-owner", "--no-acl",
		"--verbose",
	}
	if opt.Clean {
		args = append(args, "--clean", "--if-exists")
	}
	if opt.SchemaOnly {
		args = append(args, "--schema-only")
	}
	if opt.DataOnly {
		args = append(args, "--data-only")
	}
	for _, t := range opt.TargetTables {
		args = append(args, "-t", t)
	}
	return args
}
