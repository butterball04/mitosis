# Mitosis First Public OSS Release Specification

> Proposed release: `v0.3.0`
> Status: Draft for review
> Scope: Self-hosted AWS RDS/Aurora MySQL 8.0 branching for developers, coding agents, and CI
> Last updated: 2026-07-10

## Implementation update: production onboarding

Implemented on 2026-07-11:

- `admin host init|install-service` for a private host without source admin credentials;
- read-only `admin source preflight` with TLS identity, source-mode, GTID, binlog, and role-grant gates;
- non-executing `admin source grants` with host-scoped SQL and password placeholders;
- atomic `admin source configure` using env/file/SSM secret references;
- `admin sync plan` with source size, concurrency, duration assumption, and live ZFS capacity;
- mandatory `admin sync init --confirm` start gate;
- portable `admin client bundle` and `mitosis configure --bundle` onboarding;
- source TLS CA verification in mydumper, source inspection, replication setup, and repair;
- nonzero host-health exit status and fail-closed legacy source-user provisioning;
- Terraform IAM inputs for exact SSM parameter/KMS ARNs and AWS CLI installation.

These items close the source-onboarding portion of the release gate. Per-user
scoped API tokens, persisted operations, automated API SSM tunnel lifecycle,
data masking, and the complete clean AWS destroy/recreate rehearsal remain
separate release gates; this implementation must not be represented as the
entire `v0.3.0` gate passing.

## 1. Executive Summary

The first public Mitosis release should be a focused, self-hosted MySQL product:

> Deploy Mitosis inside an existing AWS VPC, continuously replicate an RDS or Aurora MySQL source into a private branch host, and give developers, agents, and CI disposable database branches without exposing source credentials or public database ports.

The current repository already contains the core engine:

- ZFS snapshots and copy-on-write branch datasets
- Per-branch Docker MySQL runtimes
- A Go CLI and REST API
- Per-branch credentials
- API TLS support
- Sync state and progress reporting
- Branch TTL and idle suspension
- A single-port MySQL proxy prototype
- Terraform for a single AWS branch host
- Prometheus metric definitions

The release work is therefore not a rewrite. It is a hardening and productization program that connects the existing components into one reproducible, private, agent-safe workflow.

This specification intentionally adopts the strongest workflow ideas documented by Ardent without copying its hosted control plane. In particular:

- Connector preflight must be separate from connector creation and must not mutate the source.
- Long-running work must be resumable and observable through persisted operations.
- Branch creation and deletion must be idempotent for agents and CI.
- Machine output must be a stable contract rather than formatted terminal text.
- A stable proxy endpoint must resume suspended branches automatically.
- Production-data selection and anonymization must be first-class settings.
- The documentation must include complete agent and CI workflows.

Reference material:

- [Ardent connector lifecycle](https://docs.tryardent.com/cli/connectors)
- [Ardent branch lifecycle](https://docs.tryardent.com/cli/branches)
- [Ardent agent workflow](https://docs.tryardent.com/workflows/ai-agents)
- [Ardent CI workflow](https://docs.tryardent.com/workflows/ci-cd)
- [Ardent security model](https://docs.tryardent.com/security)
- [Ardent architecture](https://docs.tryardent.com/architecture)

## 2. Versioning Decision

The repository is already tagged `v0.2.0`. The first public open-source release should therefore be `v0.3.0`, not `v0.1.0`.

`v0.3.0` communicates:

- the product remains pre-1.0;
- the public release contains breaking cleanup of internal configuration and command behavior;
- existing private deployments need an explicit migration path;
- the team is not yet promising multi-host availability or broad MySQL compatibility.

Release candidates should be tagged `v0.3.0-rc.1`, `v0.3.0-rc.2`, and so on. The final release is cut only after every release gate in this document passes on a clean AWS deployment.

## 3. Release Objective

### 3.1 Primary outcome

A new user with:

- an AWS account;
- AWS CLI credentials;
- Terraform;
- an existing RDS MySQL 8.0 or Aurora MySQL 3 cluster;
- permission to deploy an EC2 instance, EBS volume, security groups, IAM role, and SSM resources;

can go from a clean clone to an agent-usable branch without manually SSHing into the host, editing YAML, exposing public database ports, or sharing the source database password with an agent.

Initial data copy time is excluded from the onboarding target because it depends on database size and network throughput. All other setup should take less than 15 minutes of operator time.

After initial sync is ready, branch creation should complete in less than 10 seconds at the documented reference size, subject to MySQL startup time on the selected instance type.

### 3.2 Release gate

The release is ready only when a clean-room user can complete all of the following:

1. Clone the public repository and run the documented build and test commands.
2. Deploy Mitosis privately into an existing VPC with one `terraform apply`.
3. Enroll the local CLI through AWS SSM without SSH or public ingress.
4. Preflight the MySQL source without modifying it or storing its credentials.
5. Apply or review the exact privilege and configuration remediation produced by preflight.
6. Create the connector and start the initial copy as a persisted background operation.
7. Observe copy progress, replication state, lag, snapshot age, and actionable errors.
8. Create a branch only after the replica and snapshot satisfy the configured freshness policy.
9. Run a test process or coding agent against that branch without exposing source credentials.
10. Let the branch suspend and reconnect through the same proxy route.
11. Delete the branch idempotently and verify that its container, ZFS dataset, port, credentials, and state are removed.
12. Upgrade from the current `v0.2.0` config and state without losing existing branch data.
13. Destroy the test deployment using the documented teardown procedure.

No manual repair step may be hidden in maintainer knowledge. If the clean-room run needs a workaround, that workaround is either implemented or documented before release.

## 4. Scope

### 4.1 Supported in `v0.3.0`

- AWS RDS MySQL 8.0
- Aurora MySQL 3.x
- One Mitosis installation per branch host
- One configured MySQL connector per installation
- One private EC2 branch host
- Ubuntu LTS on amd64 and arm64 where all required packages are verified
- EBS-backed ZFS
- MySQL logical dump/load followed by binlog replication
- Direct network access over an existing private network
- AWS SSM Session Manager transport for operators, developers, agents, and CI
- Developer CLI workflows
- Headless, scoped API-token workflows
- Branch TTL, suspend, resume, delete, diff, and migration verification
- Database/table selection and branch initialization SQL
- Prometheus metrics and structured logs

### 4.2 Explicit non-goals

- PostgreSQL
- A hosted Mitosis control plane
- Web UI
- Organizations, invitations, SSO, SCIM, or billing
- Multiple connectors per installation
- Multi-host scheduling
- High availability or automatic branch-host failover
- Kubernetes
- Multi-region replication
- Autoscaling branch compute
- Guaranteed production-equivalent performance testing
- Anonymous public access to production-derived data
- MCP as a release blocker

MCP remains a post-release integration. The CLI, stable JSON, URL-only output, and `mitosis exec` are sufficient for the first agent workflow.

## 5. Personas and Jobs

### 5.1 Operator

The operator owns AWS and source database access.

Jobs:

- deploy and upgrade the branch host;
- prove the source is safe and compatible before setup;
- configure least-privilege source users;
- monitor sync, replication, storage, and failures;
- issue and revoke scoped client tokens;
- define data-selection, TTL, freshness, and masking policies.

The operator may see source credentials. Developers and agents must not.

### 5.2 Developer

The developer needs a branch without understanding ZFS, Docker, RDS security groups, or branch ports.

Jobs:

- enroll a target once;
- create, inspect, connect to, and delete branches;
- run migrations and tests against a branch;
- reconnect after idle suspension;
- understand snapshot freshness before trusting results.

### 5.3 Coding agent

The agent receives a narrowly scoped way to create and use disposable branches.

Jobs:

- create or reuse a task branch;
- receive a branch DSN only, never a source DSN;
- run commands with the branch DSN injected into an environment variable;
- fail closed if branch creation, masking, or freshness checks fail;
- delete the branch when the task is complete.

### 5.4 CI job

The CI job needs deterministic, non-interactive behavior.

Jobs:

- authenticate using an expiring scoped token;
- create a uniquely named branch idempotently;
- receive stable JSON or a URL-only response;
- run tests;
- delete the branch in an always-run cleanup step;
- safely resume polling after a timeout.

## 6. Current-State Assessment

| Area | Reusable implementation | Release-blocking gap |
|---|---|---|
| CLI | Cobra command tree, human/JSON output, `--url`, branch commands, diff, verify | Client initialization is hidden/deprecated incorrectly; no target model, `info`, `exec`, tunnel lifecycle, or versioned JSON schema |
| API | `/api/v1`, structured errors, branch and sync routes, bearer auth | One shared token, no scopes, request IDs, idempotency keys, persisted operations, body limits, or server timeouts |
| Connector | MySQL connector types, syncer, sync manager, setup provisioner | Connector registry is not wired into daemon behavior; preflight is only a TCP dial; setup mutates source and accepts admin passwords |
| Sync | mydumper/myloader pipeline, progress fields, phase state machine | Replication credentials are resolved but ignored; configurable paths and sync values are hard-coded; force/retry can reuse stale partial dumps |
| Freshness | Snapshot metadata, manual snapshot API, age rendering | Scheduled snapshot is a TODO; manual snapshot does not update latest state; `snap-init` age becomes zero; replication status is not authoritative |
| Branches | ZFS clone, Docker runtime, generated credentials, TTL | Manager holds a global lock across slow I/O; delete ignores teardown errors; MySQL readiness and credential setup can fail silently |
| Suspension | Policy sweep and proxy resume prototype | Active connections always report zero, so active branches can suspend; proxy is disabled by default and fails race tests |
| Network | Direct API, SSH branch tunnel, proxy prototype | API must already be reachable before SSH tunneling; port range is exposed; no SSM transport; base replica is VPC-reachable |
| Security | API TLS, secret environment references, file permissions, branch passwords | Source passwords appear in process arguments; base has empty password; database traffic is not protected by a defined transport policy; tokens are unscoped |
| Persistence | Atomic JSON state and schema migration from v1 to v2 | State path is hard-coded; concurrent sync/state access is unsafe; no durable operations, token store, or audit events |
| Infrastructure | Valid Terraform, EBS/ZFS bootstrap, security group | Terraform does not install the released binary, configure SSM, create the RDS SG rule, or complete setup without SSH |
| Release | GoReleaser and Homebrew tap | No license; installer expects private GitHub assets while releases are disabled; no PR CI or standard public release artifacts |
| Docs | Getting started, troubleshooting, designs, product strategy | User docs contradict the current command tree and release flow; no private-VPC, agent, CI, security, API, upgrade, or limitations guide |

## 7. Target Architecture

```mermaid
flowchart LR
    U["Developer, agent, or CI"]
    CLI["Mitosis CLI"]
    SSM["AWS SSM sessions"]

    subgraph VPC["Customer VPC"]
        API["Mitosis API\n127.0.0.1:8400"]
        PROXY["MySQL branch proxy\n127.0.0.1:3306"]
        DAEMON["Mitosis daemon"]
        BASE["Private base replica\nDocker network only"]
        B1["Branch MySQL A"]
        B2["Branch MySQL B"]
        ZFS["EBS-backed ZFS\nbase + snapshots + clones"]
        RDS[("RDS or Aurora MySQL")]

        API --> DAEMON
        PROXY --> B1
        PROXY --> B2
        DAEMON --> BASE
        DAEMON --> ZFS
        RDS -->|"TLS dump + binlog replication"| BASE
        BASE --> ZFS
        ZFS --> B1
        ZFS --> B2
    end

    U --> CLI
    CLI --> SSM
    SSM --> API
    SSM --> PROXY
```

### 7.1 Network principles

- The EC2 host has no public IP by default.
- The Mitosis security group has no inbound rules by default.
- AWS SSM is the default operator and client transport.
- The private subnet must have outbound package and artifact access through a NAT gateway or an explicitly documented equivalent. SSM VPC endpoints alone do not provide access to Ubuntu packages, GitHub release artifacts, or the MySQL image registry.
- The API and proxy listen on loopback by default.
- Branch containers bind only to loopback or a private Docker network.
- The base replica is never exposed through an EC2 security-group rule.
- The source RDS security group accepts MySQL only from the Mitosis host security group.
- Direct/VPN access is supported as an explicit alternate target transport, not as the default.
- TLS verification is required from the branch host to the source database.
- SSM transport provides encryption for client-to-host traffic. Direct transport must require MySQL TLS before it can be documented as safe.

### 7.2 Process model

The daemon continues to be one Go process containing:

- REST API server;
- MySQL proxy;
- branch manager;
- sync and snapshot scheduler;
- replication monitor;
- policy sweeper;
- metrics server;
- persistent operation runner.

The product remains single-host. Process boundaries should not be introduced unless they materially improve failure isolation.

### 7.3 Storage model

- The base MySQL data directory lives in the configured ZFS base dataset.
- Snapshots are created only after the replication SQL thread is stopped and MySQL flush succeeds.
- Branches are ZFS clones of an eligible base snapshot.
- Branch quotas remain mandatory.
- The state database lives under the configured Mitosis data directory, not a hard-coded `/mitosis` path.
- Dump staging lives under a configurable path with capacity checks.

## 8. Resource Model

The OSS resource model is deliberately smaller than a hosted product:

```text
Installation
  └─ Connector (exactly one in v0.3.0)
       ├─ Sync state
       ├─ Snapshots
       ├─ Branch policy
       └─ Branches

Installation
  ├─ Targets (client-side connection profiles)
  ├─ API tokens
  ├─ Operations
  └─ Audit events
```

### 8.1 Installation

Represents one daemon, host, ZFS pool, and proxy endpoint.

Required fields:

- stable installation ID;
- config schema version;
- installation version;
- host identity;
- data directory;
- ZFS pool and datasets;
- API and proxy listener settings;
- creation and last-upgrade timestamps.

### 8.2 Connector

Represents one source MySQL server and its selection, sync, and branch initialization policies.

Required fields:

- connector ID and friendly name;
- type `mysql`;
- sanitized source identity: host, port, server UUID, engine, version;
- secret references, never resolved secrets;
- selected databases and excluded tables;
- source TLS configuration;
- sync configuration;
- branch initialization SQL reference and checksum;
- lifecycle status;
- replication health and lag;
- last successful snapshot.

### 8.3 Operation

Every long-running or destructive mutation is represented as a persisted operation.

```json
{
  "schema_version": 1,
  "id": "op_01J...",
  "type": "connector_initial_sync",
  "resource_id": "connector_default",
  "status": "running",
  "stage": "dumping",
  "progress_percent": 43,
  "result": null,
  "error": null,
  "idempotency_key": "...",
  "created_at": "2026-07-10T12:00:00Z",
  "updated_at": "2026-07-10T12:04:00Z"
}
```

Status values:

- `pending`
- `running`
- `completed`
- `failed`
- `cancelled`

Stages are operation-specific. Unknown stages must be tolerated by clients.

### 8.4 Branch

Required lifecycle states:

- `creating`
- `initializing`
- `running`
- `suspending`
- `suspended`
- `resuming`
- `deleting`
- `error`

`desired_status` and `actual_status` remain distinct. A branch is connectable only when actual status is `running` and its MySQL readiness probe succeeds.

## 9. Persistence Design

### 9.1 Decision

Replace the growing JSON state file with a transactional embedded store before adding operations, tokens, and audit events.

Recommended backend: `bbolt`.

Reasons:

- pure Go and compatible with static release binaries;
- transactional single-process persistence;
- natural fit for the single-host architecture;
- no external database to operate;
- simple backup by copying a consistent snapshot;
- prevents concurrent state writers from racing through separate mutexes.

Required buckets:

- `metadata`
- `connector`
- `sync`
- `snapshots`
- `branches`
- `operations`
- `idempotency`
- `tokens`
- `audit`

### 9.2 State migration

On first `v0.3.0` start:

1. Acquire an exclusive migration lock.
2. Detect the existing JSON state file.
3. Copy it to a timestamped backup without modifying the original.
4. Validate every branch record and referenced dataset.
5. Import v2 branch and sync state into the embedded store.
6. Mark legacy branches with missing credentials as `credentials_pending` as today.
7. Reconcile datasets and containers in report-only mode.
8. Commit the new store.
9. Write a migration marker containing source checksum and timestamp.
10. Leave the old state file in place until the operator runs an explicit cleanup command after verification.

Migration must be idempotent. Restarting after any pre-commit failure must not create duplicate state.

### 9.3 Audit events

Audit events are append-only records containing:

- event ID;
- timestamp;
- actor token ID and token name;
- action;
- resource type and ID;
- request ID;
- outcome;
- sanitized error code;
- source IP when meaningful;
- no passwords, tokens, DSNs, SQL contents, or resolved secret values.

## 10. Configuration Model

### 10.1 Server configuration

Target schema:

```yaml
schema_version: 3

installation:
  id: "mitosis-prod"
  data_dir: "/var/lib/mitosis"

connector:
  id: "connector-default"
  name: "production"
  type: "mysql"
  source:
    host: "db.cluster-abc.us-east-1.rds.amazonaws.com"
    port: 3306
    dump_user: "mitosis_dump"
    dump_password:
      aws_ssm: "/mitosis/prod/source/dump-password"
    replication_user: "mitosis_repl"
    replication_password:
      aws_ssm: "/mitosis/prod/source/replication-password"
    tls:
      mode: "verify_identity"
      ca_file: "/var/lib/mitosis/tls/aws-rds-global-bundle.pem"
  selection:
    include_databases: ["app", "billing"]
    exclude_tables: ["app.audit_log"]
  sync:
    workers: 4
    long_query_guard_seconds: 300
    snapshot_interval: "30m"
    snapshot_retention: 5
    max_replication_lag: "2m"
    max_snapshot_age: "45m"
  branches:
    init_sql_file: "/var/lib/mitosis/branch-init.sql"
    init_sql_sha256: "..."

storage:
  zfs_pool: "mitosis-pool"
  base_dataset: "mitosis-pool/base"
  branch_dataset_prefix: "mitosis-pool/branches"
  base_dir: "/mitosis/base"
  branch_dir: "/mitosis/branches"
  dump_dir: "/mitosis/dump"
  state_file: "/var/lib/mitosis/state.db"

runtime:
  image: "mysql:8.0.42@sha256:..."
  docker_network: "mitosis-net"
  base_port: 3307

api:
  listen: "127.0.0.1:8400"
  tls:
    mode: "self_signed"
    cert_file: "/var/lib/mitosis/tls/server.crt"
    key_file: "/var/lib/mitosis/tls/server.key"

proxy:
  enabled: true
  listen: "127.0.0.1:3306"
  routing_mode: "user"
  resume_timeout: "30s"
  max_connections: 200

policies:
  max_branches: 20
  default_ttl: "24h"
  idle_timeout: "10m"
  required_prefix: ""
  default_zfs_quota: "10G"

metrics:
  enabled: true
  listen: "127.0.0.1:9100"
```

### 10.2 Secret references

`SecretRef` must support exactly one of:

- `env`
- `file`
- `aws_ssm`
- `value`, accepted only for backward compatibility with a warning

Resolved values must not be marshalled, logged, included in diagnostics, or persisted in the state database.

External commands must receive passwords through protected temporary option files, environment variables supported safely by the tool, or standard input. Passwords must not appear in process arguments.

### 10.3 Client target configuration

```yaml
schema_version: 1
current_target: "prod"

targets:
  prod:
    transport: "ssm"
    aws:
      profile: "engineering"
      region: "us-east-1"
      instance_id: "i-0123456789abcdef0"
    api:
      remote_host: "127.0.0.1"
      remote_port: 8400
      local_host: "127.0.0.1"
    proxy:
      remote_host: "127.0.0.1"
      remote_port: 3306
      local_host: "127.0.0.1"
      preferred_local_port: 13306
    auth:
      token:
        env: "MITOSIS_TOKEN"
    tls:
      ca_cert_file: "~/.mitosis/targets/prod/ca.pem"
```

Direct targets replace the AWS block with explicit API and proxy addresses.

The environment-backed token above is the recommended CI form. Interactive bootstrap writes the exchanged token to `~/.mitosis/credentials/<target>.token` with mode `0600` and stores a `file` reference in the target config. The CLI must never write an inline token into the YAML file.

## 11. CLI Contract

### 11.1 Command groups

Developer commands:

```text
mitosis target add|list|use|remove|status
mitosis tunnel start|status|stop
mitosis create [name]
mitosis info <name>
mitosis connect <name>
mitosis exec <name> -- <command>
mitosis list
mitosis diff <name>
mitosis verify migration <file>
mitosis delete <name>
mitosis status
mitosis version
```

Operator commands:

```text
mitosis admin connector preflight mysql
mitosis admin connector create mysql
mitosis admin connector status
mitosis admin connector retry
mitosis admin connector settings list|set|remove
mitosis admin sync start|status|snapshot|repair
mitosis admin token create|list|revoke
mitosis admin audit list
mitosis admin health
mitosis admin daemon
mitosis admin migrate
```

### 11.2 Output rules

- Human output goes to stdout; progress and warnings go to stderr.
- `--json` returns one stable JSON document and no other stdout.
- Every JSON document includes `schema_version`.
- Clients must be told to ignore unknown fields.
- `--url` returns exactly one DSN plus newline.
- `--quiet` returns no stdout and communicates through exit status.
- `--url` and `--json` are mutually exclusive unless the command explicitly returns `{ "connection_string": ... }` for backward compatibility.
- Human output masks passwords inside both password fields and DSNs.
- Errors have stable exit codes and actionable hints.
- Missing DSNs are hard failures; commands must never fall back to a source URL.

### 11.3 `mitosis target add`

```bash
mitosis target add prod \
  --transport ssm \
  --aws-profile engineering \
  --region us-east-1 \
  --instance-id i-0123456789abcdef0 \
  --bootstrap-ssm-parameter /mitosis/prod/bootstrap
```

Behavior:

1. Validate AWS identity and SSM permissions.
2. Confirm that the instance is managed and online.
3. Open a temporary API session.
4. Validate API TLS and installation identity.
5. Retrieve and verify the bootstrap bundle, or validate a supplied client token for non-bootstrap enrollment, and show the resulting token scopes.
6. Store only secret references and non-sensitive target data.
7. Run remote status and print the next command.

### 11.4 `mitosis admin connector preflight`

```bash
MITOSIS_SOURCE_ADMIN_URL='mysql://...' \
mitosis admin connector preflight mysql \
  --source-url-env MITOSIS_SOURCE_ADMIN_URL \
  --databases app,billing
```

Preflight is executed by the branch host, not the developer laptop.

It must check:

- DNS and TCP reachability;
- TLS handshake and identity verification;
- authentication;
- engine and version compatibility;
- source role and server UUID;
- `log_bin`;
- `binlog_format=ROW`;
- `binlog_row_image`;
- GTID and file/position capabilities;
- binlog retention on RDS/Aurora;
- required dump privileges;
- required replication privileges;
- table readability;
- non-InnoDB tables;
- selected database existence;
- unsupported system schemas, events, routines, and object types;
- estimated logical size and required free ZFS capacity;
- duplicate connector identity.

Output contains:

- a pass/fail result for each check;
- detected provider and version;
- estimated source size;
- warnings about source impact;
- reviewable SQL to create or repair least-privilege users;
- RDS/Aurora console or SQL remediation where configuration is external;
- no password values.

Preflight never persists the supplied credentials or resolved secret. It must be safe to repeat.

Preflight persists a sanitized attestation containing the source identity hash, selection checksum, check results, and expiration time. The default validity window is one hour. It never persists the supplied URL, username/password pair, or resolved secret. Connector creation consumes this attestation so it can prove that the same source and selection passed recently.

Generated remediation SQL uses named password placeholders rather than embedding generated secrets. The operator creates or stores the two secrets through the chosen secret provider, substitutes them only in a protected administrative session, and then runs connector creation with secret references.

### 11.5 `mitosis admin connector create`

Creation requires a successful, non-expired preflight result for the same sanitized source identity and database selection.

```bash
mitosis admin connector create mysql \
  --name production \
  --source-host db.cluster-abc.us-east-1.rds.amazonaws.com \
  --dump-user mitosis_dump \
  --dump-password-ssm /mitosis/prod/source/dump-password \
  --replication-user mitosis_repl \
  --replication-password-ssm /mitosis/prod/source/replication-password \
  --databases app,billing
```

The command:

1. validates secret references without printing resolved values;
2. persists sanitized connector configuration;
3. creates a `connector_initial_sync` operation;
4. returns the operation ID immediately unless `--wait` is used;
5. polls with bounded exponential backoff when `--wait` is used;
6. can be safely rerun with the same idempotency key.

### 11.6 `mitosis create`

```bash
mitosis create agent-fix-login --ttl 2h --url
mitosis create pr-123 --json
```

Behavior:

1. Ensure target transport is active.
2. Fetch connector health.
3. Fail closed if replication or snapshot freshness policy is not satisfied.
4. Submit create with an idempotency key based on installation, branch name, snapshot, and explicit request key.
5. Poll the returned operation.
6. Create the ZFS clone and runtime.
7. Run branch initialization SQL before the branch becomes connectable.
8. Verify login using the generated credential.
9. Return a proxy-routed DSN.

The API returns logical routing credentials and the daemon-side proxy port. For an SSM target, the CLI rewrites the connection host and port to the active local SSM forwarding session before rendering the DSN. For a direct target, the CLI uses the target's configured proxy address. The daemon must not assume that its own loopback address is meaningful on the client machine.

For URL-returning commands on an SSM target, the CLI starts or reuses a managed background proxy tunnel before printing the URL. The tunnel is tied to the target rather than the invoking shell and is controlled with `mitosis tunnel status|stop`. `mitosis exec` instead owns a foreground tunnel for exactly the lifetime of its child process. A command must not print a localhost DSN whose forwarding session has already exited.

Flags:

- `--ttl <duration>`
- `--from <snapshot>`
- `--allow-stale`
- `--idempotency-key <key>`
- `--url`
- `--json`
- `--quiet`

`--allow-stale` must be visible in the audit event and response warning.

### 11.7 `mitosis info`

Returns branch metadata and, only for callers with `branch:connect`, the connection details. The branch name is required in `v0.3.0`; Mitosis does not add Ardent-style current-branch selection in this release.

```bash
mitosis info agent-fix-login
mitosis info agent-fix-login --url
mitosis info agent-fix-login --json
```

### 11.8 `mitosis exec`

```bash
mitosis exec agent-fix-login --env DATABASE_URL -- npm test
mitosis exec agent-fix-login --env DATABASE_URL -- claude
```

Behavior:

1. Start or reuse the target transport.
2. Resume the branch if required.
3. Obtain a current branch DSN.
4. Inject it into the named environment variable for the child process.
5. Never print the unmasked DSN unless explicitly requested.
6. Forward stdin, stdout, stderr, signals, and child exit code.
7. Keep SSM sessions alive until the child exits.
8. Optionally delete the branch on exit with `--delete-on-exit`.

### 11.9 `mitosis delete`

Deletion is idempotent.

The server does not remove branch state until it confirms:

- proxy no longer routes new sessions;
- runtime stopped and removed;
- ZFS dataset destroyed;
- port released;
- credentials invalidated;
- terminal audit event written.

Partial failure leaves the branch in `error` or `deleting` with retry guidance. Repeating delete resumes cleanup.

## 12. API Contract

### 12.1 Endpoints

Existing `/api/v1` remains the public prefix.

System:

```text
GET  /healthz
GET  /api/v1/status
GET  /api/v1/operations/{operation_id}
```

Connector:

```text
POST /api/v1/connector/preflight
POST /api/v1/connector
GET  /api/v1/connector
PUT  /api/v1/connector/settings
POST /api/v1/connector/retry
```

Sync:

```text
POST /api/v1/sync/start
GET  /api/v1/sync/status
POST /api/v1/sync/snapshot
POST /api/v1/sync/repair
```

Branches:

```text
POST   /api/v1/branches
GET    /api/v1/branches
GET    /api/v1/branches/{name}
POST   /api/v1/branches/{name}/connect
POST   /api/v1/branches/{name}/suspend
POST   /api/v1/branches/{name}/resume
DELETE /api/v1/branches/{name}
GET    /api/v1/branches/{name}/diff
```

Administration:

```text
POST   /api/v1/tokens
GET    /api/v1/tokens
DELETE /api/v1/tokens/{token_id}
GET    /api/v1/audit-events
```

### 12.2 Mutation semantics

- Mutating endpoints accept `Idempotency-Key`.
- Long-running work returns HTTP `202` and an operation document.
- A completed fast mutation may return its final resource with HTTP `200` or `201`, but repeated requests with the same key return the original result.
- Idempotency records are retained for at least the maximum branch TTL plus seven days.
- Delete of an already deleted branch returns a completed delete result, not `404`.

### 12.3 Error envelope

```json
{
  "schema_version": 1,
  "error": {
    "code": "snapshot_too_stale",
    "message": "latest eligible snapshot is 2h14m old",
    "status": 409,
    "retryable": false
  },
  "hint": "repair replication or run a snapshot after replication catches up",
  "request_id": "req_01J..."
}
```

Required stable codes include:

- `unauthorized`
- `forbidden`
- `invalid_request`
- `preflight_required`
- `connector_not_ready`
- `replication_unhealthy`
- `snapshot_too_stale`
- `branch_not_found`
- `branch_conflict`
- `operation_conflict`
- `capacity_exhausted`
- `runtime_failed`
- `storage_failed`
- `transport_unavailable`
- `internal_error`

### 12.4 Server safety

HTTP servers must configure:

- read-header timeout;
- read timeout;
- write timeout;
- idle timeout;
- maximum request-body sizes;
- graceful shutdown;
- panic recovery;
- request IDs;
- structured access logging with authorization and secrets redacted.

## 13. Authentication and Authorization

### 13.1 Token model

API tokens are random 32-byte values with a visible prefix, for example `mts_...`.

The server persists:

- token ID;
- SHA-256 token hash;
- name;
- created time;
- expiration;
- last-used time;
- scopes;
- optional required branch prefix;
- revoked time;
- creator token ID.

The plaintext token is returned once.

Token comparison uses constant-time operations. Revocation takes effect on the next request.

### 13.2 Scopes

Required scopes:

- `system:read`
- `connector:read`
- `connector:write`
- `sync:read`
- `sync:write`
- `branch:read`
- `branch:create`
- `branch:connect`
- `branch:delete`
- `branch:admin`
- `token:manage`
- `audit:read`

Preset roles are CLI conveniences, not a multi-tenant organization model:

| Preset | Scopes |
|---|---|
| `operator` | all scopes |
| `developer` | system read, branch read/create/connect/delete |
| `ci` | system read, branch read/create/connect/delete with required prefix and expiration |
| `viewer` | system, connector, sync, and branch read |

### 13.3 Bootstrap

Terraform must not put plaintext tokens in Terraform outputs or state.

On first boot:

1. The daemon generates a one-time bootstrap token.
2. The host stores it in an AWS SSM SecureString using its instance role.
3. The bootstrap bundle also contains the installation ID, API CA certificate, certificate fingerprint, and expiration. The CA certificate is public material, but bundling it lets the CLI establish trust without SSH or trust-on-first-use over an unauthenticated network.
4. Terraform outputs only the parameter name.
5. `mitosis target add --bootstrap-ssm-parameter <name>` retrieves it using the operator's AWS identity.
6. The CLI exchanges it for a named operator token through the local SSM API tunnel.
7. The daemon invalidates the bootstrap token and deletes or expires the SecureString value.

This makes AWS IAM the initial enrollment boundary without putting application credentials in Git, cloud-init, Terraform state, or shell history.

### 13.4 Data at rest

- Root and ZFS EBS volumes are encrypted, using an operator-supplied KMS key when configured.
- The embedded state store and interactive token files are mode `0600` and live under a mode `0700` directory.
- Source credentials are persisted only as secret references.
- API token plaintext is never persisted server-side.
- Branch passwords must remain recoverable so suspended branches can resume. In `v0.3.0` they are protected by host permissions and encrypted EBS rather than a separate application-encryption key.
- The security guide must state plainly that host-root or EBS-plaintext compromise exposes branch data and branch credentials. Application-level credential encryption is not presented as protection from a fully compromised branch host.

## 14. Connector and Sync Correctness

### 14.1 Credential separation

The syncer must have distinct dump and replication credential structures. It must be impossible for replication setup to accidentally reuse the dump user merely because both are represented by one legacy `SourceConfig`.

Target types:

```go
type SourceEndpoint struct {
    Host string
    Port int
    TLS  TLSClientConfig
}

type SourceCredentials struct {
    User     string
    Password secret.SecretRef
}

type MySQLSource struct {
    Endpoint    SourceEndpoint
    Dump        SourceCredentials
    Replication SourceCredentials
    Selection   SelectionConfig
}
```

### 14.2 External command runner

Introduce a tested command runner that:

- accepts a context and timeout;
- injects credentials without command-line arguments;
- captures bounded stdout and stderr;
- redacts secrets from returned errors;
- records structured duration and exit status;
- supports cancellation;
- can be mocked in unit tests.

All `mysql`, `mydumper`, `myloader`, `zfs`, `zpool`, and system commands should eventually use it. The release blocker is removal of secrets from MySQL-related process arguments.

### 14.3 Initial sync stages

Persisted stages:

1. `validating_source`
2. `preparing_dump`
3. `dumping`
4. `starting_base`
5. `loading`
6. `configuring_replication`
7. `waiting_for_replica`
8. `creating_snapshot`
9. `cleaning_up`
10. `completed`

Each stage defines:

- safe retry behavior;
- cleanup behavior;
- durable checkpoint data;
- operator-facing progress;
- error classification.

An existing dump is reusable only when a manifest proves it belongs to the same source server UUID, selection, connector config checksum, and sync operation. Presence of a `metadata` file alone is insufficient.

### 14.4 Replication monitoring

Poll and persist:

- IO thread running;
- SQL thread running;
- seconds behind source;
- current source binlog file and position;
- executed GTID set when enabled;
- last IO error number and message;
- last SQL error number and message;
- last successful poll time.

The monitor updates Prometheus metrics and connector health.

### 14.5 Snapshot eligibility

A scheduled or manual snapshot is eligible only when:

- sync state is ready;
- IO and SQL threads are running;
- replication lag is known and at or below `max_replication_lag`;
- `STOP REPLICA SQL_THREAD` succeeds;
- the SQL thread reaches a confirmed stopped state;
- `FLUSH TABLES` and engine log flush succeed;
- the ZFS snapshot succeeds;
- `START REPLICA SQL_THREAD` succeeds;
- replication returns to a healthy state.

Snapshot metadata includes:

- ZFS name;
- created time stored separately from the name;
- source binlog file and position;
- GTID set where available;
- replication lag before stop;
- connector config checksum;
- branch-init SQL checksum;
- eligibility status.

Do not infer authoritative age exclusively from snapshot naming conventions.

### 14.6 Connector health

Health states:

- `initializing`
- `healthy`
- `degraded`
- `unhealthy`
- `error`

`healthy` requires:

- initial sync complete;
- base MySQL ready;
- IO and SQL replication threads running;
- lag within policy;
- eligible snapshot within age policy;
- sufficient ZFS free space;
- scheduler and monitor heartbeats current.

Branch creation is blocked for `unhealthy` and `error`. It is blocked for `degraded` unless the only reason is explicitly overridable staleness and the caller passes `--allow-stale`.

## 15. Branch Runtime and Proxy

### 15.1 Runtime changes

- Bind base MySQL only to the Docker network or loopback.
- Bind branch backends only to loopback or Docker network.
- Pin the MySQL image by digest.
- Add CPU and memory limits with documented defaults.
- Use a real MySQL authenticated readiness check.
- Make remote-user creation and password rotation return errors.
- Verify the generated credential before marking a branch running.
- Remove stale `auto.cnf` safely and test server UUID uniqueness.
- Stop ignoring container stop/remove errors.

### 15.2 Idle detection

Replace the current constant-zero connection count with one of:

1. proxy-owned active connection counts per branch; and
2. a MySQL process-list check as a reconciliation fallback.

The proxy is authoritative for routed clients. A branch cannot be suspended while the proxy reports an active connection.

### 15.3 Proxy hardening

Release requirements:

- no data races under `go test -race`;
- bounded global and per-branch connections;
- context-aware resume and backend dialing;
- correct listener shutdown;
- authentication-plugin compatibility with the pinned MySQL image;
- no credential logging;
- predictable MySQL error packets;
- readiness polling with bounded backoff;
- metrics per branch without unbounded label cardinality;
- integration tests against supported clients.

Supported-client smoke matrix:

- MySQL CLI
- Go `go-sql-driver/mysql`
- Node `mysql2`
- Python `PyMySQL`
- Prisma MySQL connector

The initial routing mode remains user-based (`root__branch`) because it works without custom driver options. SNI routing remains deferred until end-to-end MySQL TLS is designed.

## 16. AWS Deployment

### 16.1 Terraform module inputs

Required:

- AWS region
- VPC ID
- private subnet ID
- source RDS security-group ID
- instance type
- ZFS EBS size and optional IOPS/throughput
- Mitosis release version
- architecture or an AMI selector

Network prerequisite:

- the selected private subnet has outbound internet access through NAT for package, release artifact, and container-image downloads; or
- the operator supplies a pre-baked AMI and private artifact/image mirrors through a future advanced path.

The default `v0.3.0` path assumes NAT egress and validates it during bootstrap. Building a fully endpoint-only, air-gapped installation is out of scope.

Optional:

- KMS key IDs
- custom tags
- direct/VPN client CIDRs, disabled by default
- existing instance profile
- log retention

An SSH key pair must not be required for the default deployment.

### 16.2 Terraform resources

- Mitosis EC2 security group
- ingress rule on the source RDS security group from the Mitosis security group
- EC2 instance without public IP
- encrypted root volume
- encrypted ZFS EBS volume
- EBS attachment
- IAM role and instance profile
- least-privilege SSM managed-instance permissions
- permissions to read configured source secret parameters
- permission to write/delete only the installation bootstrap parameter
- CloudWatch log group where enabled

### 16.3 Bootstrapping

Cloud-init/user-data must be idempotent and perform:

1. package installation;
2. EBS device identification using volume identity, not first-unused-device fallback;
3. existing filesystem/pool safety checks;
4. ZFS pool and dataset creation;
5. Docker installation and private network creation;
6. pinned Mitosis release download and checksum verification;
7. pinned MySQL image pull;
8. server config generation;
9. TLS generation;
10. bootstrap token generation;
11. systemd installation using the actual binary path;
12. daemon start;
13. readiness verification;
14. completion marker and actionable failure logging.

Terraform waits for the SSM instance to become online and for a Mitosis readiness check before reporting success, within a bounded timeout.

### 16.4 Outputs

Safe outputs:

- instance ID;
- private IP;
- security-group ID;
- SSM bootstrap parameter name;
- target-add command without secrets;
- status command;
- CloudWatch or SSM diagnostics command;
- teardown warning.

Never output plaintext API tokens, database credentials, or a command containing them.

## 17. Demo Experience

The existing demo installation can accelerate evaluation, but its long-lived configuration must not be placed in the public repository.

### 17.1 First release demo

Provide:

```bash
mitosis demo configure --token-env MITOSIS_DEMO_TOKEN
mitosis create demo-agent-task --ttl 30m --url
```

Demo constraints:

- synthetic, non-customer data only;
- separate demo installation from production-derived environments;
- scoped demo tokens;
- maximum one active branch per token;
- mandatory 30-minute TTL;
- storage and query-resource limits;
- no connector, sync, token-management, or audit scopes;
- rate limiting;
- automatic namespace prefix;
- prominent notice that the demo is disposable.

Initially, maintainers may issue short-lived demo tokens manually. Anonymous token issuance is not a `v0.3.0` requirement because it introduces a hosted identity and abuse-prevention service.

### 17.2 Local demo

A full macOS Docker Compose demo is not promised because ZFS is a core server dependency. Document a Linux-only loopback-ZFS developer environment for contributors, and clearly distinguish it from the AWS production path.

## 18. Observability and Diagnostics

### 18.1 Remote status

`mitosis status` reports server truth, including:

- installation ID and version;
- connector status and reasons;
- replication IO/SQL thread state;
- replication lag;
- latest eligible snapshot and age;
- next scheduled snapshot;
- active operation count;
- branch counts by state;
- proxy state and active connections;
- ZFS used, free, and capacity percentage;
- last scheduler, monitor, and policy heartbeat;
- warnings and recovery commands.

The CLI must not label the system healthy merely because sync phase is not `error`.

### 18.2 Doctor split

- `mitosis doctor` checks local client prerequisites: AWS CLI, Session Manager plugin, target config, CA file, token resolution, and tunnel availability.
- `mitosis admin health` calls remote diagnostic endpoints and checks daemon dependencies, config, Docker, ZFS, source connectivity, replication, snapshots, proxy, and storage.
- Diagnostic commands exit non-zero when required checks fail. A separate `--report-only` flag can force exit zero for exploratory use.

### 18.3 Required metrics

- API requests and latency
- operation counts, duration, and failures by type
- sync phase, duration, bytes, tables, throughput, and ETA
- replication IO/SQL state
- replication lag
- snapshot age, duration, and failures
- scheduler heartbeat
- branches by state
- create/resume/suspend/delete durations and failures
- active proxy connections
- ZFS total, used, free, and per-branch quota ratio

Existing metric collectors must be wired to real transitions and not remain definitions without updates.

## 19. Documentation Deliverables

Public documentation must contain:

1. README with product promise, limitations, architecture, five-minute demo, and AWS quickstart.
2. Installation guide for binary, Homebrew, and source builds.
3. AWS private-VPC deployment guide.
4. RDS MySQL guide.
5. Aurora MySQL guide.
6. Connector preflight reference with every check and remediation.
7. Initial sync and recovery guide.
8. Developer branch workflow.
9. Agent workflow with copyable prompts for Claude Code, Cursor, and Codex.
10. CI workflow with a complete GitHub Actions example.
11. Data selection and anonymization guide.
12. Security and threat-model guide.
13. CLI reference generated or verified against the command tree.
14. REST API and error-code reference, preferably from OpenAPI.
15. Metrics and operations guide.
16. Upgrade guide from `v0.2.0`.
17. Backup, restore, and disaster-recovery limitations.
18. Troubleshooting runbook.
19. Contributor development environment.
20. `llms.txt` documentation index.

Repository governance files:

- `LICENSE` using Apache-2.0 unless the owner deliberately chooses another license before implementation;
- `CONTRIBUTING.md`;
- `CODE_OF_CONDUCT.md`;
- `SECURITY.md` with private vulnerability reporting;
- issue templates;
- pull-request template;
- support policy;
- release and compatibility policy.

## 20. Testing Strategy

### 20.1 Required local and PR checks

```bash
go test ./...
go test -race ./...
go vet ./...
test -z "$(gofmt -l $(rg --files -g '*.go'))"
terraform -chdir=infra fmt -check
terraform -chdir=infra validate
```

Add pinned lint and security tools through a reproducible script or Make target rather than relying on arbitrary developer-global versions.

### 20.2 Unit tests

Required new coverage:

- config v3 validation and migration;
- secret resolution and redaction;
- token hashing, scopes, expiration, and revocation;
- operation persistence and idempotency;
- connector preflight check classification;
- dump manifest matching;
- replication status parsing;
- freshness policy;
- snapshot failure and SQL-thread recovery;
- branch initialization success and failure;
- state migration;
- target transport configuration;
- command output and exit codes.

### 20.3 Host integration tests

Run on a disposable Ubuntu host with:

- loopback-backed ZFS pool;
- source MySQL container configured for row binlogs;
- Mitosis base and branch containers;
- real mydumper and myloader;
- daemon and proxy.

Happy-path test:

1. preflight source;
2. create connector;
3. complete initial sync;
4. insert on source and observe replica catch-up;
5. take eligible snapshot;
6. create branch;
7. verify branch contains the source row;
8. mutate branch and prove source is unchanged;
9. suspend branch;
10. reconnect through proxy and auto-resume;
11. delete branch;
12. verify cleanup.

### 20.4 Fault-injection tests

- daemon restart during every initial-sync stage;
- stale partial dump;
- bad dump credentials;
- bad replication credentials;
- replication IO failure;
- replication SQL failure;
- excessive lag;
- snapshot command failure;
- SQL-thread restart failure;
- ZFS pool nearly full;
- branch quota exceeded;
- Docker startup failure;
- branch credential setup failure;
- branch initialization SQL failure;
- daemon restart during create/delete;
- SSM session termination during `mitosis exec`;
- repeated create/delete with same idempotency key;
- token expiry and revocation during polling.

### 20.5 AWS acceptance test

An automated or operator-run release test must create a fresh VPC fixture, deploy the module, establish SSM transport, connect to a MySQL source inside the VPC, complete the golden path, and destroy the environment.

The exact commands and observed timings become a release artifact. Secrets and account identifiers are redacted.

### 20.6 Upgrade test

Start a real `v0.2.0` fixture containing:

- server config;
- sync state;
- at least one running branch;
- at least one suspended branch;
- ZFS snapshots and clones.

Upgrade to the release candidate and verify:

- config migration;
- state migration;
- credential preservation;
- proxy routing;
- suspend/resume;
- new snapshot creation;
- rollback instructions before state cleanup.

## 21. Delivery Plan

Estimates below are planning ranges for one experienced Go/AWS engineer. Parallel work can shorten calendar time, but phase exit criteria remain sequential where dependencies exist.

### Phase 0: Product and release contract

Estimated effort: 2-3 engineering days.

Deliverables:

- approve this specification;
- choose Apache-2.0 or another license;
- confirm tested MySQL and AWS matrix;
- accept `v0.3.0` as the public version;
- freeze new feature work outside release scope;
- convert every release requirement into tracked issues;
- establish labels: `release-blocker`, `security`, `correctness`, `dx`, `docs`, `infra`.

Exit criteria:

- no unresolved scope question changes the target architecture or public command contract.

### Phase 1: Persistence, operations, and auth foundation

Estimated effort: 1-1.5 weeks.

Primary packages:

- new `internal/store`
- new `internal/operation`
- expanded `internal/auth`
- updates to `internal/branch/state*`
- API middleware updates

Deliverables:

- bbolt store and migrations;
- v2 JSON import;
- persisted operation model;
- idempotency store;
- scoped, expiring, revocable tokens;
- audit events;
- request IDs and hardened HTTP server settings;
- legacy shared token accepted temporarily as an operator token with warning.

Exit criteria:

- restart-safe operation and token tests pass under race detector;
- a `v0.2.0` state fixture migrates idempotently.

### Phase 2: Connector preflight and sync correctness

Estimated effort: 1.5-2 weeks.

Primary packages:

- `internal/connectors/mysql`
- `internal/config`
- `internal/secret`
- `internal/setup`
- CLI admin commands

Deliverables:

- connector preflight engine;
- non-mutating remediation output;
- config v3 and secret providers;
- separate dump/replication credentials;
- safe external command runner;
- dump manifest and restart checkpoints;
- replication monitor;
- eligible snapshot workflow;
- real scheduled snapshots;
- freshness policy and health reasons;
- configurable paths and sync values fully honored.

Exit criteria:

- fresh setup succeeds using the users produced by remediation SQL;
- wrong replication credentials fail with correct classification;
- stale or unhealthy replicas block branch creation;
- the existing demo's snapshot freshness is reported accurately.

### Phase 3: Branch lifecycle and proxy hardening

Estimated effort: 1-1.5 weeks.

Primary packages:

- `internal/branch`
- `internal/mysql`
- `internal/proxy`
- API branch handlers

Deliverables:

- branch state machine;
- create/delete operations and idempotency;
- correct error propagation and cleanup;
- authenticated MySQL readiness and credential verification;
- branch initialization SQL;
- fail-closed anonymization behavior;
- proxy enabled by default;
- proxy race fixes and supported-client tests;
- proxy-derived per-branch activity;
- base and branch binding hardening;
- pinned MySQL image and resource limits.

Exit criteria:

- branch create, suspend, wake-on-connect, and delete pass end-to-end;
- active proxy sessions prevent idle suspension;
- `go test -race ./...` passes.

### Phase 4: Private AWS deployment and SSM transport

Estimated effort: 1.5-2 weeks.

Primary areas:

- `infra/` refactor into a documented module/example
- `infra/user-data.sh`
- new `internal/transport/ssm`
- client target config
- target, tunnel, and exec CLI commands

Deliverables:

- private EC2 deployment;
- IAM and SSM setup;
- RDS SG-to-SG rule;
- release binary installation;
- idempotent host bootstrap;
- one-time bootstrap token enrollment;
- API and proxy SSM sessions;
- `mitosis target`;
- `mitosis tunnel`;
- `mitosis exec`;
- direct transport compatibility.

Exit criteria:

- the operator completes deployment and enrollment without SSH;
- no inbound rule is required on the Mitosis host;
- a test process runs through `mitosis exec` against a branch.

### Phase 5: CLI contract, demo, and observability

Estimated effort: 1 week.

Primary areas:

- `cmd/mitosis`
- `internal/client`
- `internal/metrics`
- existing demo environment

Deliverables:

- `info`, stable JSON schemas, human masking, exit-code contract;
- corrected client initialization and deprecations;
- remote status and local/remote doctor split;
- real metric updates;
- scoped demo workflow using synthetic data;
- sample agent and CI tokens;
- shell completion validation.

Exit criteria:

- commands behave identically in human, JSON, quiet, and URL-only contract tests;
- demo branch creation does not expose admin capabilities;
- metrics and status reflect injected replication and snapshot failures.

### Phase 6: Documentation, CI, and release candidate

Estimated effort: 1-1.5 weeks.

Deliverables:

- all documentation in section 19;
- OSS governance files;
- PR CI and release workflow;
- public GitHub release assets;
- install script and Homebrew validation;
- host integration test automation;
- AWS clean-room run;
- upgrade test;
- `v0.3.0-rc.1`.

Exit criteria:

- a person who did not implement Mitosis completes the release gate using only public documentation;
- every defect found in the clean-room run is fixed or explicitly accepted as a documented limitation by the owner;
- release checklist is fully green.

### Expected total

Serial estimate: 7-10 engineering weeks.

With two engineers dividing core correctness from AWS/CLI/documentation work: approximately 5-7 calendar weeks, assuming access to an RDS/Aurora test fixture and no major proxy protocol redesign.

These are planning estimates, not commitments. Phase 2, Phase 3, and Phase 4 contain the largest technical uncertainty.

## 22. Dependency and Critical Path

```mermaid
flowchart LR
    P0["Phase 0\ncontract"] --> P1["Phase 1\nstore + operations + auth"]
    P1 --> P2["Phase 2\nconnector + sync"]
    P1 --> P3["Phase 3\nbranch + proxy"]
    P1 --> P4["Phase 4\nAWS + SSM"]
    P2 --> P5["Phase 5\nCLI + demo + observability"]
    P3 --> P5
    P4 --> P5
    P5 --> P6["Phase 6\ndocs + release candidate"]
```

Critical path:

1. Persisted state and operations
2. Correct replication and eligible snapshots
3. Hardened proxy and branch lifecycle
4. Private SSM connectivity
5. Clean-room acceptance

Documentation can proceed alongside implementation after Phase 0, but examples are not final until CLI and API contract tests pass.

## 23. Issue Breakdown

Suggested epics and initial issues:

### Epic A: OSS release engineering

- Add license and governance files
- Add Makefile and pinned tool bootstrap
- Add PR CI
- Convert release workflow to public GitHub Releases
- Rewrite public installer for archives and checksums
- Validate Homebrew formula from public artifacts
- Add changelog and compatibility policy

### Epic B: State and operations

- Introduce bbolt store
- Import v2 JSON state
- Add operation resource and runner
- Add idempotency middleware/store
- Add audit events
- Add request IDs and server timeouts

### Epic C: Auth

- Token storage and hashing
- Scope middleware
- Token CRUD API and CLI
- Expiration/revocation tests
- One-time AWS bootstrap enrollment
- Legacy token migration

### Epic D: MySQL connector

- Preflight check framework
- RDS/Aurora detection
- Grant/remediation renderer
- Config v3 and secret providers
- Separate dump and replication credentials
- Safe MySQL command runner
- Dump manifest and recovery
- Replication health monitor
- Snapshot eligibility and scheduler
- Freshness policy

### Epic E: Branch engine

- Branch lifecycle states
- Create/delete operation conversion
- Error-safe cleanup
- Authenticated readiness
- Branch credential verification
- Branch init SQL and checksum
- Selection and anonymization documentation
- Resource limits

### Epic F: Proxy

- Fix listener races
- Per-branch active connection counts
- Authentication plugin compatibility
- Shutdown and timeout hardening
- Supported-client integration suite
- Metrics

### Epic G: AWS and transport

- Private Terraform defaults
- IAM/SSM resources
- RDS SG rule
- Safe EBS identification
- Idempotent bootstrap
- Target config
- SSM API tunnel
- SSM proxy tunnel
- Tunnel lifecycle CLI
- Exec CLI

### Epic H: Product UX

- Correct client setup command
- Add target commands
- Add info command
- Stable JSON schemas
- Mask human DSNs
- Remote status redesign
- Doctor split
- Demo restrictions and workflow

### Epic I: Documentation and acceptance

- AWS quickstart
- MySQL provider guides
- Agent and CI guides
- Security and threat model
- API/OpenAPI reference
- Upgrade guide
- Contributor environment
- Host integration tests
- AWS clean-room script and report

## 24. Release Traceability

| Release-gate step | Primary requirements | Phase |
|---|---|---|
| Clone and test | OSS release engineering, PR CI | 0, 6 |
| Private `terraform apply` | AWS deployment | 4 |
| SSM enrollment | Bootstrap auth, target transport | 1, 4 |
| Non-mutating preflight | MySQL preflight | 2 |
| Least-privilege remediation | Preflight renderer, secret model | 2 |
| Persisted initial copy | Operations, dump manifest, sync stages | 1, 2 |
| Observe health and freshness | Replication monitor, metrics, status | 2, 5 |
| Fresh branch | Eligibility policy, branch state machine | 2, 3 |
| Agent/test execution | Proxy, SSM, `mitosis exec` | 3, 4 |
| Wake after suspension | Proxy activity and auto-resume | 3 |
| Idempotent cleanup | Delete operation and reconciliation | 1, 3 |
| Upgrade from `v0.2.0` | Config/state migration | 1, 6 |
| Teardown | Terraform and documentation | 4, 6 |

## 25. Release Checklist

### Legal and repository

- [ ] License chosen and committed
- [ ] README describes the real supported scope
- [ ] Contribution, conduct, security, and support policies present
- [ ] No secrets, state files, certificates, binaries, or account identifiers tracked
- [ ] Public issue and PR templates present

### Build and quality

- [ ] Clean clone builds with documented Go version
- [ ] Unit tests pass
- [ ] Race tests pass
- [ ] Vet and formatting pass
- [ ] Terraform formatting and validation pass
- [ ] Dependency and secret scans pass
- [ ] Host integration suite passes

### Correctness

- [ ] Dedicated replication credential is used
- [ ] Initial sync is restart-safe
- [ ] Replication health is authoritative
- [ ] Scheduled snapshots execute
- [ ] Snapshot metadata is persisted
- [ ] Stale snapshots block branch creation by default
- [ ] Branch init SQL is fail-closed
- [ ] Delete never loses track of partially cleaned resources

### Security

- [ ] No source or API secret appears in process arguments
- [ ] No base-replica ingress
- [ ] No public host ingress by default
- [ ] Source TLS verifies identity
- [ ] Branch credentials are unique
- [ ] API tokens are scoped, expiring, and revocable
- [ ] Human output masks secrets
- [ ] Logs and audit events contain no secrets
- [ ] Demo uses synthetic data and restricted tokens

### Product workflow

- [ ] Terraform installs and starts Mitosis
- [ ] SSM enrollment works without SSH
- [ ] Preflight provides actionable remediation
- [ ] Connector setup reports progress and operation ID
- [ ] Create returns stable URL/JSON
- [ ] Proxy wakes suspended branch
- [ ] `mitosis exec` injects DSN and forwards exit status
- [ ] CI example cleans up after failure
- [ ] Upgrade fixture succeeds
- [ ] Clean-room release gate succeeds

### Distribution

- [ ] Release candidate published on GitHub
- [ ] Archives and checksums verified on all supported OS/architectures
- [ ] Installer verified without repository credentials
- [ ] Homebrew installation verified
- [ ] Release notes include limitations and migration instructions
- [ ] Final tag is immutable

## 26. Risks and Mitigations

### Proxy protocol compatibility

Risk: user-based handshake routing may not work across every MySQL authentication plugin and driver.

Mitigation:

- pin the supported MySQL image;
- test the client matrix early in Phase 3;
- retain direct backend connection as an operator-only diagnostic path;
- do not promise unsupported clients before tests exist.

### Initial sync recovery complexity

Risk: restart-safe dump/load/replication setup becomes a large state machine.

Mitigation:

- persist explicit stages and manifests;
- distinguish resumable stages from restart-from-clean stages;
- build fault injection before adding optimization;
- prefer correct restart over clever partial reuse.

### SSM user experience

Risk: Session Manager plugin availability and subprocess lifecycle vary across developer machines and CI.

Mitigation:

- make local doctor validate all prerequisites;
- wrap SSM behind a transport interface;
- provide `mitosis exec` as the simplest lifecycle owner;
- retain direct/VPN transport for teams that already have private connectivity.

### Production-data exposure

Risk: a branch is isolated from production but can still contain sensitive production data.

Mitigation:

- make selection and branch initialization explicit during connector setup;
- run init SQL before returning credentials;
- fail closed on initialization error;
- provide scoped tokens, audit events, TTL, quotas, and documentation;
- never describe an unmasked branch as universally safe for agents.

### Single-host durability

Risk: losing the EC2 host or EBS volume can destroy the base and branches.

Mitigation:

- document the single-host availability model;
- make the source database the system of record;
- provide rebuild instructions;
- preserve EBS by default on accidental instance replacement where practical;
- defer snapshot backup/restore to a post-release milestone unless required by an early adopter.

## 27. Deliberate `v0.3.0` Tradeoffs

The release remains achievable by making these constraints explicit:

- One connector per installation instead of projects and organizations.
- AWS SSM plus NAT egress as the supported golden path instead of every private-network topology.
- bbolt on one host instead of an external control-plane database.
- User-based MySQL proxy routing instead of SNI or driver-specific attributes.
- Branch initialization SQL after cloning instead of source-side masking.
- Encrypted EBS and host permissions for branch credentials instead of a separate application-encryption service.
- Manually issued demo tokens instead of anonymous hosted sign-up.
- CLI and `mitosis exec` agent integration instead of MCP.
- Documented single-host recovery instead of high availability.

These are product boundaries, not hidden omissions. Each must appear in public limitations and security documentation.

## 28. Decisions Required Before Phase 1

1. Confirm Apache-2.0 as the license, or select MIT deliberately.
2. Confirm the supported source matrix: RDS MySQL 8.0 and Aurora MySQL 3.x only.
3. Confirm whether amd64, arm64, or both are release-gated server architectures.
4. Approve bbolt as the embedded state store.
5. Approve SSM as the default private transport.
6. Approve user-based MySQL proxy routing for `v0.3.0`.
7. Set default policies:
   - maximum replication lag;
   - maximum snapshot age;
   - branch TTL;
   - idle timeout;
   - maximum branches;
   - default ZFS quota.
8. Decide whether branch initialization SQL is optional with a warning or mandatory for connectors explicitly marked agent-accessible.
9. Identify the clean-room reviewer who did not implement the release.
10. Identify the AWS account and RDS/Aurora fixture used for release acceptance.

## 29. Post-release Milestones

Items that should follow `v0.3.0` but must not delay it:

- MCP server built on the stable API and scope model
- AWS Secrets Manager provider in addition to SSM Parameter Store
- Automated anonymous demo enrollment with abuse controls
- Source-side masking before data reaches the base replica
- ZFS backup and restore
- Multiple connectors per installation
- Tailscale or WireGuard transport provider
- MySQL TLS termination and SNI routing at the proxy
- OIDC and team identity
- Multi-host scheduling and high availability
- PostgreSQL connector, only when prioritized separately

The stable operation, target, token, connector, and branch contracts introduced in `v0.3.0` are the foundation for these later features.
