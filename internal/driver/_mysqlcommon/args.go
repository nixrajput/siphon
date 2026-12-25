package mysqlcommon

import (
	"context"
	"errors"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"github.com/nixrajput/siphon/internal/driver"
	"github.com/nixrajput/siphon/internal/errs"
)

// BuildDumpArgs assembles the mysqldump argument vector for a backup. The
// binary name itself is supplied by the caller (mysqldump vs mariadb-dump).
func BuildDumpArgs(p driver.Profile, opt driver.BackupOpts) []string {
	args := []string{
		"-h", p.Host,
		"-P", strconv.Itoa(p.Port),
		"-u", p.User,
		"--single-transaction",
		"--routines",
		"--triggers",
		"--events",
		"--no-tablespaces",
		"--skip-comments",
		p.Database,
	}
	if opt.SchemaOnly {
		args = append(args, "--no-data")
	}
	if opt.DataOnly {
		args = append(args, "--no-create-info")
	}
	args = append(args, opt.IncludeTables...)
	for _, t := range opt.ExcludeTables {
		args = append(args, "--ignore-table="+p.Database+"."+t)
	}
	return args
}

// BuildRestoreArgs assembles the mysql client argument vector for a restore.
// The dump file is authoritative for shape; the restore client just pipes it
// in. Clean is a no-op here because mysqldump output already emits
// DROP TABLE IF EXISTS / CREATE TABLE, making the restore idempotent.
func BuildRestoreArgs(p driver.Profile, _ driver.RestoreOpts) []string {
	return []string{
		"-h", p.Host,
		"-P", strconv.Itoa(p.Port),
		"-u", p.User,
		"--default-character-set=utf8mb4",
		p.Database,
	}
}

var mysqlVersion = regexp.MustCompile(`\bVer \d`)

// flagStyle returns the tool name whose TLS flags binary understands. Debian installs
// MariaDB's tools under the MySQL names, and only --version tells them apart.
func flagStyle(ctx context.Context, op, binary, sslMode string) (string, error) {
	switch sslMode {
	case "require", "verify-ca", "verify-full":
	default:
		return binary, nil // sslArgs passes no flag that MariaDB's tool rejects
	}
	if !strings.HasPrefix(binary, "mysql") {
		return binary, nil
	}
	out, err := exec.CommandContext(ctx, binary, "--version").CombinedOutput()
	switch {
	case errors.Is(err, exec.ErrNotFound) || ctx.Err() != nil:
		return "", toolErr(binary, op, err)
	case strings.Contains(string(out), "MariaDB"):
		return "mariadb", nil
	case err == nil && mysqlVersion.Match(out):
		return binary, nil
	}
	return "", &errs.Error{
		Op:    op,
		Code:  errs.CodeUser,
		Cause: errors.New("cannot tell if " + binary + " is the MySQL or the MariaDB tool, and sslmode " + sslMode + " needs different flags for each"),
		Hint:  "if your client tools are from MariaDB, set driver: mariadb in the profile",
	}
}

// sslArgs maps Profile.SSLMode to the TLS flags of each fork's tools. MySQL uses
// --ssl-mode=<level>, and MariaDB uses --ssl / --skip-ssl.
func sslArgs(sslMode, binary string) []string {
	switch binary {
	case "mysqlbinlog", "mysqldump", "mysql":
		var level string
		switch sslMode {
		case "require":
			level = "REQUIRED"
		case "verify-ca":
			level = "VERIFY_CA"
		case "verify-full":
			level = "VERIFY_IDENTITY"
		default:
			// MariaDB's tool can have the name mysqldump (see flagStyle) and rejects --ssl-mode.
			// The tool's own default is PREFERRED, so leaving the flag out weakens nothing.
			if binary != "mysqlbinlog" {
				return nil
			}
			level = "PREFERRED"
			if sslMode == "disable" {
				level = "DISABLED"
			}
		}
		return []string{"--ssl-mode=" + level}
	case "mariadb-binlog", "mariadb-dump", "mariadb":
		switch sslMode {
		case "require", "verify-ca", "verify-full":
			// --ssl alone falls back to plain text before MariaDB 11.4. siphon's own
			// connection also verifies the certificate for all three modes (see tlsParam).
			return []string{"--ssl", "--ssl-verify-server-cert"}
		case "disable":
			return []string{"--skip-ssl"}
		}
	}
	return nil // PREFERRED/empty: omit, use the tool's default
}
