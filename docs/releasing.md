# Cutting a Release

Releases are fully automated. Push a version tag to `butterball04/mitosis` and GitHub Actions handles the rest.

## Prerequisites (one-time setup)

Before the first release, three GitHub Actions secrets must exist on the `butterball04/mitosis` repo:

| Secret | Source |
|---|---|
| `AWS_ACCESS_KEY_ID` | IAM user `mitosis-releaser` in AWS account `384360043582` |
| `AWS_SECRET_ACCESS_KEY` | Same |
| `HOMEBREW_TAP_GITHUB_TOKEN` | Fine-grained PAT on the `butterball04` GitHub user, scoped to `butterball04/homebrew-tap` with Contents: Read and write |

If you have lost any of these, regenerate from the source (AWS console, GitHub settings) and update the secret.

## Cutting a release

```bash
# On main, ensure tests pass locally
go test ./...

# Tag the new version (semver)
git tag v0.1.0
git push origin v0.1.0
```

That's it. GitHub Actions runs in ~3 minutes and produces:

1. Four binaries (darwin/linux × amd64/arm64) uploaded to `s3://mitosis-releases/v0.1.0/`
2. `checksums.txt` uploaded alongside
3. `Formula/mitosis.rb` in `butterball04/homebrew-tap` bumped to the new version and committed

Colleagues pick up the release with `brew upgrade mitosis`.

## Watching the release

```bash
gh run watch  # or visit the Actions tab on GitHub
```

Typical failures and fixes:

| Symptom | Likely cause | Fix |
|---|---|---|
| `AccessDenied` uploading to S3 | Access key rotated or IAM policy changed | Re-issue key for `mitosis-releaser`, update `AWS_ACCESS_KEY_ID`/`AWS_SECRET_ACCESS_KEY` |
| `403` pushing to homebrew-tap | PAT expired | Create a new fine-grained PAT, update `HOMEBREW_TAP_GITHUB_TOKEN` |
| `goreleaser` config error | Breaking change in GoReleaser v3+ | Pin GoReleaser version in `.github/workflows/release.yml` |

## Verifying a release locally

Before pushing the tag, run a snapshot build to catch config errors:

```bash
goreleaser release --snapshot --clean --skip=publish
```

This produces everything in `dist/` without uploading anywhere. Inspect the generated `dist/homebrew/Formula/mitosis.rb` and the built tarballs.

## Rolling back

S3 versioning is enabled, so overwritten objects are recoverable. To fully revert a release:

1. Delete the tap formula commit (`git revert` on `butterball04/homebrew-tap`)
2. Optionally delete the S3 prefix `v<version>/` (binaries remain inaccessible via Homebrew once the formula is reverted anyway)
3. Cut a new patch release with the fix

Never delete a tag once pushed — re-tagging with the same name breaks `brew upgrade` for anyone who installed the original.
