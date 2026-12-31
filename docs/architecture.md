# Architecture

This page shows contributors the parts of siphon and where to start for a common change.

## Overview

siphon is one Go binary. For a full dump or a restore, it starts the client tools of the database, for example `pg_dump` and `pg_restore`.

```mermaid
flowchart TD
    CLI["internal/cli<br/>commands"] --> APP
    TUI["internal/tui<br/>dashboard"] --> APP
    APP["internal/app<br/>backup, restore, sync, cdc"] --> JOBS["internal/jobs<br/>runs the work, sends events"]
    APP --> DRV["internal/driver<br/>postgres, mysql, mariadb"]
    APP --> DUMPS["internal/dumps<br/>catalog of dumps"]
    APP --> PROF["internal/profile<br/>named connections"]
    DRV --> TOOLS["client tools and<br/>database server"]
    DUMPS --> STORE["internal/storage<br/>local folder or S3"]
    PROF --> CONF["internal/config and<br/>internal/secrets"]
```

## Folders

| Folder | What it holds |
| --- | --- |
| `cmd/siphon` | The entry point. It only calls `internal/cli`. |
| `internal/cli` | The commands. `buildDeps` in `root.go` connects all parts. |
| `internal/tui` | The dashboard. It opens when you run `siphon` without a command. |
| `internal/app` | The main operations, such as backup, restore and sync. The commands use them, and the dashboard uses backup and restore. |
| `internal/driver` | The driver contract, the registry and one package per engine. |
| `internal/canonical` | Tables, rows and changes in a form that is the same for all engines (the canonical form). |
| `internal/dumps` | The catalog, the dump header, backup chains and retention. |
| `internal/storage` | The places where dumps can live. |
| `internal/config`, `internal/profile`, `internal/secrets` | The config file, the named connections and the lookup of secrets. |
| `internal/jobs` | The job runner, its events, retries and the memory buffer for a sync. |
| `internal/audit`, `internal/telemetry`, `internal/twofactor`, `internal/schedule` | The features in [OPS.md](OPS.md). |
| `internal/errs` | The error type and the exit codes. |
| `web` | The website. It renders files from `docs/`. |

The linter rule `depguard` in `.golangci.yml` guards the layers. The commands must not import a driver. A driver must not import the commands, the dashboard or `internal/app`.

## How an operation runs

Backup, restore and sync start the same way:

1. The command calls a function in `internal/app`. The dashboard does the same for a backup or a restore.
2. The function resolves the profile and its secrets, and gets the driver by name.
3. `guardedOp` asks the gate for each profile that the operation touches. A group in the config can demand a typed name or a 2FA code. The dashboard cannot ask for these, so it refuses such an operation. Then `guardedOp` opens an audit record, if the audit log is on.
4. The work runs as a job. It sends events, and the command prints them.

### Dump

1. The driver connects. For a full dump it starts the dump tool. For an incremental dump it reads the changes since the base dump. The output goes to a temporary file.
2. siphon puts a header of 4 KB before the dump. The header names the engine and the type of the dump.
3. The header and the dump go to the storage in one stream. siphon computes a SHA-256 checksum on the way.
4. siphon writes the metadata file last. The catalog lists dumps by their metadata, so an unfinished dump is not in the list.

### Restore

1. Before the gate asks, the catalog finds the chain of the dump. A full backup is a chain with one dump.
2. For each dump, siphon reads the header and compares its engine with the engine of the target.
3. A full dump goes as a stream to the restore tool of the driver. The changes of an incremental dump are applied one by one.

### Sync

- **Same engine:** the source driver writes a dump into a memory buffer, and the target driver restores from it at the same time. This makes no file and no catalog entry.
- **`--cross-engine`:** the source sends its tables and rows in the canonical form, as JSON lines. The target creates its own tables from them. See [CROSS_ENGINE.md](CROSS_ENGINE.md).
- **`siphon cdc` or `--continuous`:** the first run copies the data, then siphon follows the changes of the source. A state file keeps the position for the next start. See [CDC.md](CDC.md).

## Drivers

Each driver implements two interfaces from `internal/driver/driver.go`. `Driver` names the engine, lists its capabilities and connects. `Conn` is one open connection that can dump and restore. Cross-engine sync, CDC and incremental backup use extra interfaces in the same file.

A driver registers itself in `init()`, and `internal/app/drivers.go` imports each driver package. MySQL and MariaDB share the code in `internal/driver/_mysqlcommon`.

`go test ./...` skips folders that start with `_`. Use `make test`, which names that package too.

## Where data lives

| Data | Default place | How to change it |
| --- | --- | --- |
| Config file | `~/.config/siphon/config.yaml`, on Windows `%APPDATA%\siphon\config.yaml` | `SIPHON_CONFIG_HOME` or `XDG_CONFIG_HOME` |
| Dumps | `~/.local/share/siphon/dumps` | `defaults.dump_dir`, or `storage` for S3 |
| CDC position | `~/.local/state/siphon/cdc` | `SIPHON_STATE_HOME` or `XDG_STATE_HOME` |

Each dump has two objects: `<id>.dump` and `<id>.meta.json`. The names are the same in a local folder and in S3. See [CONFIGURATION.md](CONFIGURATION.md) and [STORAGE.md](STORAGE.md).

## How a release is made

1. A pull request raises `VERSION`, and it is merged into `main`.
2. CI runs lint, and tests on Linux, macOS and Windows. Then the job `Tag new version` in `ci.yml` creates the tag and starts `release.yml` on it.
3. `release.yml` runs lint and the unit tests again. If the environment `release-packages` has a reviewer, the release waits for one approval.
4. GoReleaser builds the binaries, signs the checksums and publishes the GitHub release. It also updates the Homebrew tap and the Scoop bucket.

[CONTRIBUTING.md](../CONTRIBUTING.md) has the full steps and says what to do if a release fails.

## Where to start

| Change | Start here |
| --- | --- |
| New database engine | [DRIVERS.md](DRIVERS.md), then `internal/app/drivers.go` |
| New command or flag | `internal/cli`, and `internal/app` for the work behind it |
| New dashboard panel or form | `internal/tui/panels` or `internal/tui/modals` |
| New storage type | `internal/storage/store.go`, then `StorageConfig` in `internal/config/config.go` and `buildStore` in `internal/cli/root.go`. Run the shared tests in `internal/storage/suite.go`. |
| New config field | `internal/config/config.go` and [CONFIGURATION.md](CONFIGURATION.md) |
| New column type for cross-engine sync | `internal/canonical/canonical.go`, and `inspect_schema.go` in `internal/driver/postgres` and `internal/driver/_mysqlcommon` |
| New page on the website | A file in `docs/` and an entry in `NAV` in `web/lib/docs.ts` |
