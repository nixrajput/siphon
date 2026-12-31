# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [1.0.10]

### Security

- Update `js-yaml` to 3.15.3 in the website.

### Added

- `docs/architecture.md` shows the parts of siphon, how data moves through them, and where to start for a change.

### Changed

- The support links are now GitHub Sponsors, Ko-fi and Buy Me a Coffee.

## [1.0.9]

### Security

- For PostgreSQL with `sslmode` `verify-ca` and no CA file, siphon now also checks the host name. If the connection fails, set `PGSSLROOTCERT` to your CA file.
- Build with Go 1.27.5, which has 6 security fixes. Building siphon from source now needs Go 1.27.5 or newer.

### Changed

- Update the AWS SDK, the terminal UI libraries and most other Go modules.

## [1.0.8]

### Fixed

- `siphon restore` now works for PostgreSQL dumps in local storage, the default. Since 1.0.0 it stopped with "found unexpected block ID" and loaded no rows.
- **Your existing dumps are fine.** If a failed `restore --clean` emptied a target, run the same command again to load the rows of the dump.
- WARNING: `--clean` replaces the tables of the dump. If you added rows to them since the failure, save those rows first.

## [1.0.7]

### Security

- `siphon sync` and `siphon cdc` ask before they overwrite a protected target. A script needs one answer for each protected profile.
- `siphon dumps prune --apply` without `--profile` asks before it deletes the dumps of a protected profile.
- A profile whose `group` is not in `groups` cannot be overwritten or pruned until you correct the group. Commands that only read print a warning.
- The dump and restore tools use the `sslmode` of the profile. `verify-ca` and `verify-full` can now need a CA file, see `docs/CONFIGURATION.md`.
- For PostgreSQL, `PGSSLMODE` still counts for the tools if the profile has `prefer` or no `sslmode`. Every other value of the profile wins.
- An unknown `sslmode` on MySQL or MariaDB stops with an error. Before, it silently meant `prefer`.

### Changed

- **Incremental backups of PostgreSQL are switched off**, because they can lose changes without an error. Treat existing PostgreSQL chains as incomplete, and take a new full backup.
- A restore of an existing PostgreSQL chain still works and prints a warning.
- A full PostgreSQL backup creates nothing on the server. Older versions left `siphon_logical` and `siphon_pub`, which can fill the disk and block `UPDATE` and `DELETE`. `docs/INCREMENTAL.md` says how to remove them.
- `siphon cdc` says which publication and slot it creates on a PostgreSQL source, and what they do to it.
- `siphon profile add` stores every value as you type it. For a reference to a password, use `env:VAR`, not `${VAR}`.
- `password` and `totp_secret` no longer expand `$VAR` without braces. Write `${VAR}` or `env:VAR`.
- A profile name no longer expands variables.
- `PGSSLROOTCERT=system` works with `sslmode` `verify-full`, `prefer` or none. Other values stop with an error.

### Fixed

- Saving the config no longer changes a password that contains `$` or a `${VAR}` reference. **Check your stored passwords:** an earlier version can have damaged them.
- A full backup works on PostgreSQL with the default `wal_level`, and on MySQL and MariaDB without a binlog.
- `siphon cdc` on PostgreSQL no longer skips changes after a restart. If you restarted it with an older version, start it again from a new snapshot, see `docs/CDC.md`.
- The dashboard no longer hangs on a protected profile. It shows the command to run in a terminal.
- A failed PostgreSQL backup shows the message of `pg_dump`.

### Known problems

- Incremental backups of MySQL and MariaDB are experimental. They can miss a change that was written while the full backup ran. For data that matters, make full backups.
- They can also miss changes after a binlog reset or on a replaced server. Take a new full backup first.
- They can stop with "binlog stream ended". siphon then stores nothing.

## [1.0.6]

### Changed

- Scoop installs siphon from the shared bucket `nixrajput/scoop-bucket`. An existing `siphon` bucket continues to work.

## [1.0.5]

### Changed

- Homebrew installs siphon from the shared tap: `brew install nixrajput/tap/siphon`. The separate siphon tap is retired.

## [1.0.4]

### Changed

- Build with Go 1.27.4. Building siphon from source now needs Go 1.27.4 or newer.

## [1.0.3]

### Security

- `siphon profile add` reads the password from `--password-stdin` or a no-echo prompt, and warns when `--password` holds a literal password.

## [1.0.1]

### Security

- Postgres connect errors no longer show part of a password that contains a quote. siphon now sets the password on the parsed config, not in the DSN.
- The MySQL and MariaDB change stream rejects a stored binlog file name that starts with `-`, so the name cannot become a binlog tool option.
- Upgrade Go modules within their majors. This fixes advisories in x/crypto, x/text, OpenTelemetry, klauspost/compress and moby.
- Upgrade the web site to Next.js 16.4.6 and pin every web dependency exactly. `npm audit` reports 0 issues.
- Pin every GitHub Action by commit SHA, pin golangci-lint, GoReleaser and cosign, and verify the MariaDB repo script by SHA-256.
- `SECURITY.md` sends reports to GitHub private advisories and lists 1.0.x as supported.
- `siphon tunnel` passes the bastion after `--`, and MySQL/MariaDB backup and restore reject a database name that starts with `-`.

### Changed

- siphon reads and writes its config with `go.yaml.in/yaml/v3`, the maintained fork of the archived `gopkg.in/yaml.v3`.

## [1.0.0] - 2026-06-26

### Added

- Phase H (distribution) - release tooling + landing/docs site (publishing awaits the `v1.0.0` tag + owner provisioning):
  - **GoReleaser** (`.goreleaser.yaml`, v2): cross-platform builds (linux/darwin/windows × amd64/arm64), tar.gz/zip archives, a SHA-256 `checksums.txt`, and **cosign-keyless** signing of the checksums (GitHub OIDC, no key to manage). The version ldflags match the symbol the Makefile injects, so a released binary's `--version` reports its tag.
  - **Release workflow** (`.github/workflows/release.yml`): triggers on a `v*` tag, pins GoReleaser ~> v2, installs cosign, and grants `contents: write` + `id-token: write`. Tap-push tokens resolve to empty when unset so a first release without taps doesn't error (`skip_upload: auto`).
  - **Homebrew tap + Scoop bucket** blocks publishing to `nixrajput/homebrew-siphon` and `nixrajput/scoop-siphon`.
  - **Install script** (`scripts/install.sh`): POSIX `curl | sh` that detects OS/arch, resolves the latest release, and **verifies the archive's SHA-256 before installing** (refuses on mismatch).
  - **Landing + docs site** (`web/`): a Next.js (App Router) + Tailwind app deployed on Vercel. The docs pages render the repository's own `docs/*.md` at build time (single source of truth). README install section, CHANGELOG, and `web/README.md` (with the owner provisioning checklist) updated.

- Phase G (ops) - **multi-backend secrets** (final G cycle): two new secret-ref backends on the existing resolver seam, so passwords can come from a credential store instead of config.
  - **OS keychain** (`keychain://<account>` or `keychain://<service>/<account>`) via `go-keyring` - macOS Keychain, Windows Credential Manager, Linux Secret Service. No config, no network; short form looks up service `siphon`.
  - **AWS Secrets Manager** (`awssm://<secret-id>`, or `awssm://<secret-id>#<json-key>` to pull one field of a JSON secret) via the AWS SDK, reusing the same credential chain as S3 storage. Off by default; enable with `secrets.awssm: true` (+ optional `awssm_region`).
  - Registered in resolution order `env → keychain → awssm → passthrough`; an unknown scheme still falls through to a literal value. Backends unit-tested via the keyring mock and a faked Secrets Manager client (no real cloud). See [docs/OPS.md](docs/OPS.md#secret-backends). **Phase G (ops pillar) is now complete.**

- Phase G (ops) - **operational suite** (audit, 2FA gating, telemetry, schedule, tunnel):
  - **Audit log** (`internal/audit`): an append-only JSONL trail of destructive ops (backup/restore/sync/prune) recording who/what/when/outcome, via a single `guardedOp` interception seam wired into the verbs. Off by default; enable with the `audit:` config block. The same seam is reused by 2FA gating and telemetry (no per-feature re-wrapping).
  - **2FA / group gating** (`internal/twofactor`): a profile's group can require a typed-name confirmation (`confirm_destructive`) and/or a TOTP code (`require_2fa`) before a destructive op runs. Stdlib RFC 6238 TOTP (HMAC-SHA1, 30s, 6 digits, ±1-step skew), no new dependency; the group's `totp_secret` is a secret-ref. `require_2fa` with no resolvable secret fails closed.
  - **Telemetry** (`internal/telemetry`): opt-in aggregate per-op counts and error tallies, flushed as JSON. Records the op name and outcome only - never profile, actor, target, or data. Off by default (`telemetry:` config block); composed onto the audit seam via `audit.Multi`.
  - **`siphon schedule`**: manage cron-scheduled recurring backups. siphon maintains a delimited, siphon-owned block in the user's crontab that invokes `siphon backup <profile>` - the host cron runs the jobs (no daemon). `schedule add <profile> --cron`, `list`, `remove`.
  - **`siphon tunnel <profile>`**: open a foreground `ssh -L` local-forward to a profile's database through a configured `tunnel.bastion`, using the system ssh client; held open until Ctrl-C.

- Phase G (ops) - **retention & lifecycle** (second G cycle):
  - Chain-aware retention engine in `internal/dumps` (`GroupChains` + `Plan`, pure and DB/clock-free): the catalog is grouped into restorable **chains** (a base plus its incrementals), and retention keeps or prunes each chain as a unit, so an incremental is never orphaned from its base. A chain's age is its newest member, so an actively-appended chain is never pruned mid-life.
  - Three composable policy rules with **union** semantics (a chain is kept if it satisfies any active rule, so adding a rule only ever protects more): `keep_last: N`, `max_age: <duration>`, and grandfather-father-son `gfs: {daily, weekly, monthly}`. An all-zero/omitted policy keeps everything - prune is a no-op unless a rule is explicitly configured.
  - `siphon prune` rewired to the engine: `--profile` scoping, `--keep-last` / `--max-age` / `--gfs-daily|weekly|monthly` flags, dry-run by default with `--apply` to delete. Deletion is leaf-inward (incrementals before base), so an interrupted prune leaves at worst a complete shorter chain. Per-dump failures are collected and reported; the run exits non-zero on any failure but still prunes the rest. Works over any storage backend via the existing `Store.Delete`.
  - New `retention:` config block (`defaults` + per-profile override that replaces the default wholesale; `keep_last`, `max_age`, `gfs`) with fail-fast validation. Resolution precedence: CLI flags > profile > defaults > keep-everything. See [docs/RETENTION.md](docs/RETENTION.md).

- Phase G (ops) - **cloud storage backends** (first G cycle):
  - New `internal/storage` leaf defining a backend-neutral `Store` interface (`Put`/`Get`/`Delete`/`List`/`Stat`, all context-aware) with two implementations: **local** (the previous filesystem layout, now behind the interface - temp-write+rename for atomic publish, keys map verbatim to file names so existing catalogs need no migration) and **s3** (S3 and S3-compatible services like MinIO/R2 via AWS SDK v2; streaming transfer-manager upload that is atomic on completion, path-style for custom endpoints).
  - `internal/dumps.Catalog` refactored to hold a `Store` and address dumps by key (`<id>.dump`, `<id>.meta.json`) instead of filesystem paths; `Path`/`MetaPath`/`Root` removed. Catalog methods (`PutDump`/`OpenDump`/`ReadMeta`/`WriteMeta`/`List`/`Delete`/`ResolveChain`/`PruneDryRun`) are now context-aware. `backup`, `restore`, `verify`, and `dumps` stream through the store; SHA-256 integrity is computed app-side over `envelope ++ body`, so a dump verifies identically whether it lives locally or in S3.
  - New `storage:` config block (`type: local|s3`, `bucket`, `prefix`, `region`, `endpoint`) with fail-fast validation; S3 credentials resolve from the standard AWS chain (never stored in config). See [docs/STORAGE.md](docs/STORAGE.md).
  - A shared `RunStoreSuite` contract test (mirroring Phase D's `RunDriverSuite`) runs against every backend: the local backend runs it as a unit test, and the S3 backend runs it against MinIO via testcontainers under the `integration` tag, so the live object-store path executes in CI. GCS/Azure backends are a fast-follow.

- Phase A skeleton: Go module, Cobra CLI with placeholder subcommands, Bubble Tea TUI placeholder, Driver interface + registry, errs package, config stub, Makefile, golangci-lint with depguard, CI workflow.
- Phase B Postgres walking skeleton: `backup`, `restore`, `sync`, `verify`, `inspect`, `dumps`, and `profile` working end-to-end against PostgreSQL (shelling out to `pg_dump`/`pg_restore`, pgx for inspect), SHA-256 dump checksums with sidecar metadata, named profiles with `env:` secret refs, and POSIX exit-code taxonomy.
- Phase C interactive TUI dashboard: multi-panel Bubble Tea UI (profiles · dumps · jobs) with live job-progress subscription, backup/restore modal forms, an error overlay, and golden snapshot tests.
- Phase D driver-layer hardening:
  - Shared cross-driver test harness `RunDriverSuite` under `internal/driver/_testing/`, giving every driver four contract tests for free (connect/inspect, backup→restore round-trip, cancel propagation, bad-credentials sentinel). The Postgres integration test now runs on it.
  - Capability gating helper: `app.RequireCapability` resolves a profile to its driver and rejects unsupported affordances with a `CodeUser` error. The helper and the `Capabilities` flags are in place; verbs are wired to it only where the gated feature is implemented. Streaming (`NativeStream`) and parallel backup (`Parallel`) are deferred to Phase F, so `sync --stream` / `backup --jobs` are not yet gated - the wiring lands with those features.
  - Connection-probe retry on Postgres `Connect` (3 attempts, exponential backoff) per spec §4.3; the generic `Retry` helper moved to `internal/jobs` to keep the driver layer free of an app-layer import.
  - `docs/DRIVERS.md` contributor guide documenting the driver contract, registration, the test harness, capability flags, and error mapping.
- Phase E MySQL + MariaDB drivers:
  - Shared `internal/driver/_mysqlcommon` package: DSN builder, `mysqldump`/`mariadb-dump` arg builder, fork detection, and a shared `Conn` implementing the full `driver.Conn` contract (Inspect via `information_schema`, Backup by shelling to the dump tool, Restore by piping SQL into the client, sha256 Verify, bounded connect-probe retry). Backup/Restore pass the password via `MYSQL_PWD` and stream through stdout/stdin.
  - `mysql` and `mariadb` drivers as thin wrappers that inject the fork-specific binary names and declare capabilities honestly (`Parallel: false` - the dump tools are single-threaded). Registered via side-effect import in `internal/app/drivers.go`.
  - Integration suites for both engines run on the Phase D `RunDriverSuite` harness via testcontainers (`mysql:8.0`, `mariadb:11`).
  - CI installs the Postgres/MySQL/MariaDB client tools and runs the full integration suite on the Ubuntu runner (where Docker is available); unit tests continue to run on Linux/macOS/Windows.
- Phase F advanced transfer - all four modes work end-to-end (incremental, cross-engine, CDC, bounded streaming); live DB paths are integration-tested in CI. See `docs/INCREMENTAL.md`, `docs/CROSS_ENGINE.md`, `docs/CDC.md`.
  - **Working today:** every dump is prefixed with a 4 KB `SIPH` JSON envelope (type, base/parent IDs, WAL/binlog positions, checksum); `restore` resolves the base→incremental chain and applies it in order, with `--up-to <id>` to stop early (cycle + broken-chain detection). Sync now streams through a bounded `jobs.Stream` (default 64×1 MB) instead of `io.Pipe`, exposing a `FillPercent` backpressure metric and propagating backup failures to the restore side via `CloseErr` (no truncated dump committed as clean).
  - **Incremental backup wired end-to-end (`backup --incremental --base <id>`):** captures a **bounded** change set since the base dump's recorded end position, serialized as engine-neutral JSONL `CanonicalChange` records. Postgres bounds the pgoutput logical-decoding stream by `pg_current_wal_lsn()` captured at backup time; MySQL/MariaDB bound the binlog-tool decode by the current binlog file+offset. The incremental dump's envelope carries this capture's end position so the next incremental resumes exactly there. `restore` replays incremental links via `ApplyChange` (base links still restore natively). Postgres adds an orphan replication-slot sweep (`SweepOrphanSlots`) run before each capture - drops inactive `siphon_*` physical slots while preserving the persistent logical resume slot. `Incremental` capability is now `true` for all three drivers. Live-server behavior is integration-tested in CI (`wal_level=logical`); compile-checked locally.
  - **CDC continuous sync wired end-to-end (`siphon cdc <from> <to>` / `sync --continuous`):** unbounded `ChangeStreamer.StreamChanges` → `CanonicalTransfer.ApplyChange` on the target, with an initial schema+data snapshot→stream handoff on first run (consistent start position captured before the snapshot) and resume-from-saved-position on restart (stable per-(source,target) job ID). Works same-engine and cross-engine (changes are engine-neutral `CanonicalChange`s) and honors `--table` in both the initial snapshot and the streamed changes. Persists the streamer's delivered position on exit (no ahead-of-stream periodic checkpoint, which could resume past un-applied changes after a crash); at-least-once delivery is safe because `ApplyChange` is idempotent (INSERT upsert, UPDATE/DELETE by PK). ctx cancel is the normal clean stop. `CDC` capability is now `true` for all three drivers. Same-engine, cross-engine, and resume paths are integration-tested in CI.
  - **Cross-engine sync wired end-to-end (`sync --cross-engine`, e.g. Postgres → MySQL):** typed schema introspection via `driver.SchemaInspector` (`information_schema`/`pg_catalog`, incl. primary keys) builds a `CanonicalSchema`; the source emits canonical JSONL rows and the target re-creates tables (with primary keys) and inserts them, translating types via `MapToNative` - all with per-engine identifier quoting and parameterized values. Honors `--table`. Unmapped source column types now fail fast with an explicit error instead of silently coercing to `text` (which would corrupt binary/BLOB families). `CrossEngineSource`/`CrossEngineTarget` capabilities are now `true` for all three drivers. Scope is data + table structure + primary keys (secondary indexes, FKs, triggers, views, functions not translated). Integration-tested in CI (Postgres → MySQL); compile-checked locally.
