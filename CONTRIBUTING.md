# Contributing to siphon

Thanks for your interest. This project is in active early development; the design spec at `docs/superpowers/specs/2026-05-28-siphon-v1-design.md` is the source of truth.

## Development setup

```bash
make tidy
make test
make lint
make build
```

## Layer rules (enforced by `golangci-lint`'s `depguard`)

- `cmd/` may only depend on `internal/cli`.
- `internal/cli` and `internal/tui` are siblings; neither may import the other (except the root command, which launches the TUI on bare invocation).
- `internal/cli` and `internal/tui` may only depend on `internal/app` (and shared `internal/errs`, `internal/config`).
- `internal/app` may depend on `internal/driver`, `internal/config`, `internal/secrets`, `internal/dumps`, `internal/jobs`, `internal/errs`.
- `internal/driver` packages may not import anything from `cli`, `tui`, or `app`.

Upward imports fail CI.

## Tests

- Unit tests: colocated `*_test.go`, run via `make test`.
- Integration tests: behind `//go:build integration`, run via `make test-integration`.
- TUI snapshot tests: under `internal/tui/testdata/` (Phase C onward).

## Commits

Follow Conventional Commits (`feat:`, `fix:`, `docs:`, `chore:`, `ci:`, `test:`, `refactor:`, `build:`).

## Releases

A merge into `main` that raises `VERSION` releases that version. Nobody needs to push a tag.

1. The pull request raises `VERSION` (plain `x.y.z`) and adds the `CHANGELOG.md` entry. A pull request that changes only `.github/`, `.claude/`, `.githooks/`, `.gitattributes` or the contributor docs needs no new version, and its merge releases nothing. The same holds for a pull request from Dependabot. Its updates ship with the next release.
2. After the merge, CI runs on `main`. When Lint and Test pass on all three systems, the `Tag new version` job creates the tag `vX.Y.Z` on the tested commit and starts `release.yml` on that tag.
3. `release.yml` runs lint and the unit tests again, then builds, signs and publishes to GitHub Releases, the Homebrew tap and the Scoop bucket.

The job does nothing if the tag exists or if a higher version has a tag. It never moves a tag.

A maintainer can still release by hand: push a tag `vX.Y.Z`. To rehearse a release without publishing, run `gh workflow run release.yml --ref main`.

### If a release fails

Never delete or move the tag. Find the case and start again from there:

- **CI failed on `main`, so there is no tag.** If GitHub had no free runner ("The job was not acquired by Runner"), re-run the failed jobs of that CI run. The tag job runs after them. If a test failed, merge a fix. The version has no tag yet, so the merge of the fix releases it.
- **The tag exists, but nothing is published.** Re-run the failed jobs of the Release run, or run `gh workflow run release.yml --ref vX.Y.Z`. If the failed run left a draft release, delete the draft.
- **The GitHub release is published, but the Homebrew or Scoop push failed.** GoReleaser does not replace published files, so a new run stops at the upload. Run `gh release delete vX.Y.Z --yes` without `--cleanup-tag`, then `gh workflow run release.yml --ref vX.Y.Z`. CAUTION: The downloads of that version are missing until the new run ends.
