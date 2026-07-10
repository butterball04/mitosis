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

**From source (requires Go 1.25+):**

```bash
git clone https://github.com/butterball04/mitosis.git
cd mitosis
go build -o ./bin/mitosis ./cmd/mitosis
```

**Checksum-verified release installer:**

```bash
curl -fsSL https://raw.githubusercontent.com/butterball04/mitosis/main/scripts/install.sh | sh
```

</details>

## 30-second quickstart

```bash
mitosis admin connector add       # operator: configure the branch host
mitosis admin sync init           # operator: pull from source MySQL
mitosis status                    # developer: validate a client config
mitosis create dev-demo --ttl 2h
mitosis exec dev-demo -- npm test
```

Full walkthrough: [docs/getting-started.md](docs/getting-started.md)

## Features

- Near-instant branch creation from ZFS copy-on-write clones
- Guided server bootstrap with `mitosis setup`
- Sync progress, background sync mode, and repair guidance
- Branch TTL, naming policy enforcement, and idle suspension controls
- Human-friendly CLI output plus `--json`, `--quiet`, and `--no-color` modes
- Terraform, public GitHub releases, Homebrew, and a verified install script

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

- [docs/oss-v0.3-release-spec.md](docs/oss-v0.3-release-spec.md): first public OSS release gate, architecture, requirements, and delivery plan
- [docs/getting-started.md](docs/getting-started.md): end-to-end admin and developer onboarding
- [docs/releasing.md](docs/releasing.md): how to cut a new release
- [docs/troubleshooting.md](docs/troubleshooting.md): common failures and fixes
- [docs/v1-design.md](docs/v1-design.md): detailed design background

## Commands

- `mitosis create|list|connect|exec|diff|delete`: developer and agent workflows
- `mitosis admin connector add`: guided server-side configuration
- `mitosis admin daemon`: run the API server and background monitors
- `mitosis admin sync init|status|snapshot|repair|snapshots`: manage source sync
- `mitosis status`: show overall system health and policy state
- `mitosis doctor`: diagnose host prerequisites and config issues

## Development

```bash
./scripts/release-gate.sh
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
2. Publishes tarballs + `checksums.txt` on the public GitHub Release.
3. Rewrites `Formula/mitosis.rb` in [butterball04/homebrew-tap](https://github.com/butterball04/homebrew-tap) to point at the new version with the new SHA256s, and commits.

Once the run finishes (~3 minutes), colleagues get the release with:

```bash
brew upgrade mitosis
```

**Important:** never delete or re-tag a published version. Homebrew caches SHA256s; re-tagging the same version breaks `brew upgrade` for anyone who installed the original.

For operational details (rollbacks, failing CI jobs, credential rotation), see [docs/releasing.md](docs/releasing.md).
