# Cutting a Release

Tagged releases are built by GitHub Actions and published as public GitHub
Release assets. GoReleaser also updates the Homebrew tap when the optional
`HOMEBREW_TAP_GITHUB_TOKEN` repository secret is configured.

## Release candidate gate

```bash
./scripts/release-gate.sh
goreleaser release --snapshot --clean --skip=publish
```

Inspect the four macOS/Linux amd64/arm64 archives and `checksums.txt` under
`dist/`. Test `scripts/install.sh` against a prerelease or fork before tagging.

## Publish

```bash
git tag v0.3.0
git push origin v0.3.0
```

The release workflow runs the same gate, creates the GitHub Release, uploads
the signed-by-checksum archives, and updates Homebrew. Never move or recreate a
published tag; issue a patch release instead.

## Verify

```bash
VERSION=v0.3.0 INSTALL_DIR="$HOME/.local/bin" \
  sh scripts/install.sh
$HOME/.local/bin/mitosis version
```

If Homebrew publication fails, the GitHub Release remains usable. Repair the
tap token or formula and rerun only after confirming no release artifact would
be overwritten.
