<p align="center">
  <img src="docs/assets/mitosis-title.png" alt="Mitosis — git-style branches for your production MySQL" width="100%">
</p>

<p align="center">
  <a href="https://github.com/butterball04/mitosis/actions/workflows/ci.yml"><img alt="CI checks: tests, race detector, Terraform" src="https://img.shields.io/badge/CI-tests_%7C_race_%7C_Terraform-2b4a3a?style=flat-square&logo=githubactions&logoColor=white"></a>
  <a href="https://github.com/butterball04/mitosis/releases"><img alt="Project status: pre-1.0" src="https://img.shields.io/badge/status-pre--1.0-b84a2b?style=flat-square"></a>
  <a href="LICENSE"><img alt="MIT license" src="https://img.shields.io/badge/license-MIT-2b4a3a?style=flat-square"></a>
  <a href="SECURITY.md"><img alt="Security policy" src="https://img.shields.io/badge/security-policy-b84a2b?style=flat-square"></a>
  <img alt="Go 1.25" src="https://img.shields.io/badge/Go-1.25-2b4a3a?style=flat-square&logo=go&logoColor=white">
</p>

<p align="center">
  Fast, isolated MySQL environments from production-shaped data—inside your VPC.
  <br>
  <a href="docs/getting-started.md">Get started</a> · <a href="docs/v2-design.md">Architecture</a> · <a href="CONTRIBUTING.md">Contribute</a>
</p>

Mitosis is a self-hosted Go CLI and daemon that turns a synced MySQL base dataset into copy-on-write database branches. Each branch runs as an isolated MySQL instance and can be created, used, and deleted by a developer or coding agent without exposing the source database publicly.

> [!IMPORTANT]
> Mitosis is pre-1.0 and currently targets MySQL 8 / Aurora MySQL 3 on AWS. Review the [supported scope](#supported-scope) and security model before using production data.

## Why Mitosis

| | What you get |
|---|---|
| **Fast branches** | ZFS copy-on-write clones avoid a full data copy when a branch is created. |
| **Useful isolation** | Every branch gets its own dataset, MySQL process, credentials, port, and lifecycle. |
| **Agent-friendly CLI** | Stable commands, JSON output, TTLs, and delete-on-exit workflows fit coding agents and CI. |
| **Private by default** | The daemon and database listeners stay in your VPC; clients can connect through AWS SSM. |

## Install

On macOS with [Homebrew](https://brew.sh/):

```bash
brew install --cask butterball04/tap/mitosis
```

<details>
<summary>Linux installer and source build</summary>

Checksum-verified release installer:

```bash
curl -fsSL https://raw.githubusercontent.com/butterball04/mitosis/main/scripts/install.sh | sh
```

From source (Go 1.25+):

```bash
git clone https://github.com/butterball04/mitosis.git
cd mitosis
go build -o ./bin/mitosis ./cmd/mitosis
```

</details>

## Developer workflow

An operator first provisions a private branch host and gives you a client bundle. From there, the normal loop is:

```bash
# Import the operator-provided endpoint and credentials
mitosis configure --bundle developer.bundle.yaml

# Check the service, create a short-lived branch, and run your agent or tests
mitosis status
mitosis create pr-419 --ttl 2h
mitosis exec pr-419 --delete-on-exit -- npm test
```

You can also inspect or clean up branches directly:

```bash
mitosis list
mitosis connect pr-419
mitosis diff pr-419
mitosis delete pr-419
```

All developer commands support automation-friendly output with `--json`, `--quiet`, and `--no-color` where applicable.

## How it works

```mermaid
flowchart LR
    A["RDS / Aurora MySQL"] -->|"TLS dump + binlog position"| B["Private EC2 branch host"]
    B --> C["ZFS base dataset"]
    C -->|"snapshot + clone"| D["Branch dataset"]
    D --> E["Isolated MySQL container"]
    E -->|"VPC / AWS SSM"| F["Developer, agent, or CI"]
```

The source is read through separate least-privilege dump and replication identities. Mitosis restores the base once, keeps it current, then creates writable ZFS clones for branches. See the [v2 design](docs/v2-design.md) for the system model and the [release specification](docs/oss-v0.3-release-spec.md) for current guarantees.

## Operator quickstart

The [clean-room getting started guide](docs/getting-started.md) covers Terraform, DNS, security groups, IAM, secret references, source grants, and validation. The high-level sequence is:

```bash
# 1. Provision the private branch host
terraform -chdir=infra init
terraform -chdir=infra plan
terraform -chdir=infra apply

# 2. On that host, initialize and validate the runtime
sudo mitosis admin host init
sudo mitosis admin health --config /var/lib/mitosis/server.yaml

# 3. Generate least-privilege SQL for a DBA, then test the identities read-only
mitosis admin source grants --host-pattern '<approved-host-scope>' \
  > mitosis-grants.sql
mitosis admin source preflight --role dump \
  --source-host <source> --source-user mitosis_dump \
  --password-aws-ssm <dump-parameter-arn> --ssl-ca <source-ca.pem>
mitosis admin source preflight --role replication \
  --source-host <source> --source-user mitosis_repl \
  --password-aws-ssm <replication-parameter-arn> --ssl-ca <source-ca.pem>

# 4. Bind secret references and review the sync before it starts
sudo mitosis admin source configure --config /var/lib/mitosis/server.yaml \
  --source-host <source> --ssl-ca <source-ca.pem> \
  --dump-password-aws-ssm <dump-parameter-arn> \
  --replication-password-aws-ssm <replication-parameter-arn> \
  --api-token-aws-ssm <api-token-parameter-arn>
sudo mitosis admin sync plan --config /var/lib/mitosis/server.yaml
mitosis admin sync init --confirm --background
```

## Security model

- Keep the daemon, branch databases, and ZFS host on private networks; the reference AWS setup uses SSM instead of inbound SSH.
- Connect to the source using TLS certificate and hostname verification.
- Use separate, least-privilege identities for dumps and replication.
- Reference credentials through environment variables, files, or AWS SSM instead of storing plaintext in config.
- Give branches unique credentials and bounded TTLs; use `--delete-on-exit` for ephemeral agent work.
- Run `admin source preflight` before configuration. Sync requires an explicit plan and confirmation.

Database branches may contain sensitive records. Operators remain responsible for access controls, encryption, retention, and masking appropriate to their organization. Please report vulnerabilities privately as described in the [security policy](SECURITY.md).

## Supported scope

| Area | Current support |
|---|---|
| Source | MySQL 8 and Aurora MySQL 3 |
| Deployment | AWS-first; private EC2 host with EBS-backed ZFS |
| Branch runtime | Docker MySQL on one branch host |
| Connectivity | Direct private network or AWS SSM tunnel |
| Clients | macOS CLI; Linux installer or source build |
| Not yet supported | PostgreSQL, multi-host scheduling, managed control plane |

## CLI map

| Workflow | Commands |
|---|---|
| Branches | `create`, `list`, `connect`, `exec`, `diff`, `delete` |
| System health | `status`, `admin health` |
| Host setup | `admin host init`, `admin host install-service`, `admin health` |
| Source onboarding | `admin source grants`, `admin source preflight`, `admin source configure` |
| Synchronization | `admin sync plan`, `init`, `status`, `snapshot`, `repair` |
| Client distribution | `admin client bundle` |

Run `mitosis help` or `mitosis <command> --help` for full flags and examples.

## Documentation

| Guide | Use it for |
|---|---|
| [Getting started](docs/getting-started.md) | End-to-end operator and developer onboarding |
| [Client onboarding](docs/client-onboarding.md) | Distributing configuration to developers and agents |
| [Troubleshooting](docs/troubleshooting.md) | Diagnostics and recovery guidance |
| [Architecture](docs/v2-design.md) | Current system design and tradeoffs |
| [OSS release spec](docs/oss-v0.3-release-spec.md) | Release gates, guarantees, and known limitations |
| [Releasing](docs/releasing.md) | Maintainer release and rollback process |

## Development

Clone the repository and run the same release gate used before publishing:

```bash
git clone https://github.com/butterball04/mitosis.git
cd mitosis
./scripts/release-gate.sh
```

CI verifies module checksums, formatting, tests, `go vet`, the race detector, Terraform formatting and validation, and the GoReleaser configuration. Dependabot tracks Go modules, GitHub Actions, and Terraform providers.

Read [CONTRIBUTING.md](CONTRIBUTING.md) before opening an issue or pull request. Releases and Homebrew updates are automated; maintainer instructions live in [docs/releasing.md](docs/releasing.md).

## License

Mitosis is available under the [MIT License](LICENSE).
