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
3. `release.yml` runs lint and the unit tests again. If the environment `release-packages` has a reviewer, the release then waits for one approval on the page of the run. After that it builds, signs and publishes to GitHub Releases, the Homebrew tap and the Scoop bucket.

The tag job does nothing if the tag exists or if a higher version has a tag. It never moves a tag.

A maintainer can still release by hand: push a tag `vX.Y.Z` on a commit of `main`. The tag must match `VERSION` of that commit. A prerelease adds a suffix, for example `vX.Y.Z-rc1`. The release job refuses every other tag. To rehearse a release without publishing, run `gh workflow run release.yml --ref main`.

### If a release fails

Never delete or move the tag. Find the case and start again from there:

- **CI failed on `main`, so there is no tag.** If GitHub had no free runner ("The job was not acquired by Runner"), re-run the failed jobs of that CI run. The tag job runs after them. If a test failed, merge a fix. The version has no tag yet, so the merge of the fix releases it.
- **The release job stopped at the key or at a token of the release app.** Nothing is published. Repair what the error names, as in [The release app](#the-release-app), and re-run the failed jobs.
- **The tag exists, but nothing is published.** Re-run the failed jobs of the Release run, or run `gh workflow run release.yml --ref vX.Y.Z`. If the failed run left a draft release, delete the draft.
- **The GitHub release is published, but the Homebrew or Scoop push failed.** Do not delete the release, and do not run its tag again. GoReleaser does not replace published files, so a new run stops at the upload. Repair the cause, then release a new version: merge a pull request that raises `VERSION` and adds the `CHANGELOG.md` entry. The new release updates the Homebrew tap and the Scoop bucket.

### The release app

A private GitHub App of nixrajput writes the Homebrew cask to `homebrew-tap` and the manifest to `scoop-bucket`. Its permission is "Contents: read and write", and it is installed only on the package repos. `release.yml` makes one token per repo. A token lives for one hour at most, and it ends earlier when the job ends.

To set it up, make the environment with its rules first, and store the key only after that. If a workflow names an environment that does not exist, GitHub makes it without any rule.

1. Open <https://github.com/nixrajput/siphon/settings/environments> and make the environment `release-packages`.
2. Limit it to tags that match `v*`.
3. Add the owner as a required reviewer.
4. Turn off "Allow administrators to bypass configured protection rules".
5. Open the environment again and check that these rules are there. Then add the two entries:

| Entry | Kind | Value |
| --- | --- | --- |
| `RELEASES_APP_PRIVATE_KEY` | secret | the whole private key of the app, with the lines BEGIN and END |
| `RELEASES_APP_CLIENT_ID` | variable | the client ID of the app. It is not a secret |

- If the environment has a reviewer, each release waits for the approval. Before you approve, check the commit of the tag. Approve or reject the release soon: until then, later releases wait.
- If one of them is missing, a release stops before it publishes, and the error names the entry. A rehearsal on a branch needs neither.
- WARNING: The key does not expire by itself. A stolen key works for all package repos until a maintainer deletes it.
- The release job refuses a tag whose commit is not on `main`, or that does not match `VERSION`. This does not stop a person who can change workflows, because a tag runs the `release.yml` of its own commit.
- Another repo of nixrajput uses the same key in its own environment `release-packages`. Change both at the same time.

To change the key, once a year:

1. Open the app at <https://github.com/settings/apps>. Select "Edit", "Credentials", "Key pairs" and "New key". Save the content of the file in a password manager.
2. Replace the secret `RELEASES_APP_PRIVATE_KEY` in the environment `release-packages` of each repo that uses the key.
3. Delete the old key on the page of the app. Then delete the downloaded file.

If the key is stolen:

1. Open <https://github.com/settings/installations>, select "Configure" next to the app and suspend it. The app then has no access to the package repos.
2. Change the key now, as above.
3. Look at every commit in the package repos since the theft. Revert each one that no release made.
4. Unsuspend the app on the page of step 1.
