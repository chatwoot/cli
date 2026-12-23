# Releasing

Pushing a version tag starts a release. The GitHub release notes come from `CHANGELOG.md`.

## Steps

1. In `CHANGELOG.md`, move the items from `## [Unreleased]` into a new `## [x.y.z] - YYYY-MM-DD` section. Follow [Keep a Changelog](https://keepachangelog.com/) and SemVer.
2. Update the compare links at the bottom of `CHANGELOG.md`. Add one for `[x.y.z]`, and start the `[Unreleased]` link from `vx.y.z`.
3. Commit the change and get it onto `main`.
4. Tag that commit `vx.y.z` and push the tag. The version must match the changelog section.

## What the workflow does

`.github/workflows/release.yml` runs `go vet` and the tests. It then copies the version's section from `CHANGELOG.md` and passes it to GoReleaser with `--release-notes`. **If the section is missing, the release fails**, so update the changelog before you tag.

GoReleaser (`.goreleaser.yml`) builds the archives and checksums and creates the GitHub release. It uses its own `changelog:` block only if `--release-notes` is removed.

## Dry run

Use GoReleaser v2. CI pins `2.15.4`.

```bash
go run github.com/goreleaser/goreleaser/v2@v2.15.4 check
go run github.com/goreleaser/goreleaser/v2@v2.15.4 release --snapshot --clean --skip=publish
```
