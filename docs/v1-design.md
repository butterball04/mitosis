# mitosis v1 Design

> Detailed implementation design for `mitosis` v1, with the current repository treated as v0.

## 1. Purpose

This document translates the product strategy into an implementable v1 for the existing Go codebase.

v1 is the first production-credible OSS release. It does not attempt to ship the managed control plane. It does not add PostgreSQL yet. Instead, it hardens the current MySQL-first implementation, introduces a connector architecture, and makes the system ready for PostgreSQL in v2.

This means:

- `v0` = current repository behavior
- `v1` = hardened OSS release for AWS RDS / Aurora MySQL
- `v2` = add AWS RDS / Aurora PostgreSQL via the connector framework

## 2. Goals

v1 must:

- Keep the shipped connector scope to AWS RDS / Aurora MySQL only.
- Introduce connector boundaries so PostgreSQL can be added in v2 without a control-plane rewrite.
- Make the daemon safe enough for real team usage.
- Make sync and snapshot behavior reliable enough to trust as infrastructure.
- Make the CLI and docs line up with what the product actually does.

## 3. Non-Goals

The following are explicitly out of scope for v1:

- PostgreSQL connector implementation
- Multi-tenant cloud control plane
- Organizations, teams, projects, SSO, or RBAC
- Hosted UI
- SQL query execution APIs for arbitrary remote queries
- Fine-grained audit logging beyond structured operational logs
- Multi-host scheduling or horizontal branch placement
- Generic self-hosted Postgres, Neon, Supabase, or other non-AWS connectors

## 4. v0 Inventory

The current repository already provides:

- Cobra CLI with branch lifecycle commands
- REST API with bearer-token auth
- Branch lifecycle orchestration in `internal/branch`
- ZFS snapshot and clone operations in `internal/zfs`
- MySQL container lifecycle via Docker in `internal/mysql`
- Initial sync and partial replication flow in `internal/sync`
- Local JSON state persistence in `internal/branch/state.go`
- AWS-first infrastructure under `infra/`

The main v0 issues that v1 must address are:

- MySQL logic is spread across shared packages with no connector abstraction.
- Credentials are stored in plaintext config and branches use empty-password root access.
- The API is HTTP-only and uses a single shared token.
- State versioning exists in name only.
- Snapshot scheduling is partially stubbed.
- The README and design docs promise commands that are not fully implemented.
- Connection UX for laptop users is incomplete.

## 5. v1 Principles

### 5.1 Safety before breadth

Core security and reliability work comes before new engines.

### 5.2 Connector-first internals

Even though v1 only ships MySQL, every new feature should land behind boundaries that reduce coupling.

Important caution:

- v1 should not freeze a large "universal connector lifecycle" interface based on MySQL alone.
- We do not yet know that PostgreSQL will fit the same sync and runtime phases.
- The goal in v1 is not to perfectly abstract all future engines.
- The goal in v1 is to isolate MySQL-specific code so PostgreSQL can be added later without rewriting the whole product.

### 5.3 Engine-agnostic product surface

The CLI, daemon, state model, and future cloud control plane should speak in terms of connectors, environments, and branches, not MySQL-specific assumptions.

### 5.4 Preserve the current operator mental model

v1 should still feel like a single-host branch appliance for OSS users. We are hardening and restructuring, not replacing the product.

## 6. v1 Feature Set

v1 consists of nine implementation features:

1. Connector abstraction foundation
2. Secure config, secrets, and `init`
3. TLS-enabled API transport
4. Per-branch credentials
5. Reliable sync, replication, and base runtime
6. Snapshot lifecycle and state migrations
7. Connectivity UX: `connect_host` and tunnel mode
8. Metrics and health visibility
9. CLI and documentation surface cleanup

Each feature below defines the design needed in the codebase.

## 7. Feature 1: Connector Abstraction Foundation

### 7.1 Problem in v0

`internal/mysql` and `internal/sync` encode MySQL assumptions directly into branch lifecycle behavior. This makes PostgreSQL support in v2 harder than it needs to be.

### 7.2 v1 Goal

Create connector boundaries in v1 while shipping only one connector: `mysql`.

This does not mean defining the final cross-engine interface up front. It means introducing the minimum stable seams that are clearly useful even with one engine.

### 7.3 Design

Add a new package:

- `internal/connector`

This package defines the minimum needed to route work by connector type:

```go
type Type string

const (
    TypeMySQL Type = "mysql"
)
```

The only required connector-wide interface in v1:

```go
type Connector interface {
    Type() Type
    DisplayName() string
    ValidateServerConfig(ctx context.Context, cfg *config.ServerConfig) error
}
```

That's it for v1. `Descriptor`, `CapabilitySet`, and `FormatConnection` are deferred — they are speculative abstractions with no second consumer. Connection formatting stays in the MySQL connector (it knows MySQL DSN syntax) and can be extracted into the interface in v2 when PostgreSQL needs a different format.

The registry and type routing are the essential pieces: they let the product dispatch to the right connector at startup without MySQL-specific imports in shared code.

Introduce a registry:

- `internal/connector/registry.go`

v1 registers only:

- `internal/connectors/mysql`

### 7.4 Workflow design instead of universal lifecycle

For v1, do not require every engine to implement a single `Syncer` or `Runtime` interface with methods like:

- `InitialSync`
- `TakeSnapshot`
- `StartBase`
- `StartBranch`

Those names describe the current MySQL implementation, not a proven engine-neutral model.

Instead, use this rule:

- Shared product flows stay generic.
- Engine workflows remain engine-owned until at least a second connector exists.

Concretely:

- `internal/branch` may depend on a small branch runtime contract because branch create/delete/suspend/resume is a real product primitive.
- Sync and replication orchestration should stay inside `internal/connectors/mysql` in v1.
- Snapshot semantics should remain connector-owned in v1.
- Base runtime semantics should remain connector-owned in v1.

This gives us the right kind of extensibility:

- the product can route work by connector type
- MySQL code is isolated
- PostgreSQL is free to introduce a different internal workflow in v2

without forcing PostgreSQL into MySQL-shaped phases.

### 7.5 Proven shared interfaces only

The only cross-engine interfaces we should commit to in v1 are the ones the product clearly needs regardless of engine.

Recommended shared contracts:

```go
type BranchRuntime interface {
    CreateBranch(ctx context.Context, req CreateBranchRequest) (*BranchRuntimeInstance, error)
    DeleteBranch(ctx context.Context, branchName string) error
    SuspendBranch(ctx context.Context, branchName string) error
    ResumeBranch(ctx context.Context, branchName string) (*BranchRuntimeInstance, error)
    IsBranchReady(ctx context.Context, branchName string) bool
    GetActiveConnections(ctx context.Context, branchName string, port int) (int, error)
}
```

This is a product-level contract, not a full connector lifecycle contract. It exists because the branch manager already needs these operations.

Everything else should remain connector-private until PostgreSQL implementation teaches us what the real abstraction should be.

### 7.6 Migration from v0 packages

Refactor without changing the user-facing product shape:

- Move MySQL-specific sync logic behind the MySQL connector.
- Keep existing `internal/mysql` runtime code but treat it as a MySQL branch runtime implementation.
- Keep `internal/zfs` generic.
- Keep `internal/branch` generic and make it depend only on the proven branch runtime contract instead of directly on MySQL assumptions.
- Do not attempt to generalize MySQL replication and snapshot orchestration yet.

### 7.7 Config impact

Server config must now declare a connector:

```yaml
connector:
  type: "mysql"
```

This is mandatory in v1, even though MySQL is the only supported value. That makes PostgreSQL a clean additive change in v2.

### 7.8 Testing

Add:

- connector registry tests
- MySQL connector config validation tests
- branch manager tests with connector-backed runtime mocks

## 8. Feature 2: Secure Config, Secrets, and `init`

### 8.1 Problem in v0

The current config loader supports plaintext credentials only, and the product docs mention `mitosis init` and `mitosis init --server` while the CLI does not yet implement them.

### 8.2 v1 Goal

Add:

- a client setup command
- a server setup command
- secret references instead of plaintext-only config

### 8.3 Config model split

Split config structures into:

- `config.ClientConfig`
- `config.ServerConfig`

Shared top-level `config.Config` loading may remain for compatibility, but v1 code should prefer explicit client/server structs.

### 8.4 Secret reference design

Add a new package:

- `internal/secret`

Supported secret sources in v1:

- inline plaintext, for backward compatibility and local development only
- environment variable reference

AWS Secrets Manager and other external secret stores are deferred to post-v1. v1 is a single-host OSS release — env vars are the standard secret injection mechanism for that deployment model (systemd `EnvironmentFile`, Docker `--env-file`, etc.). Adding a Secrets Manager client increases implementation and dependency burden without changing the core story.

Suggested type:

```go
type SecretRef struct {
    Value string `yaml:"value,omitempty"`
    Env   string `yaml:"env,omitempty"`
}
```

The struct is designed so additional sources (e.g., `AWS *AWSSecretRef`) can be added later without breaking existing configs.

Resolution rules:

- Exactly one source may be set.
- `Value` is allowed for migration and local development, but warnings should be logged on server startup.
- `Env` resolves from process environment.

### 8.5 Server config shape

```yaml
connector:
  type: "mysql"

source:
  host: "mydb.abc123.us-east-1.rds.amazonaws.com"
  port: 3306
  version: "8.0"

  dump_user: "mitosis_dump"
  dump_password:
    env: "MITOSIS_DUMP_PASSWORD"

  replication_user: "mitosis_repl"
  replication_password:
    env: "MITOSIS_REPL_PASSWORD"

host:
  zfs_pool: "mitosis-pool"
  zfs_dataset: "mitosis-pool/base"
  branch_dataset_prefix: "mitosis-pool/branches"
  data_dir: "/mitosis/base"
  branch_dir: "/mitosis/branches"
  dump_dir: "/mitosis/dump"
  advertise_address: "10.0.1.50"

branches:
  port_range_start: 4001
  port_range_end: 4050
  idle_timeout_minutes: 60
  max_branches: 20
  default_zfs_quota: "10G"   # per-branch ZFS quota; MySQL gets ENOSPC when exceeded

docker:
  image: "mysql:8.0"   # official MySQL image; v1 does not require a custom image
  network: "mitosis-net"

api:
  listen: "0.0.0.0:8400"
  token:
    env: "MITOSIS_API_TOKEN"
  tls:
    mode: "self_signed"
    cert_file: "tls/server.crt"    # relative to data dir
    key_file: "tls/server.key"

sync:
  parallelism: 4
  snapshot_interval_minutes: 30
  snapshot_retention: 5
  long_query_guard_seconds: 300
```

Note: `source.database` is intentionally absent. v1 always branches the entire instance minus system databases. Single-database scoping is deferred — MySQL replication filtering has too many edge cases (cross-DB queries, FK references) to half-specify.

System databases (`mysql`, `information_schema`, `performance_schema`, `sys`) are always excluded from dump. This is not configurable — exposing it as a toggle would let users accidentally overwrite branch-local grants and user tables.

### 8.6 Client config shape

```yaml
api:
  url: "https://mitosis.example.internal:8400"
  token:
    env: "MITOSIS_API_TOKEN"
  ca_cert_file: "~/.mitosis/ca.pem"

connect:
  host: "127.0.0.1"
  tunnel:
    enabled: false
    ssh_user: "ubuntu"
    ssh_host: "bastion.example.internal"
    local_host: "127.0.0.1"
```

### 8.7 Port allocation design

Suspended branches release their ports. Port is a runtime property, not a branch identity.

**Why ports are not stable:** The alternative — reserving ports for suspended branches — means suspended branches consume capacity even though they're not running. With a 50-port range and idle timeout enabled, a team would quickly exhaust ports on paper while most branches sit idle. Releasing ports keeps the capacity model honest.

**Product impact:** Connection info changes after suspend/resume. This is a deliberate tradeoff. Mitigation:

- The `connect` endpoint always returns the current port. Clients should fetch fresh connection info, not cache it.
- `mitosis branch connect` always shows the live port. Scripts should call `mitosis branch connect --url` to get a current DSN rather than hardcoding ports.
- The CLI and docs must make clear that ports are ephemeral. Connection strings include the branch name (the stable identity), not the port.

Port allocation on branch create or resume:

1. Pick the lowest available port in the configured range.
2. If the chosen port is in `TIME_WAIT` (check with a bind attempt), skip it and try the next.
3. If no ports are available, return a clear error with the current branch count and range.

This handles rapid delete/create cycles where `TIME_WAIT` lingers.

### 8.8 Idle timeout design

`idle_timeout_minutes` controls auto-suspension of idle branches. A branch is idle when it has zero active MySQL connections for the configured duration.

Measurement: the daemon connects to each running branch's MySQL instance and runs `SHOW PROCESSLIST`, counting non-system connections (excluding `event_scheduler`, `system user`, and the monitoring connection itself). This is polled on a 30-second interval. When a branch has had zero non-system connections for `idle_timeout_minutes`, it is auto-suspended.

Docker stats is not a valid alternative — it reports container-level resource usage, not MySQL connection count.

Setting `idle_timeout_minutes: 0` disables auto-suspension.

Auto-suspended branches behave identically to manually suspended branches — they release their port and can be resumed via `mitosis branch resume`.

### 8.9 `mitosis init`

Add:

- `mitosis init`
- `mitosis init --server`

`mitosis init` writes client config:

- API URL
- token reference
- CA certificate path
- optional `connect.host`
- optional SSH tunnel defaults

`mitosis init --server` writes server config:

- connector type
- source connection settings
- dump and replication users
- secret references
- advertise address
- TLS configuration

### 8.10 Validation behavior

`mitosis init --server` runs checks but treats failures as warnings, not blockers. The config file is just YAML — refusing to write it doesn't protect against anything. Common setup scenarios (e.g., writing config before the RDS instance is provisioned, or before ZFS is formatted) require the config to exist first.

Checks run by `init --server` (warnings only):

- source TCP connectivity
- Docker availability
- ZFS availability
- dump and restore tools present
- connector-specific source checks

The real validation gates are:

- `mitosis daemon` refuses to start if hard requirements (ZFS, Docker) are missing.
- `mitosis sync init` refuses to run if the source is unreachable.

Add a dedicated validation command:

- `mitosis doctor`

`mitosis doctor` runs all checks and reports pass/fail with actionable messages. It blocks nothing — it is a diagnostic tool, not a gate.

### 8.11 File layout

v1 uses a single root directory for all server-side state. This avoids split-brain between system paths (`/etc/`) and home paths (`~/`) and keeps the single-host appliance model simple.

Server (all under one root, default `/var/lib/mitosis`):

```
/var/lib/mitosis/
  server.yaml          # server config
  state.json           # branch + sync state
  tls/
    ca.key
    ca.pem
    server.key
    server.crt
```

Override the root via `--data-dir` flag or `MITOSIS_DATA_DIR` env var.

Client (all under `~/.mitosis/`):

```
~/.mitosis/
  config.yaml          # client config
  ca.pem               # CA cert for TLS verification
```

Override the client config via `--config` flag or `MITOSIS_CONFIG` env var.

Precedence: flag > env var > default path. If no config file exists and the command requires one, print a clear error pointing to `mitosis init`.

### 8.12 Compatibility

v1 should continue reading the old config keys:

- `source.user`
- `source.password`
- `api.token` as string

These should be converted internally into the new config model with warnings.

## 9. Feature 3: TLS-Enabled API Transport

### 9.1 Problem in v0

The API uses plaintext HTTP.

### 9.2 v1 Goal

All daemon API traffic should use TLS by default.

### 9.3 Design

Add:

- `api.tls.mode`
- `api.tls.cert_file`
- `api.tls.key_file`
- optional `api.ca_cert_file` on the client

Supported modes:

- `self_signed`
- `provided`
- `disabled`

Default for server init:

- `self_signed`

### 9.4 Certificate generation and lifecycle

`mitosis init --server` with `tls.mode: self_signed` auto-generates:

- a self-signed CA key and certificate
- a server key and certificate signed by that CA

Default paths (under server data dir):

- CA: `<data-dir>/tls/ca.key`, `<data-dir>/tls/ca.pem`
- Server: `<data-dir>/tls/server.key`, `<data-dir>/tls/server.crt`

Default validity: 1 year.

Startup behavior:

- If certs are missing and mode is `self_signed`, refuse startup with a clear message pointing to `mitosis init --server`.
- If certs are within 30 days of expiry, log a warning on every startup.
- No auto-rotation in v1. Rotation is manual: re-run `init --server` or replace certs.

Client trust flow:

- `mitosis init` accepts `--ca-cert <path>` to copy or reference the CA cert.
- The operator must transfer `ca.pem` from server to client machines. This is explicit and auditable.
- `--insecure-skip-tls-verify` exists for local development only.

### 9.5 Server behavior

- When TLS is enabled, use `ListenAndServeTLS`.
- Refuse startup if configured cert files are missing.

### 9.6 Client behavior

- Load CA cert if configured.
- Support `--insecure-skip-tls-verify` for local development only.

### 9.7 Authentication

v1 keeps bearer-token auth. No RBAC changes are required in v1.

### 9.8 Testing

Add:

- HTTPS client tests
- self-signed server startup tests
- missing certificate failure tests

## 10. Feature 4: Per-Branch Credentials

### 10.1 Problem in v0

Branches run with `MYSQL_ALLOW_EMPTY_PASSWORD=1` and the runtime tries to make `root@'%'` available with an empty password.

### 10.2 v1 Goal

Every branch gets a generated password at creation time.

### 10.3 Design

Branch state gains credentials:

```go
type BranchCredentials struct {
    Username   string    `json:"username"`
    Password   string    `json:"password"`
    CreatedAt  time.Time `json:"created_at"`
}
```

`Branch` gains:

```go
Credentials BranchCredentials `json:"-"`
```

Storage rules:

- Credentials are stored in the same state file as branch metadata. The `json:"-"` tag controls API serialization only — a custom marshal/unmarshal includes credentials in the on-disk file. This avoids a second file while the `0600` permissions already protect the state file.
- Never include credentials in list or status API responses.
- Include credentials only in create and connect response flows.

Migration from v0:

- Existing branches that were created with empty root passwords are marked `credentials_pending` during state v1→v2 migration.
- On next resume (or on daemon reconciliation), the daemon generates a password, applies it to the running MySQL instance, and clears the `credentials_pending` flag.
- Empty-password branches are not grandfathered. This is a security feature — leaving a carve-out defeats the purpose.

Credential rotation:

- v1 does not ship a rotation endpoint. Rotation = delete branch + create branch.
- This is documented as the expected path. A dedicated `POST /branches/{name}/rotate-credentials` can be added in a later release if demand warrants it.

Runtime changes:

- Replace empty-password startup with `MYSQL_ROOT_PASSWORD=<generated>`.
- Remove best-effort empty-password root mutation.
- Add explicit post-start login verification using the generated credential.

### 10.4 Branch naming validation

Branch names become ZFS dataset names and Docker container names. Both have restrictions. v1 must enforce:

- lowercase alphanumeric, hyphens, and underscores only
- must start with a letter
- max 63 characters
- no consecutive hyphens
- names `base`, `main`, and `default` are reserved

Validation lives in the `internal/branch` package as a domain function (`branch.ValidateName`), not in the API layer. This ensures consistent rules regardless of entry point (API, CLI, internal callers, future non-HTTP interfaces). The API and CLI call this function and surface its errors in their respective formats.

### 10.5 API changes

Existing branch lifecycle endpoints remain.

Add a dedicated connect endpoint:

- `POST /api/v1/branches/{name}/connect`

Response:

```json
{
  "name": "feat-1",
  "host": "10.0.1.50",
  "port": 4002,
  "username": "root",
  "password": "generated-secret",
  "connection_string": "mysql://root:...@10.0.1.50:4002"
}
```

Creation response may also include credentials for convenience.

### 10.6 CLI changes

`mitosis branch connect <name>` should:

- print a masked connection summary by default
- support `--url`
- support `--shell`, passing credentials via `--defaults-extra-file` (a temporary file with `0600` permissions, deleted after the subprocess exits). `MYSQL_PWD` is deprecated in MySQL 8.0+ and visible in `ps` output on some systems.

### 10.7 Testing

Add:

- credential generation tests
- redaction tests for list/status APIs
- connection flow tests
- runtime login verification tests

## 11. Feature 5: Reliable Sync, Replication, and Base Runtime

### 11.1 Problem in v0

The sync path is partially implemented, but several critical production behaviors are missing or fragile.

### 11.2 v1 Goal

Make MySQL sync and snapshot creation reliable enough for production-like usage.

Important constraint:

- v1 should improve the MySQL flow as MySQL.
- v1 should not assume PostgreSQL will eventually use the same flow.

### 11.3 Base runtime separation

The base replica should stop being treated as a branch.

This should be implemented as MySQL-connector-owned orchestration in v1, not as a universal engine interface.

For v1:

- `internal/connectors/mysql` owns base runtime startup and reconciliation.
- status models may expose generic fields like `healthy`, `replication_running`, and `lag_seconds`.
- the internal control flow remains connector-specific.

This avoids overloading branch semantics for the base dataset while also avoiding a premature cross-engine runtime abstraction.

### 11.4 MySQL sync requirements

For v1, the MySQL connector must:

- use separate dump and replication users
- exclude MySQL system databases from dump
- use `--no-locks` with `--trx-consistency-only` (RDS does not support `FLUSH TABLES WITH READ LOCK`, so `--no-locks` is required; `--trx-consistency-only` ensures InnoDB transactional consistency within the dump)
- expose `long_query_guard_seconds`
- validate source connectivity before starting
- parse and persist replication position metadata
- expose replication health

### 11.5 Snapshot behavior

Snapshot creation must:

1. verify base runtime is healthy
2. briefly stop the SQL thread
3. record the replication position
4. take a ZFS snapshot
5. resume SQL thread
6. prune old snapshots according to retention

Each snapshot records its replication position (GTID set or binlog file/position) as ZFS user properties on the snapshot dataset. This metadata is used to report branch freshness (how far behind production a branch is).

Automatic snapshots: when `snapshot_interval_minutes` is set and sync state is `ready`, the daemon runs `sync snapshot` on that interval. This is a simple timer in the daemon, not a cron job. If a snapshot fails, it is retried on the next interval.

### 11.5.1 Branch creation and snapshot selection

When a branch is created, it clones the most recent snapshot by default. A future enhancement could allow `--snapshot <name>` to choose a specific snapshot, but v1 always uses the latest.

Branch freshness = snapshot age + replication lag at snapshot time. The `connect` response should include a `snapshot_age` or `data_as_of` field so developers know how stale their branch is.

### 11.5.2 `long_query_guard_seconds`

Before starting a dump, the sync process checks `SHOW PROCESSLIST` for queries running longer than `long_query_guard_seconds`. If any are found, the dump is deferred and a warning is logged. This prevents the dump from competing with long-running analytical queries or migrations. The check is advisory — it delays the dump start, it does not kill queries.

### 11.6 Sync state machine

Sync state is tracked explicitly and persisted in the state file (see `SyncState` in section 12.4):

```
idle → dumping → loading → replicating → ready
  ↑                                        |
  └──────────── error ←────────────────────┘
```

When entering the `error` state, `error_class` is set to indicate which phase failed (`"dump"`, `"load"`, or `"replication"`). This drives which recovery operations are valid.

Rules:

- `sync init` transitions from `idle` or `error` to `dumping`. It refuses to run if state is `replicating` or `ready` unless `--force` is passed (which triggers a full re-sync from scratch).
- `sync snapshot` is only valid in state `ready`.
- `sync repair` is only valid when `phase == "error"` AND `error_class == "replication"`. For dump or load errors, repair returns `400` with a message directing the operator to `sync init --force`.
- `sync status` is always valid and returns the current phase, error class, and error detail.

Concurrency: mutating sync operations (`init`, `snapshot`, `repair`) are serialized with a mutex at the API level. Concurrent requests return `409 Conflict`. No queuing.

### 11.7 Sync API

Add:

- `POST /api/v1/sync/init`
- `GET /api/v1/sync/status`
- `POST /api/v1/sync/snapshot`
- `POST /api/v1/sync/repair`
- `GET /api/v1/snapshots`

These APIs are product APIs, not evidence of a final engine-internal interface. In v1 they are implemented by the MySQL connector. In v2, PostgreSQL may satisfy the same user-facing APIs with different internal steps.

### 11.8 `sync repair` scope

`sync repair` has a narrow definition in v1: it reconnects MySQL replication when the replica IO or SQL thread has stopped (e.g., after a network blip, source failover, or transient error).

It does not:

- re-dump or re-load data
- fix a corrupted base dataset
- resolve schema drift

If the base dataset is corrupted or replication is unrecoverable, the answer is `sync init --force` (full re-sync). `repair` is not a magic "fix everything" button.

### 11.9 CLI

Add subcommands:

- `mitosis sync init`
- `mitosis sync status`
- `mitosis sync snapshot`
- `mitosis sync repair`

### 11.10 Progress reporting

`sync init` should report high-level phase updates. Mechanism: the CLI polls `GET /api/v1/sync/status` on an interval (e.g., every 2 seconds) and renders phase transitions. The API does not stream — it returns the current sync phase and any available progress metadata (e.g., tables completed, bytes loaded). This keeps the API simple and stateless.

Phases reported:

- dump started
- tables completed (with count)
- load started
- load completed
- replication started
- first snapshot created

### 11.11 Testing

Add:

- mydumper arg tests
- metadata parsing tests
- replication status parsing tests
- snapshot pause/resume tests
- sync API tests

## 12. Feature 6: Snapshot Lifecycle and State Migrations

### 12.1 Problem in v0

State versioning is nominal, naming is inconsistent, and state is only reliably persisted on shutdown.

### 12.2 v1 Goal

Introduce durable state evolution and stable snapshot naming.

### 12.3 Snapshot naming

Standardize on:

- `snap-YYYYMMDD-HHMMSS` in UTC

All code paths must use the same formatter. UTC is mandatory — if hosts are in different timezones or timezone config changes, local-time snapshots would sort incorrectly or collide.

### 12.4 State version 2

Introduce a new state schema:

```go
type stateFileV2 struct {
    Version   int                 `json:"version"`
    Connector string              `json:"connector"`
    Sync      SyncState           `json:"sync"`
    Branches  map[string]*Branch  `json:"branches"`
}

type SyncState struct {
    Phase       SyncPhase `json:"phase"`        // idle, dumping, loading, replicating, ready, error
    ErrorClass  string    `json:"error_class"`   // "", "dump", "load", "replication"
    ErrorDetail string    `json:"error_detail"`  // human-readable error message
    StartedAt   time.Time `json:"started_at"`
    CompletedAt time.Time `json:"completed_at"`
}

type Branch struct {
    // ... existing fields ...
    Credentials        BranchCredentials `json:"-"`      // API serialization excludes; custom disk marshal includes
    CredentialsPending bool              `json:"credentials_pending"` // true for v0 branches awaiting credential generation
}
```

`SyncState.ErrorClass` enables `sync repair` to make request-time decisions: repair is only attempted when `error_class == "replication"`. Dump or load errors require `sync init --force`.

Migration behavior:

- if state version is `1`, upgrade in memory and rewrite as `2`
- if state version is missing, treat as `1`
- if state version is newer than supported, fail startup with a clear error
- on v1→v2 upgrade, set `sync.phase` to `idle` (operator must re-run `sync init`) and set `credentials_pending: true` on all existing branches

### 12.5 Persistence rules

Persist state after every mutating operation:

- create
- delete
- suspend
- resume
- credential rotation
- reconciliation changes

Shutdown persistence remains as a fallback, not the primary durability path.

Atomic write protocol: all state file writes must use write-to-temp-then-rename (`os.Rename` is atomic on POSIX). Never write directly to the state file — a crash mid-write would corrupt it.

### 12.6 File permissions

State file and temp file must use `0600`.

### 12.7 Reconciliation changes

v1 reconciliation has two modes:

**Report mode (default):** On daemon startup, reconciliation detects inconsistencies and logs them at WARN level but takes no destructive action. The daemon still starts — it just warns about orphan datasets, stale state entries, and missing containers. This is the safe default during a release that changes naming rules, state schema, and config layout simultaneously.

Detected issues:

- orphan ZFS datasets with no matching state entry
- stale state entries whose ZFS datasets no longer exist
- branches whose containers are gone (marked as `suspended` in state — this is non-destructive and is applied even in report mode)
- connector metadata needing rehydration (applied in report mode)

**Cleanup mode (`--reconcile-cleanup`):** Explicitly opted-in via daemon flag. Performs the actual deletions:

- removes orphan ZFS datasets
- removes stale state entries
- persists all changes

Cleanup mode still applies safety guards:

- log every destructive action at WARN level before performing it
- never delete a dataset created less than 5 minutes ago (protects against races with in-progress branch creation)
- reconciliation runs only on daemon startup, not continuously

The expectation is that operators run in report mode first, review the warnings, then restart with `--reconcile-cleanup` if the actions look correct. Once v1 is stable and the migration period is over, a future release can make cleanup the default.

### 12.8 Testing

Add:

- state v1 to v2 migration tests
- unsupported future version tests
- persist-after-mutation tests
- snapshot naming tests

## 13. Feature 7: Connectivity UX

### 13.1 Problem in v0

The daemon advertises a host that often only works inside the VPC. Laptop users need a better connection story.

### 13.2 v1 Goal

Make local developer connection flows first-class.

### 13.3 Client config

Add:

```yaml
connect:
  host: "127.0.0.1"
  tunnel:
    enabled: true
    ssh_user: "ubuntu"
    ssh_host: "branch-host.example.internal"
    local_host: "127.0.0.1"
```

`connect.host` overrides the host shown to the user. This is the primary fix for tunnel-based workflows.

### 13.4 CLI behavior

`mitosis branch connect <name>`:

- default: print connection details using `connect.host` if configured
- `--url`: print a DSN
- `--shell`: run local MySQL CLI
- `--tunnel`: establish SSH local port forwarding before printing or launching the client

### 13.5 Tunnel implementation

Add:

- `internal/tunnel`

v1 tunnel mode uses the local `ssh` binary rather than embedding SSH protocol logic in Go.

Behavior:

- choose a local free port
- run `ssh -L`
- wait for the local port to become reachable
- print or launch the client using `127.0.0.1:<local-port>`

Platform note: tunnel mode requires a local `ssh` binary (macOS, Linux). Windows is not a supported tunnel platform in v1. Windows developers can use an external SSH client or VPN.

### 13.6 Testing

Add:

- host override tests
- tunnel command generation tests
- branch connect rendering tests

## 14. Feature 8: Metrics and Health Visibility

### 14.1 Problem in v0

Logs exist, but operators cannot scrape health or capacity signals.

### 14.2 v1 Goal

Expose basic Prometheus metrics and richer status APIs.

### 14.3 Metrics package

Add:

- `internal/metrics`

Metrics to expose:

- branch count by status
- branch create duration
- branch suspend/resume counts
- sync duration
- snapshot duration
- replication running gauge
- replication lag gauge
- ZFS pool usage bytes
- per-branch disk delta bytes
- per-branch ZFS quota usage percentage (for alerting before ENOSPC)
- API request count and latency

### 14.4 Serving model

Preferred v1 design:

- separate metrics listener, default `127.0.0.1:9100`

Port 9090 is Prometheus server's own default — using it here would conflict on any host that also runs Prometheus (common in monitoring setups). Port 9100 avoids this.

This avoids exposing metrics on the main API without needing auth exceptions.

Config:

```yaml
metrics:
  enabled: true
  listen: "127.0.0.1:9100"
```

### 14.5 Status API improvements

Enhance `GET /api/v1/status` to include:

- connector type
- base runtime status
- replication running
- replication lag
- last snapshot
- snapshot count
- branch totals

### 14.6 Testing

Add:

- metrics registration tests
- `/metrics` exposure tests
- status endpoint tests for replication and snapshot fields

## 15. Feature 9: CLI and Documentation Surface Cleanup

### 15.1 Problem in v0

The README and design docs are ahead of the actual shipped product surface.

### 15.2 v1 Goal

The CLI, API, docs, and behavior must describe the same product.

### 15.3 Required CLI surface for v1

Must exist and work:

- `mitosis init`
- `mitosis init --server`
- `mitosis daemon`
- `mitosis sync init`
- `mitosis sync status`
- `mitosis sync snapshot`
- `mitosis sync repair`
- `mitosis branch create`
- `mitosis branch list`
- `mitosis branch connect`
- `mitosis branch delete`
- `mitosis branch suspend`
- `mitosis branch resume`
- `mitosis status`
- `mitosis doctor`

### 15.4 Documentation rules

Before v1 is declared done:

- README quickstart must be executable as written
- config examples must match the actual schema
- unsupported features must be clearly marked as deferred
- PostgreSQL must be described as a v2 connector, not a v1 capability

### 15.5 MCP scope

For v1, MCP is not a GA requirement.

Decision:

- keep MCP documented as future or experimental
- do not claim full `run_query` support in v1

This keeps the release focused on core infra hardening.

## 16. Package Plan

### 16.1 New packages

- `internal/connector`
- `internal/connectors/mysql`
- `internal/secret`
- `internal/tunnel`
- `internal/metrics`

### 16.2 Existing packages to refactor

- `internal/config`
  - split client/server config
  - add secret refs
- `internal/branch`
  - add persisted credentials
  - persist after mutation
  - depend on connector runtime contracts
- `internal/mysql`
  - become MySQL runtime implementation
- `internal/sync`
  - become MySQL connector sync implementation or be moved under MySQL connector
- `internal/api`
  - add sync and connect endpoints
- `cmd/mitosis`
  - implement missing `init` and sync subcommands

## 17. API Summary

### 17.1 Error response format

All API errors must use a consistent JSON envelope:

```json
{
  "error": {
    "code": "branch_not_found",
    "message": "branch 'feat-xyz' does not exist",
    "status": 404
  }
}
```

Error codes are stable, machine-readable strings. Messages are human-readable and may change between releases. HTTP status codes follow standard semantics (`400` validation, `404` not found, `409` conflict, `500` internal).

### 17.2 Versioning promise

Within the v1 API lifecycle:

- New fields may be added to responses (clients must tolerate unknown fields).
- New optional query parameters or request fields may be added.
- Existing fields, endpoints, and error codes will not be removed or renamed.
- No breaking changes to existing behavior.

This is a standard additive-only compatibility contract.

### 17.3 Endpoints

v1 branch endpoints:

- `POST /api/v1/branches`
- `GET /api/v1/branches`
- `GET /api/v1/branches/{name}`
- `DELETE /api/v1/branches/{name}`
- `POST /api/v1/branches/{name}/suspend`
- `POST /api/v1/branches/{name}/resume`
- `POST /api/v1/branches/{name}/connect`

v1 sync endpoints:

- `POST /api/v1/sync/init`
- `GET /api/v1/sync/status`
- `POST /api/v1/sync/snapshot`
- `POST /api/v1/sync/repair`
- `GET /api/v1/snapshots`

v1 status endpoint:

- `GET /api/v1/status`

## 18. Daemon Lifecycle

### 18.1 Graceful shutdown

On SIGTERM or SIGINT:

1. Stop accepting new API requests (close listener).
2. Wait for in-flight API requests to complete (with a timeout, e.g., 30 seconds).
3. Persist state to disk.
4. Leave branch containers running. They are independent Docker containers — killing them on daemon shutdown would disrupt active developer sessions.

On restart, reconciliation detects running containers and rehydrates state.

### 18.2 Bearer token limitations

v1 uses a single shared bearer token. Any holder can perform any operation, including deleting other developers' branches. This is acceptable for v1's single-host, small-team model. Per-user auth and RBAC are explicitly deferred (section 3).

The token should be at least 32 bytes of cryptographic randomness. `mitosis init --server` should generate one if the operator doesn't provide one.

## 19. Implementation Order

Recommended order:

1. Connector abstraction
2. Config split and secret resolution
3. State v2 and persist-after-mutation
4. Branch credential generation
5. TLS transport
6. Sync and base runtime hardening
7. Sync/status APIs and CLI
8. Connectivity UX
9. Metrics
10. Final doc and quickstart cleanup

This order minimizes rewrites. Connector and config work land first so later features do not need to be migrated twice.

## 20. v1 Exit Criteria

v1 is complete when all of the following are true:

- Only MySQL is shipped, but the connector framework exists and is used.
- A fresh operator can configure a server using `mitosis init --server`.
- The daemon serves HTTPS with bearer-token auth.
- Branches use generated passwords rather than empty root auth.
- Sync, replication, and snapshot flows are observable and reliable.
- State persists safely across daemon restarts and schema evolution.
- Laptop users can connect via host override or built-in tunnel mode.
- Prometheus can scrape basic operational metrics.
- The README and docs accurately describe the shipped product.

## 21. v2 Preparation Notes

v1 should leave the codebase ready for these PostgreSQL tasks in v2:

- add a `postgres` connector to the registry
- add PostgreSQL-specific source validation
- add PostgreSQL runtime implementation
- add PostgreSQL sync and replication strategy
- extend connection formatting for PostgreSQL DSNs
- decide after implementation which sync and runtime abstractions are actually shared
- keep all product-surface APIs stable while the engine implementation changes underneath
