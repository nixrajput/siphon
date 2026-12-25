package mysqlcommon

import (
	"strconv"

	"github.com/nixrajput/siphon/internal/driver"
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
			// Some systems install MariaDB's tool as mysqldump, and it rejects --ssl-mode.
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
