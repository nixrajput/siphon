# Incremental backups

Incremental backups capture only what changed since an earlier dump, so a chain
of small incrementals can stand in for repeated full dumps. siphon records the
relationship between dumps in the **dump envelope** (a 4 KB JSON header
prepended to every dump) and reconstructs the full picture at restore time by
walking the base → incremental chain.

> **Switched off for PostgreSQL.** In this version, `backup --incremental` on a PostgreSQL
> profile stops with an error, because it can lose changes. Make full backups instead.
>
> **Experimental for MySQL and MariaDB.** An incremental backup can miss a change that was
> written while the full backup ran. For data that matters, make full backups. See
> [Known problems](#known-problems).

## Table of contents

- [PostgreSQL: chains and leftovers of older versions](#postgresql-chains-and-leftovers-of-older-versions)
- [Known problems](#known-problems)
- [How it works](#how-it-works)
- [The CLI surface](#the-cli-surface)
- [Status](#status)
- [Examples](#examples)
- [Prepare the server](#prepare-the-server)
- [Limitations and runtime gates](#limitations-and-runtime-gates)

## PostgreSQL: chains and leftovers of older versions

**Existing chains.** Every incremental chain that siphon 1.0.6 or older made from a
PostgreSQL database can lack changes, also if each command reported success. `restore`
still works for such a chain and prints a warning. Take a new full backup.

**Leftovers on the server.** With `wal_level = logical`, older versions created two objects
in the source database and never removed them:

- The replication slot `siphon_logical`. PostgreSQL keeps WAL for it, which can fill the
  disk of the server.
- The publication `siphon_pub`. While it exists, PostgreSQL refuses `UPDATE` and `DELETE`
  on every table that has no primary key or replica identity. A restore of a dump copies
  the publication, so look in restored databases too.

To look for them, run this in each database that siphon backed up or restored into:

```sql
SELECT slot_name, database, active FROM pg_replication_slots WHERE slot_name = 'siphon_logical';
SELECT pubname FROM pg_publication WHERE pubname = 'siphon_pub';
```

`siphon cdc` uses the same two objects. If you do not use `siphon cdc` on this database,
remove them. Run this in the database that the first query names:

```sql
SELECT pg_drop_replication_slot(slot_name) FROM pg_replication_slots
WHERE slot_name = 'siphon_logical' AND database = current_database();
DROP PUBLICATION IF EXISTS siphon_pub;
```

In a restored database, only the last statement is necessary. siphon never removes these
objects itself. A full backup no longer creates them.

## Known problems

These concern MySQL and MariaDB.

- **Changes during the full backup.** A change that is written while the full backup runs
  is in neither the full dump nor the incremental backups after it. siphon reports no
  error.
- **A server that was reset or replaced.** siphon does not notice that
  the binlog belongs to another history. The binlog tool usually stops with an error, but
  it can also continue and miss changes. Take a new full backup after a reset or a
  failover.
- **"binlog stream ended before reaching the requested stop position".**
  The incremental backup stops with this error if nothing new is written to the server
  while it runs. siphon stores nothing, so no data is lost. Make a full backup instead.

## How it works

Every dump carries an envelope (`internal/dumps/envelope.go`) with a `type`
(`base` or `incremental`), a `base_id`/`parent_id`, and engine-specific resume
coordinates: `binlog_file` + `binlog_start`/`binlog_end` for MySQL/MariaDB, and
`wal_start`/`wal_end` in the PostgreSQL dumps of older versions.

`Catalog.ResolveChain` (`internal/dumps/chain.go`) walks `parent_id` backwards
from a target dump to its base, detecting cycles and broken chains rather than
looping or silently truncating. `Restore` then applies the resolved chain in
order, base first (`internal/app/restore.go`). A plain, non-incremental dump
resolves to a single-element chain, so the same restore path serves both.

An incremental backup is a **bounded change capture**: starting from the base
dump's recorded end position, siphon streams the row changes that committed since
then up to a fixed end position captured at backup time, and serializes each as a
JSONL `CanonicalChange` (insert/update/delete with primary key + post-image). The
incremental dump body is therefore engine-neutral change records, not raw
WAL/binlog bytes. At restore time those changes are **replayed** via
`ApplyChange` rather than fed to the native restore tool — base links restore
natively, incremental links replay change records.

### Where the first incremental resumes from

`backup --incremental --base <id>` reads the base dump's envelope for its end
position (`basePosition()` in `internal/app/backup.go`). For this to be correct
when `--base` points at a **full** dump, that full backup must record where the
engine's change stream stood as of the dump. Every full backup of MySQL and MariaDB
therefore captures the current binlog file and offset immediately after the dump completes
(via `driver.BasePositioner.CurrentPosition`) and stamps it into the base
envelope (`BinlogFile`+`BinlogEnd`). Without this, the first
incremental off a full base would start from "now" and silently drop every change
committed between the base dump and the incremental run.

CAUTION: siphon records the position *after* the dump. The dump shows the database as it
was when the dump started. A change that is committed while the full backup runs is
therefore in neither the dump nor the first incremental backup. Take the full backup
while nothing writes to the database.

A change can also be in both the base and the incremental backup. Replayed INSERTs are
idempotent (`ON CONFLICT DO NOTHING` for Postgres, `INSERT IGNORE` for MySQL/MariaDB),
so this does no harm.

The driver-level capture (`driver.IncrementalBackuper`):

- **MySQL/MariaDB** (`internal/driver/_mysqlcommon/incremental.go`) captures the
  current binlog file + offset via `SHOW BINARY LOG STATUS` (MySQL 8.4+) or
  `SHOW MASTER STATUS` (older MySQL / MariaDB) as the end bound, then decodes the
  fork's binlog tool output up to that offset.

### How to build a chain

Give each incremental backup the one before it as its base:

```text
full A  <-  incremental 1 (--base A)  <-  incremental 2 (--base 1)  <-  ...
```

A restore needs every dump of the chain. Do not delete one in the middle.

Any base of the chain works as long as the server still has its binlog file. If
the file was purged or the binlog was reset, the binlog tool stops with an error. In a rare
case it does not: after a reset, or on another server, a file with the same name can have
an event at exactly the same position. Take a new full backup after a reset or a failover.

## The CLI surface

```bash
# Restore a dump, walking its base→incremental chain automatically.
siphon restore <dump-id> --profile <target>

# Stop applying the chain after a specific dump (point-in-chain restore).
siphon restore <dump-id> --profile <target> --up-to <intermediate-id>

# Take an incremental backup capturing changes since a base dump (MySQL, MariaDB).
siphon backup <profile> --incremental --base <base-dump-id>
```

`--incremental` requires `--base <dump-id>`; `--base` without `--incremental` (or
`--incremental` without `--base`) is rejected with a clear error.

## Status

| Capability | Status |
| --- | --- |
| Dump envelope (type/base/parent, WAL & binlog fields) | ✅ Works |
| Chain resolution (`ResolveChain`) | ✅ Works |
| Chain-walking restore (base → incrementals, in order) | ✅ Works |
| `restore --up-to <id>` (stop chain early) | ✅ Works |
| `backup --incremental --base <id>` on PostgreSQL | Switched off |
| `backup --incremental --base <id>` on MySQL/MariaDB | Experimental, see [Known problems](#known-problems) |
| Incremental restore (change replay via `ApplyChange`) | ✅ Works |

The full incremental path is wired end-to-end: `backup --incremental` reads the
base envelope's end position, captures the bounded change set via the driver's
`IncrementalBackuper`, and writes an `incremental`-type catalog entry whose
envelope carries this capture's end position (so the next incremental resumes
exactly here). Restore replays each incremental link's changes via `ApplyChange`.

## Examples

Chain-walking restore (works today). If `inc-2` was built on `inc-1` on
`base-0`, restoring `inc-2` applies all three in order:

```bash
siphon restore inc-2 --profile prod-replica
```

Point-in-chain restore with `--up-to` (works today) — apply only up to and
including `inc-1`, skipping `inc-2`:

```bash
siphon restore inc-2 --profile prod-replica --up-to inc-1
```

A typo'd `--up-to` is rejected (the dump isn't in the chain) rather than
silently restoring more than asked.

Taking an incremental backup against a base dump:

```bash
siphon backup prod --incremental --base base-0
# Captures changes committed since base-0's end position and writes a new
# incremental dump linked to base-0. Restoring it later replays base-0 then the
# captured changes.
```

## Prepare the server

A full backup needs no preparation. To be the base of an incremental backup on MySQL or
MariaDB, it must also record a binlog position. This needs `log_bin = ON`,
`binlog_format = ROW`, and a user with `REPLICATION CLIENT` (`BINLOG MONITOR` on MariaDB).
If the server does not offer a position, siphon stores the dump, prints a warning, and
refuses the dump as `--base` later. After you change the server, take a new full backup.

## Limitations and runtime gates

These apply to the incremental **backup** path:

- **MySQL/MariaDB** require `binlog_format=ROW` for usable incrementals.
- **Cross-version incrementals are unsupported** (`CrossVersionIncremental:
  false`): a chain must be captured and restored against the same engine major
  version.
