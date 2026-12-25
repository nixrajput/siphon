# Incremental backups

Incremental backups capture only what changed since an earlier dump, so a chain
of small incrementals can stand in for repeated full dumps. siphon records the
relationship between dumps in the **dump envelope** (a 4 KB JSON header
prepended to every dump) and reconstructs the full picture at restore time by
walking the base → incremental chain.

> **Incremental backups are experimental.** They can miss a change that was written while
> the full backup ran. For data that matters, make full backups. See
> [Known problems](#known-problems).

## Table of contents

- [Known problems](#known-problems)
- [How it works](#how-it-works)
- [The CLI surface](#the-cli-surface)
- [Status](#status)
- [Examples](#examples)
- [Prepare the server](#prepare-the-server)
- [Limitations and runtime gates](#limitations-and-runtime-gates)

## Known problems

- **Changes during the full backup.** A change that is written while the full backup runs
  is in neither the full dump nor the incremental backups after it. siphon reports no
  error. Nothing is missing if nobody writes to the database during the full backup.
- **`siphon cdc` on the same PostgreSQL database.** Both use the replication slot
  `siphon_logical`. If `cdc` is stopped and an incremental backup uses a newer base, the
  resumed `cdc` can miss changes without an error.
- **A server that was reset or replaced (MySQL, MariaDB).** siphon does not notice that
  the binlog belongs to another history. The binlog tool usually stops with an error, but
  it can also continue and miss changes. Take a new full backup after a reset or a
  failover.
- **"binlog stream ended before reaching the requested stop position" (MySQL, MariaDB).**
  The incremental backup stops with this error if nothing new is written to the server
  while it runs. siphon stores nothing, so no data is lost. Make a full backup instead.

## How it works

Every dump carries an envelope (`internal/dumps/envelope.go`) with a `type`
(`base` or `incremental`), a `base_id`/`parent_id`, and engine-specific resume
coordinates: `wal_start`/`wal_end` for Postgres, `binlog_file` +
`binlog_start`/`binlog_end` for MySQL/MariaDB.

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
engine's change stream stood as of the dump. Every full backup therefore captures
the engine position immediately after the dump completes (via
`driver.BasePositioner.CurrentPosition` — `pg_current_wal_lsn()` for Postgres,
the current binlog file+offset for MySQL/MariaDB) and stamps it into the base
envelope (`WALEnd` / `BinlogFile`+`BinlogEnd`). Without this, the first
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

- **Postgres** (`internal/driver/postgres/incremental_change.go`) captures the
  current `pg_current_wal_lsn()` as the end bound, then drives the same pgoutput
  logical-decoding loop as CDC with that LSN as a stop target — it returns
  cleanly at the first message boundary past the bound, so every change committed
  at or before it is captured and none after.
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

PostgreSQL keeps the changes only from the base of the last incremental backup on. siphon
checks this before it writes anything:

| Base | Result |
| --- | --- |
| the newest incremental backup, or a newer full backup | works |
| the same base as the last incremental backup, also after a run that failed | works, and the new dump holds every change since that base |
| an older dump | siphon stops. Use the newest incremental backup, or take a new full backup |

Versions before 1.0.7 did not check. If two incremental backups used the same base, or one
used an older base, the later dumps of that chain can miss changes. Take a new full backup.

On MySQL and MariaDB, any base works as long as the server still has its binlog file. If
the file was purged or the binlog was reset, the binlog tool stops with an error. In a rare
case it does not: after a reset, or on another server, a file with the same name can have
an event at exactly the same position. Take a new full backup after a reset or a failover.

## The CLI surface

```bash
# Restore a dump, walking its base→incremental chain automatically.
siphon restore <dump-id> --profile <target>

# Stop applying the chain after a specific dump (point-in-chain restore).
siphon restore <dump-id> --profile <target> --up-to <intermediate-id>

# Take an incremental backup capturing changes since a base dump.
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
| `backup --incremental --base <id>` (bounded change capture) | Experimental, see [Known problems](#known-problems) |
| Incremental restore (change replay via `ApplyChange`) | ✅ Works |
| Postgres orphan replication-slot sweep | ✅ Works |

The full incremental path is wired end-to-end: `backup --incremental` reads the
base envelope's end position, captures the bounded change set via the driver's
`IncrementalBackuper`, and writes an `incremental`-type catalog entry whose
envelope carries this capture's end position (so the next incremental resumes
exactly here). Restore replays each incremental link's changes via `ApplyChange`.
The live-server behavior is exercised in CI (integration-tagged tests against a
`wal_level=logical` Postgres); it is compile-checked but not run locally.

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

A full backup works on every server. To be the base of an incremental backup, it must
also record a change-stream position. If the server does not offer one, siphon stores
the dump, prints a warning, and refuses the dump as `--base` later.

| Engine | What the source needs |
| --- | --- |
| PostgreSQL | `wal_level = logical` and a restart, and a user who may create a publication for all tables and a replication slot |
| MySQL, MariaDB | `log_bin = ON`, `binlog_format = ROW`, and a user with `REPLICATION CLIENT` (`BINLOG MONITOR` on MariaDB) |

After you change the server, take a new full backup. An older dump has no position.

### The replication slot on PostgreSQL

With `wal_level = logical`, the first full backup creates the logical replication slot
`siphon_logical` and the publication `siphon_pub` in the source database. siphon prints
a message when it creates the slot. The slot stays on the server.

A server has only one `siphon_logical`, and it serves one database: the first one that
siphon backed up. A full backup of a second database on that server works, but it cannot
be the base of an incremental backup. All profiles of the same database share the slot, and
so does `siphon cdc`. Do not use incremental backups and `siphon cdc` on the same database,
because each one uses up changes that the other still needs.

CAUTION: PostgreSQL keeps all WAL from the base of the last incremental backup on. If you
never take one, the WAL grows until the disk of the server is full. `max_slot_wal_keep_size`
limits it, but a slot that reaches the limit is lost.

To see the slot and the WAL that it keeps:

```sql
SELECT slot_name, active,
       pg_size_pretty(pg_wal_lsn_diff(pg_current_wal_lsn(), restart_lsn)) AS kept_wal
FROM pg_replication_slots;
```

To remove both, run this in the source database:

```sql
SELECT pg_drop_replication_slot('siphon_logical');
DROP PUBLICATION siphon_pub;
```

CAUTION: After that, no older dump can be the base of an incremental backup, and siphon
refuses to try. A continuous sync (`siphon cdc`) also needs the slot. The next full
backup creates the slot again as long as `wal_level = logical` is set.

## Limitations and runtime gates

These apply to the incremental **backup** path:

- **Postgres** uses a persistent logical replication slot (`siphon_logical`) as
  the change-stream resume anchor. See
  [the replication slot](#the-replication-slot-on-postgresql) for its cost. Per-base physical slots are swept
  automatically: before each incremental capture, `SweepOrphanSlots` drops any
  inactive `siphon_*` physical slot (an inactive siphon slot is by definition
  orphaned — a completed backup drops its own, an active one is in use). The
  persistent logical slot is excluded from the sweep so the resume position
  survives between runs.
- **MySQL/MariaDB** require `binlog_format=ROW` for usable incrementals.
- **Cross-version incrementals are unsupported** (`CrossVersionIncremental:
  false`): a chain must be captured and restored against the same engine major
  version.
