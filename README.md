# mitosis

mitosis is a Go CLI and daemon that turns a synced MySQL base dataset into fast, isolated development branches using ZFS clones and per-branch Docker MySQL runtimes.

## Install

Via the [public Homebrew tap](https://github.com/butterball04/homebrew-tap):

```bash
brew tap butterball04/tap
brew install mitosis
```

This works on macOS (Intel and Apple Silicon) and Linux (amd64 and arm64) via Linuxbrew.

<details>
<summary>Alternatives</summary>

**From source (requires Go and access to this private repo):**

```bash
go install github.com/butterball04/mitosis/cmd/mitosis@latest
```

**Direct install script** (mirrors what the Homebrew tap does, but uses the private GitHub Release endpoint; requires a `GITHUB_TOKEN` with `repo` scope):

```bash
GITHUB_TOKEN=<token> bash scripts/install.sh
```

</details>

## 30-second quickstart

```bash
mitosis setup           # admin-side, run once on the branch host
mitosis sync init       # admin-side, pulls data from the source DB
mitosis init            # client-side, configure ~/.mitosis/config.yaml
mitosis branch create dev-demo
mitosis branch connect dev-demo --shell
```

Full walkthrough: [docs/getting-started.md](docs/getting-started.md)

## Features

- Near-instant branch creation from ZFS copy-on-write clones
- Guided server bootstrap with `mitosis setup`
- Sync progress, background sync mode, and repair guidance
- Branch TTL, naming policy enforcement, and idle suspension controls
- Human-friendly CLI output plus `--json`, `--quiet`, and `--no-color` modes
- Terraform, release scripts, and private-repo installation flow

## Architecture

```text
RDS / source MySQL
        |
        | mydumper + replication coordinates
        v
EC2 host with ZFS pool
  - base dataset
  - branch datasets
  - mitosis daemon API
  - Docker MySQL containers on branch ports
        |
        v
Developers / agents using the mitosis CLI
```

## Docs

- [docs/getting-started.md](docs/getting-started.md): end-to-end admin and developer onboarding
- [docs/releasing.md](docs/releasing.md): how to cut a new release
- [docs/troubleshooting.md](docs/troubleshooting.md): common failures and fixes
- [docs/v1.5-implementation-prompt.md](docs/v1.5-implementation-prompt.md): implementation checklist
- [docs/v1-design.md](docs/v1-design.md): detailed design background

## Commands

- `mitosis setup`: guided server-side configuration
- `mitosis daemon`: run the API server and background monitors
- `mitosis sync init|status|snapshot|repair|snapshots`: manage source sync
- `mitosis branch create|list|connect|delete|suspend|resume`: manage database branches
- `mitosis status`: show overall system health and policy state
- `mitosis doctor`: diagnose host prerequisites and config issues

## Development

```bash
go test ./...
```

## Releasing

Releases are fully automated. To cut a new version, push a semver tag:

```bash
# Make sure main is up to date and tests pass locally
git checkout main
git pull
go test ./...

# Tag the new version and push
git tag v0.1.1
git push origin v0.1.1
```

GitHub Actions (`.github/workflows/release.yml`) then runs [GoReleaser](https://goreleaser.com), which:

1. Cross-compiles the binary for macOS and Linux on amd64 and arm64.
2. Uploads tarballs + `checksums.txt` to `s3://mitosis-releases/v0.1.1/` (public, versioned).
3. Rewrites `Formula/mitosis.rb` in [butterball04/homebrew-tap](https://github.com/butterball04/homebrew-tap) to point at the new version with the new SHA256s, and commits.

Once the run finishes (~3 minutes), colleagues get the release with:

```bash
brew upgrade mitosis
```

**Important:** never delete or re-tag a published version. Homebrew caches SHA256s; re-tagging the same version breaks `brew upgrade` for anyone who installed the original.

For operational details (rollbacks, failing CI jobs, credential rotation), see [docs/releasing.md](docs/releasing.md).
