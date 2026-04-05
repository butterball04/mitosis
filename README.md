# mitosis

Instant, isolated database branches using ZFS copy-on-write.

## What it does

Developers and coding agents often need a full copy of a production database to safely test migrations, run destructive queries, or iterate on schema changes -- but cloning a multi-GB database is slow and expensive. mitosis solves this by combining ZFS copy-on-write snapshots with per-branch Docker MySQL containers on a single EC2 host. A one-time `mydumper` dump from RDS populates a base ZFS dataset; from there, creating a new branch is a near-instant ZFS clone plus a lightweight MySQL container, giving each consumer an isolated, writable copy of production data in seconds.

## How it works

RDS is dumped once to a base ZFS dataset on an EBS-backed EC2 instance. Each branch is a ZFS clone of that base, mounted into its own Docker MySQL container on a unique port. A daemon exposes a REST API that the CLI talks to for branch lifecycle operations.

```
AWS Account
+---------------------------------------------------------------+
|                                                               |
|  +-----------------+        +------------------------------+  |
|  |  RDS MySQL      |        |  EC2 Branch Host             |  |
|  |  (production)   |--dump--|  (r6g.xlarge, Ubuntu 22.04)  |  |
|  |                 |        |                              |  |
|  |                 |        |  EBS gp3 Volume (/dev/xvdf)  |  |
|  |                 |        |  +- ZFS Pool: mitosis-pool   |  |
|  |                 |        |     +- base (MySQL datadir)  |  |
|  |                 |        |     +- branches/feat-1       |  |
|  |                 |        |     +- branches/debug-42     |  |
|  |                 |        |     +- branches/test-migrate |  |
|  |                 |        |                              |  |
|  |                 |        |  Docker containers:          |  |
|  |                 |        |  +------+ +------+ +------+  |  |
|  |                 |        |  |mysql | |mysql | |mysql |  |  |
|  |                 |        |  |:4001 | |:4002 | |:4003 |  |  |
|  |                 |        |  +------+ +------+ +------+  |  |
|  |                 |        |                              |  |
|  |                 |        |  mitosis daemon:             |  |
|  |                 |        |  +- REST API (:8400)         |  |
|  |                 |        |  +- idle monitor             |  |
|  +-----------------+        +------------------------------+  |
|                                                               |
|  Same VPC / Security Group allows EC2 -> RDS on port 3306    |
+---------------------------------------------------------------+

Team access:
  Developers connect to the daemon REST API remotely.
  They configure ~/.mitosis/config.yaml with the API URL + token.
  Branch MySQL ports (4001-4010) must also be reachable.
```

## Quick start (team members)

```bash
# Install
go install ./cmd/mitosis

# Configure (point to your team's mitosis daemon)
mitosis init

# Create a branch
mitosis branch create my-feature

# Connect
mysql -h <host> -P <port> -u root

# Clean up
mitosis branch delete my-feature
```

## Quick start (admin / server setup)

```bash
# Provision EC2 with Terraform
cd infra && terraform init && terraform apply

# SSH in and run setup
# Configure
mitosis init --server

# Start sync from RDS
mitosis sync

# Start daemon
mitosis daemon
```

## CLI reference

| Command | Description |
|---|---|
| `mitosis init` | Configure CLI to point at a remote mitosis daemon |
| `mitosis init --server` | Configure server-side settings (RDS source, ZFS pool, ports) |
| `mitosis sync` | Dump RDS to the base ZFS dataset via mydumper |
| `mitosis branch create <name>` | Create a ZFS clone and start a Docker MySQL container |
| `mitosis branch list` | List all branches with status and port info |
| `mitosis branch connect <name>` | Print or open a MySQL connection to a branch |
| `mitosis branch delete <name>` | Stop the container and destroy the ZFS clone |
| `mitosis branch suspend <name>` | Stop the MySQL container but keep the ZFS clone |
| `mitosis branch resume <name>` | Restart a suspended branch's MySQL container |
| `mitosis status` | Show daemon health, base dataset info, and branch count |
| `mitosis daemon` | Start the REST API server and idle monitor |

## Project structure

```
mitosis/
  cmd/mitosis/          CLI entrypoint (cobra) and daemon command
  internal/
    api/                REST API server (chi router)
    branch/             Branch CRUD orchestration, port pool, state persistence
    client/             HTTP client for CLI-to-daemon communication
    config/             YAML config loading
    mysql/              Docker-based MySQL container lifecycle
    sync/               RDS -> base dataset sync via mydumper
    zfs/                ZFS snapshot and clone operations (os/exec)
  infra/                Terraform for EC2 + EBS provisioning
  scripts/              Host setup scripts
  bin/                  Pre-built binaries
  docs/                 Design docs and specifications
```

## Testing

```bash
go test ./...
```

Unit tests live alongside each package (e.g., `internal/zfs/zfs_test.go`). These test logic in isolation using interfaces and mocks. Integration tests that require a real ZFS pool, Docker, or MySQL are gated behind build tags or skipped when the required infrastructure is not present.

## Infrastructure

Terraform configuration lives in `infra/`. It provisions an EC2 instance (r6g.xlarge) with an EBS gp3 volume for the ZFS pool, security groups, and IAM roles.

```bash
# Bring up
cd infra && terraform init && terraform apply

# Tear down
cd infra && terraform destroy
```

Sensitive values (RDS credentials, VPC IDs) go in `infra/terraform.tfvars`, which is not committed.

## Current limitations (v0)

- MySQL only (Aurora MySQL tested against ~28 GB)
- Single EC2 host (no horizontal scaling)
- No continuous replication (dump-only sync)
- No TLS on the REST API
- Max 10 concurrent branches
- See `docs/v1-learnings.md` for production hardening notes

## License

Apache 2.0
