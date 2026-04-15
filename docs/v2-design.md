# mitosis v2 Design

> Implementation design for mitosis v2. Builds on the v1.5 foundation to deliver a developer-first CLI, TCP proxy routing, migration verification, and agent-safe data masking.

## 1. Purpose

v2 restructures mitosis around the thesis: "Prove my DB change is safe before merge."

The primary wedge is private MySQL/Aurora, real-data verification, agent-safe branches, and zero infrastructure leakage to developers. Today, developers interact with mitosis through infrastructure primitives (ports, hosts, tunnels, Docker containers). v2 hides that machinery behind a developer-facing command surface where every command maps to a workflow, not a system component.

This means:

- `v1.5` = current: guided setup, branch lifecycle, policies, sync progress, CLI polish
- `v2` = developer-first CLI, TCP proxy, migration verification, structured diff, auth, masking

## 2. Goals

v2 must:

- Split the CLI into developer commands (top-level) and admin commands (`mitosis admin`)
- Replace direct Docker port exposure with a TCP proxy that routes by branch name
- Deliver `mitosis diff` as the core verification workflow
- Provide a migration path from v1.5 commands with aliases and deprecation warnings
- Keep the OSS single-host model intact while preparing for the managed control plane

## 3. Non-Goals

- PostgreSQL connector (remains deferred to the connector roadmap)
- Multi-host scheduling or horizontal branch placement
- Hosted control plane, orgs, projects, RBAC, billing
- Web UI
- MCP/agent query execution APIs (deferred until verification workflow is proven)

## 4. v1.5 Inventory

The codebase at v1.5 provides:

- Cobra CLI with `branch create/list/connect/delete/suspend/resume`, `sync init/status`, `daemon`, `setup`, `doctor`, `init`, `status`, `version` (`cmd/mitosis/main.go`)
- REST API with bearer-token auth, branch CRUD, sync endpoints, status (`internal/api/server.go`)
- Branch manager with lifecycle orchestration, policy sweep (TTL + idle timeout), port pool, per-branch credentials (`internal/branch/manager.go`)
- Connector abstraction: `connector.Connector` interface, `connector.BranchRuntime` interface, `connector.Registry` (`internal/connector/`)
- MySQL connector: `MySQLConnector`, `BranchRuntime`, `SyncManager`, `Syncer` (`internal/connectors/mysql/`)
- ZFS operations: clone, destroy, snapshot, quota, disk usage (`internal/zfs/`)
- Docker-based MySQL engine (`internal/mysql/docker_engine.go`)
- TLS cert generation and validation (`internal/tls/`)
- SSH tunnel support (`internal/tunnel/`)
- Client library with TLS, CA cert, bearer token (`internal/client/client.go`)
- Server and client config with v0 compat layer (`internal/config/`)
- State persistence with v2 schema, branch credentials on disk (`internal/branch/state_v2.go`)
- Metrics endpoint with Prometheus registry (`internal/metrics/`)
- Branch policies: TTL, idle timeout, naming prefix, max branches (`internal/branch/manager.go:ManagerConfig`)
- Setup provisioner for guided server config (`internal/setup/`)
- Doctor health checks (`internal/doctor/`)

Key types and interfaces that v2 builds on:

| Type | Package | Role |
|---|---|---|
| `branch.Manager` | `internal/branch` | Branch lifecycle orchestration |
| `branch.Branch` | `internal/branch` | Branch state (name, port, host, status, credentials, TTL) |
| `branch.ManagerConfig` | `internal/branch` | Port range, max branches, TTL, prefix, idle timeout |
| `branch.SyncState` | `internal/branch` | Sync phase machine (idle/dumping/loading/replicating/ready/error) |
| `connector.Connector` | `internal/connector` | Engine identification and config validation |
| `connector.BranchRuntime` | `internal/connector` | Create/delete/suspend/resume/ready/connections |
| `connector.Registry` | `internal/connector` | Connector lookup by type |
| `config.ServerConfig` | `internal/config` | Server-side YAML config |
| `config.ClientConfig` | `internal/config` | Client-side YAML config |
| `api.SyncHandler` | `internal/api` | Sync operations interface for API layer |
| `api.NewRouter()` | `internal/api` | Chi router with auth middleware |
| `client.Client` | `internal/client` | HTTP client with TLS and bearer token |
| `client.BranchInfo` | `internal/client` | Branch info returned from API |

## 5. Command Model

### 5.1 Developer Commands (top-level)

These are the commands a developer uses daily. No infrastructure knowledge required.

```
mitosis login                          # authenticate (wave 3)
mitosis create [name]                  # create a branch
mitosis connect <name>                 # show DSN or open shell
mitosis diff <name>                    # compare branch to base snapshot
mitosis verify migration <file>        # test a migration on ephemeral branch
mitosis delete <name>                  # delete a branch
mitosis list                           # list branches
mitosis status                         # system overview
mitosis version                        # print version
```

### 5.2 Admin Commands (`mitosis admin`)

These are for operators managing the mitosis host.

```
mitosis admin connector add            # configure a source database
mitosis admin connector list           # list configured connectors
mitosis admin sync init                # start initial sync
mitosis admin sync status              # show sync progress
mitosis admin sync snapshot            # take a manual snapshot
mitosis admin sync repair              # repair broken replication
mitosis admin policy show              # show active policies
mitosis admin policy set <key> <value> # update a policy
mitosis admin health                   # run health checks
mitosis admin daemon                   # start the daemon
mitosis admin suspend <name>           # manually suspend a branch
```

### 5.3 CLI Contracts

#### `mitosis create`

```
mitosis create [name] [flags]

Flags:
  --ttl <duration>     Branch lifetime (e.g., 24h, 72h); 0 exempts from default TTL
  --from <snapshot>    Create from a specific snapshot instead of latest
  --masked             Create with masked data (wave 3; default for agent contexts)
  --json               Output as JSON
  --quiet              Suppress output; exit code only

Arguments:
  name                 Optional. Auto-generated as <user>-<adjective>-<noun> if omitted.
                       Must satisfy required_prefix policy if set.
```

Output (human):
```
Branch "dev-alice-fix-users" created

  DSN:        mysql://root:a8f2...@mitosis.internal:3306/mydb?branch=dev-alice-fix-users
  Snapshot:   snap-20260411-120000 (2h old)
  Expires:    in 72h

  Connect:    mitosis connect dev-alice-fix-users --shell
  Delete:     mitosis delete dev-alice-fix-users
```

Output (`--json`):
```json
{
  "name": "dev-alice-fix-users",
  "dsn": "mysql://root:a8f2...@mitosis.internal:3306/mydb?branch=dev-alice-fix-users",
  "host": "mitosis.internal",
  "port": 3306,
  "user": "root",
  "password": "a8f2...",
  "snapshot": "snap-20260411-120000",
  "snapshot_age_seconds": 7200,
  "created_at": "2026-04-11T14:00:00Z",
  "expires_at": "2026-04-14T14:00:00Z",
  "ttl_remaining_seconds": 259200,
  "status": "running"
}
```

#### `mitosis connect`

```
mitosis connect <name> [flags]

Flags:
  --shell              Drop into mysql CLI using proxy DSN
  --tunnel             Use SSH tunnel (edge case; proxy handles routing by default)
  --url                Print DSN only
  --json               Output as JSON
  --quiet              Suppress output
```

Behavior: if the branch is suspended, `connect` triggers auto-resume transparently. The user sees a brief "Resuming branch..." message, then the connection proceeds.

#### `mitosis diff`

```
mitosis diff <name> [flags]

Flags:
  --json               Output as JSON
  --tables <list>      Limit diff to specific tables (comma-separated)
  --schema-only        Skip row count deltas
```

Output (human):
```
Branch "dev-alice-fix-users" vs snap-20260411-120000

Schema changes:
  users
    + ADD COLUMN email_verified BOOLEAN DEFAULT false
    + ADD INDEX idx_email_verified (email_verified)

  orders
    (no changes)

Row deltas:
  TABLE           INSERTS   UPDATES   DELETES
  users                12         3         0
  orders                0         0         0
  sessions            847         0       201

Snapshot age: 2h (snap-20260411-120000)
```

Output (`--json`):
```json
{
  "branch": "dev-alice-fix-users",
  "base_snapshot": "snap-20260411-120000",
  "snapshot_age_seconds": 7200,
  "schema_changes": [
    {
      "table": "users",
      "changes": [
        {"type": "add_column", "column": "email_verified", "definition": "BOOLEAN DEFAULT false"},
        {"type": "add_index", "index": "idx_email_verified", "columns": ["email_verified"]}
      ]
    }
  ],
  "row_deltas": [
    {"table": "users", "inserts": 12, "updates": 3, "deletes": 0},
    {"table": "orders", "inserts": 0, "updates": 0, "deletes": 0},
    {"table": "sessions", "inserts": 847, "updates": 0, "deletes": 201}
  ]
}
```

#### `mitosis verify migration`

```
mitosis verify migration <file> [flags]

Flags:
  --migration-tool <tool>   Migration tool format: raw (default), flyway, liquibase, goose
  --keep                    Keep ephemeral branch after verification (for debugging)
  --json                    Output as JSON
  --quiet                   Exit code only (0 = pass, 1 = fail, 2 = pass with warnings)

Arguments:
  file                      SQL file path, or "-" for stdin
```

Output (human):
```
Verifying migration: 002_add_email_verified.sql

  Creating ephemeral branch... done (4.2s)
  Applying migration...       done (0.3s)
  Analyzing changes...        done (1.1s)

Result: PASS

  Duration:     0.3s
  Statements:   2

  Schema diff:
    users
      + ADD COLUMN email_verified BOOLEAN DEFAULT false
      + ADD INDEX idx_email_verified (email_verified)

  Risk analysis:
    ADD COLUMN email_verified  -> SAFE (instant DDL, MySQL 8.0+)
    ADD INDEX idx_email_verified -> SAFE (INPLACE, non-blocking)

  Note: Branch performance is not representative of production.
  Hardware, load, and buffer pool differ.

  Cleaning up ephemeral branch... done
```

Output (`--json`):
```json
{
  "result": "pass",
  "file": "002_add_email_verified.sql",
  "duration_ms": 300,
  "statements": 2,
  "schema_diff": {
    "tables": [
      {
        "table": "users",
        "changes": [
          {"type": "add_column", "column": "email_verified", "definition": "BOOLEAN DEFAULT false", "risk": "safe", "risk_reason": "instant DDL (MySQL 8.0+)"},
          {"type": "add_index", "index": "idx_email_verified", "columns": ["email_verified"], "risk": "safe", "risk_reason": "INPLACE, non-blocking"}
        ]
      }
    ]
  },
  "risk_summary": "safe",
  "warnings": [],
  "caveat": "Branch performance is not representative of production."
}
```

Exit codes: 0 = pass, 1 = fail (migration error or dangerous risk), 2 = pass with caution-level warnings.

#### `mitosis delete`

```
mitosis delete <name> [flags]

Flags:
  --json               Output as JSON
  --quiet              Suppress output
```

Behavior: idempotent. Deleting a non-existent branch returns success (exit code 0) with a note that the branch was not found. This matters for CI cleanup scripts.

#### `mitosis list`

```
mitosis list [flags]

Flags:
  --json               Output as JSON
  --quiet              Suppress output
  --all                Include expired/deleting branches
```

#### `mitosis status`

```
mitosis status [flags]

Flags:
  --json               Output as JSON
  --quiet              Suppress output
```

Output includes: auth state (if login is configured), connector health, snapshot freshness, replication lag, branch count, policy summary, active operations. Error states include recovery hints.

### 5.4 Migration from v1.5

Aliases that print a deprecation warning once per session, then delegate to the new command:

| v1.5 Command | v2 Alias Target | Notes |
|---|---|---|
| `mitosis branch create` | `mitosis create` | Same flags |
| `mitosis branch connect` | `mitosis connect` | Same flags |
| `mitosis branch list` | `mitosis list` | Same flags |
| `mitosis branch delete` | `mitosis delete` | Same flags |
| `mitosis branch suspend` | `mitosis admin suspend` | Admin-only |
| `mitosis branch resume` | (removed) | Auto-resume via proxy handles this |
| `mitosis setup` | `mitosis admin connector add` | Different flow |
| `mitosis daemon` | `mitosis admin daemon` | Same behavior |
| `mitosis sync init` | `mitosis admin sync init` | Same flags |
| `mitosis sync status` | `mitosis admin sync status` | Same flags |
| `mitosis doctor` | `mitosis admin health` | Same checks |
| `mitosis init` | (removed) | `admin connector add` replaces it |

Deprecation warning format:
```
Warning: "mitosis branch create" is deprecated. Use "mitosis create" instead.
This alias will be removed in v3.
```

Implementation: add a `deprecatedAlias()` helper in `cmd/mitosis/main.go` that wraps a `*cobra.Command` with a pre-run hook printing the warning. Register both the old and new command trees from `buildRootCmd()`.

```go
// cmd/mitosis/main.go

func deprecatedAlias(old string, target *cobra.Command) *cobra.Command {
    alias := *target
    alias.Use = target.Use
    alias.Hidden = true
    alias.Deprecated = fmt.Sprintf("use %q instead", old)
    alias.PersistentPreRun = func(cmd *cobra.Command, args []string) {
        fmt.Fprintf(cmd.ErrOrStderr(),
            "Warning: %q is deprecated. Use %q instead.\nThis alias will be removed in v3.\n\n",
            old, target.CommandPath())
    }
    return &alias
}
```

## 6. Architecture Changes

### 6.1 TCP Proxy

This is the highest-risk, highest-value change in v2.

#### Problem

v1.5 exposes each branch as a Docker container on a unique port (4001-4050). Developers must know the host IP, the specific port, and often set up SSH tunnels. Suspended branches require manual `branch resume` before connecting. Connection strings are unstable across suspend/resume cycles if ports change.

#### Solution

A Go TCP proxy that:

1. Listens on a single port (default: 3306)
2. Intercepts the MySQL handshake to extract branch routing information
3. Forwards the connection to the correct Docker container's internal port
4. Triggers auto-resume if the target branch is suspended
5. Waits for MySQL readiness before forwarding

#### New Package: `internal/proxy`

```go
// internal/proxy/proxy.go

package proxy

import (
    "context"
    "net"
)

// BranchResolver looks up the backend address for a branch.
// Returns host:port of the Docker container.
type BranchResolver interface {
    ResolveBranch(ctx context.Context, branchName string) (addr string, err error)
    ResumeBranchIfSuspended(ctx context.Context, branchName string) error
    IsBranchReady(ctx context.Context, branchName string) bool
}

// Config controls proxy behavior.
type Config struct {
    ListenAddr        string        // e.g., "0.0.0.0:3306"
    ReadTimeout       time.Duration // max time to read branch name from handshake
    ResumeTimeout     time.Duration // max time to wait for branch resume + MySQL ready
    MaxConnections    int           // global connection limit
}

// Proxy is a TCP proxy that routes MySQL connections to branch containers.
type Proxy struct {
    config   Config
    resolver BranchResolver
    listener net.Listener
}

// New creates a Proxy. The resolver is typically backed by branch.Manager.
func New(cfg Config, resolver BranchResolver) *Proxy { ... }

// ListenAndServe starts accepting connections. Blocks until ctx is cancelled.
func (p *Proxy) ListenAndServe(ctx context.Context) error { ... }
```

#### Routing Strategy

Three routing approaches were considered. The decision requires prototyping (see Open Questions), but the design supports all three:

**Option A: MySQL user-based routing (recommended starting point)**

The proxy inspects the MySQL handshake response packet to extract the username. Branch name is encoded in the username field as `<user>__<branch>` (e.g., `root__dev-alice`). This works without TLS and requires no client-side changes beyond the DSN.

DSN: `mysql://root__dev-alice:pass@mitosis-host:3306`

Pros: works with any MySQL client, no TLS required, simple to implement.
Cons: pollutes the username namespace, some ORMs may not handle `__` well.

**Option B: Connection attribute routing**

MySQL protocol supports connection attributes (`_client_name`, etc.). A custom attribute `mitosis_branch` carries the branch name. Requires client support (most MySQL drivers support connection attributes).

DSN: `mysql://root:pass@mitosis-host:3306?connectionAttributes=mitosis_branch:dev-alice`

Pros: clean separation, standard protocol feature.
Cons: not all clients/tools expose connection attributes easily.

**Option C: SNI-based routing (requires TLS)**

When TLS is enabled, the proxy reads the SNI field from the TLS ClientHello. Branch name is a subdomain: `dev-alice.mitosis-host`.

DSN: `mysql://root:pass@dev-alice.mitosis-host:3306`

Pros: cleanest DSN, standard TLS mechanism.
Cons: requires TLS, requires DNS or `/etc/hosts` entries for each branch.

The proxy implementation should support a `RoutingMode` config field (`"user"`, `"attribute"`, `"sni"`) so the choice is deployable, not hardcoded.

#### Connection Lifecycle

```
Client -> Proxy:3306
  1. TCP accept
  2. Proxy sends MySQL greeting (server version, capabilities)
  3. Client sends handshake response (username, auth, attributes)
  4. Proxy extracts branch name from routing mode
  5. Proxy looks up branch via BranchResolver
  6. If branch is suspended:
     a. Proxy calls ResumeBranchIfSuspended()
     b. Proxy polls IsBranchReady() with backoff (max ResumeTimeout)
     c. If timeout: send MySQL error packet, close connection
  7. Proxy connects to backend container (127.0.0.1:<container-port>)
  8. Proxy replays the client handshake to the backend
  9. Bidirectional byte-level forwarding until either side closes
```

#### Integration with Daemon

The proxy runs as a goroutine inside the daemon process (`cmd/mitosis/daemon.go:runDaemon()`). It gets a `BranchResolver` backed by `branch.Manager`:

```go
// internal/proxy/resolver.go

package proxy

// ManagerResolver adapts branch.Manager to the BranchResolver interface.
type ManagerResolver struct {
    mgr *branch.Manager
}

func NewManagerResolver(mgr *branch.Manager) *ManagerResolver { ... }

func (r *ManagerResolver) ResolveBranch(ctx context.Context, name string) (string, error) {
    b, err := r.mgr.Get(name)
    if err != nil {
        return "", err
    }
    // Return the container's internal address (Docker network)
    return fmt.Sprintf("127.0.0.1:%d", b.Port), nil
}

func (r *ManagerResolver) ResumeBranchIfSuspended(ctx context.Context, name string) error {
    b, err := r.mgr.Get(name)
    if err != nil {
        return err
    }
    if b.ActualStatus == "suspended" {
        return r.mgr.Resume(name)
    }
    return nil
}

func (r *ManagerResolver) IsBranchReady(ctx context.Context, name string) bool {
    return r.mgr.runtime.IsBranchReady(ctx, name)
}
```

#### Config Changes

New fields in `config.ServerConfig` (`internal/config/server.go`):

```go
type ProxyConfig struct {
    Enabled       bool   `yaml:"enabled"`
    Listen        string `yaml:"listen"`         // default: "0.0.0.0:3306"
    RoutingMode   string `yaml:"routing_mode"`   // "user", "attribute", "sni"
    ResumeTimeout string `yaml:"resume_timeout"` // default: "30s"
    MaxConns      int    `yaml:"max_connections"` // default: 200
}
```

Added to `ServerConfig`:

```go
type ServerConfig struct {
    // ... existing fields ...
    Proxy ProxyConfig `yaml:"proxy"`
}
```

### 6.2 Auth System (Wave 3)

#### `mitosis login`

Device-code flow, similar to `gh auth login`:

```
mitosis login

> Opening browser to authenticate...
> If the browser does not open, visit: https://auth.mitosis.dev/device
> Enter code: ABCD-1234
>
> Authenticated as alice@acme.com
> Session stored at ~/.mitosis/session.json
```

Implementation lives in a new package: `internal/auth/device.go`.

For self-hosted deployments, `mitosis login` supports OIDC providers:

```
mitosis login --issuer https://acme.okta.com
```

Session file (`~/.mitosis/session.json`):

```json
{
  "access_token": "eyJ...",
  "refresh_token": "eyJ...",
  "expires_at": "2026-04-11T16:00:00Z",
  "issuer": "https://auth.mitosis.dev",
  "user": "alice@acme.com",
  "org": "acme"
}
```

Auth is optional in waves 1 and 2. The existing bearer token flow (`MITOSIS_API_TOKEN` env var, `api.token` in config) continues to work. Auth adds identity to API calls but does not replace bearer tokens as the transport auth mechanism on the server side.

The `internal/auth/token.go` module already exists with `GenerateToken()` and `ValidateToken()`. The new auth package extends this with session management and OIDC.

### 6.3 Connector Abstraction

v1.5 has a single implicit connector configured via `config.ServerConfig.Connector.Type` and `config.ServerConfig.Source.*`. v2 introduces a first-class connector resource.

#### New Package: `internal/connector/store.go`

```go
// ConnectorConfig represents a configured source database connector.
type ConnectorConfig struct {
    Name        string            `json:"name" yaml:"name"`
    Type        Type              `json:"type" yaml:"type"`
    Source      SourceConfig      `json:"source" yaml:"source"`
    Sync        SyncConfig        `json:"sync" yaml:"sync"`
    Masking     *MaskingPolicy    `json:"masking,omitempty" yaml:"masking,omitempty"`
    Health      ConnectorHealth   `json:"health"`
    CreatedAt   time.Time         `json:"created_at"`
}

type ConnectorHealth struct {
    Status        string    `json:"status"`  // healthy, syncing, degraded, error
    LastChecked   time.Time `json:"last_checked"`
    ErrorDetail   string    `json:"error_detail,omitempty"`
}

type SourceConfig struct {
    Host                string           `json:"host" yaml:"host"`
    Port                int              `json:"port" yaml:"port"`
    DumpUser            string           `json:"dump_user" yaml:"dump_user"`
    DumpPassword        secret.SecretRef `json:"-" yaml:"dump_password"`
    ReplicationUser     string           `json:"replication_user" yaml:"replication_user"`
    ReplicationPassword secret.SecretRef `json:"-" yaml:"replication_password"`
}
```

For v2 wave 1, the system supports one connector per host. The architecture allows multiple connectors but the UI/UX is deferred. The `mitosis admin connector add` command replaces the current `mitosis setup` flow and writes a connector config that the daemon loads at startup.

## 7. Feature Designs

### 7.1 `mitosis create`

#### Behavior

1. Client sends `POST /api/v1/branches` with optional `name`, `ttl`, `from`, `masked`
2. Server generates name if omitted (format: `<user-prefix>-<adjective>-<noun>` if `required_prefix` policy is set, otherwise random `branch-XXXX` as current)
3. Server calls `branch.Manager.Create()` -- existing code path
4. Server registers the branch route in the proxy
5. Server returns DSN routed through the proxy (not the raw container port)

Changes to `internal/api/server.go:createBranch()`:
- Response includes `dsn` field with proxy-routed URL
- Response includes `snapshot_age_seconds` (difference between now and snapshot creation time)
- Response omits raw `host`/`port` by default (available in `--json` for admin use)

Changes to `internal/branch/manager.go:Create()`:
- After successful branch creation, call `proxy.RegisterRoute(branchName, containerAddr)` if proxy is enabled
- No changes to the ZFS clone or Docker container lifecycle

Warm create target: < 30s P95. This is the sum of:
- ZFS clone: ~1s
- Docker container start: ~3s
- MySQL ready (InnoDB recovery): 5-20s depending on dataset size
- Proxy route registration: < 1ms

### 7.2 `mitosis connect`

#### Behavior

1. Client sends `POST /api/v1/branches/{name}/connect`
2. Server checks branch status
3. If suspended: server calls `Manager.Resume()`, waits for ready, returns connection info
4. Server returns DSN with proxy address (not container port)

The auto-resume on connect is the key UX improvement. In v1.5, a developer who tries to connect to a suspended branch gets an error and must run `mitosis branch resume` first. In v2, the proxy handles resume transparently on TCP connect, and the CLI also handles it on the API side for `--shell` and default output modes.

Changes to `cmd/mitosis/main.go` (currently `branchConnectCmd()`):
- Default behavior prints proxy DSN instead of raw host:port
- `--shell` uses proxy DSN for mysql client invocation
- Remove `--tunnel` from default help; keep it available but hidden
- The function `execMySQLShell()` (line 432) uses the proxy address

### 7.3 `mitosis diff`

#### New Package: `internal/diff`

```go
package diff

import "context"

// Result is the output of comparing a branch to its base snapshot.
type Result struct {
    Branch            string          `json:"branch"`
    BaseSnapshot      string          `json:"base_snapshot"`
    SnapshotAgeSeconds int64          `json:"snapshot_age_seconds"`
    SchemaChanges     []TableDiff     `json:"schema_changes"`
    RowDeltas         []TableRowDelta `json:"row_deltas"`
}

type TableDiff struct {
    Table   string         `json:"table"`
    Changes []SchemaChange `json:"changes"`
}

type SchemaChange struct {
    Type       string `json:"type"`       // add_column, drop_column, modify_column, add_index, drop_index, add_constraint, drop_constraint
    Column     string `json:"column,omitempty"`
    Index      string `json:"index,omitempty"`
    Constraint string `json:"constraint,omitempty"`
    Definition string `json:"definition,omitempty"`
    OldDef     string `json:"old_definition,omitempty"`
}

type TableRowDelta struct {
    Table   string `json:"table"`
    Inserts int64  `json:"inserts"`
    Updates int64  `json:"updates"`
    Deletes int64  `json:"deletes"`
}

// Engine runs diff operations against MySQL instances.
type Engine interface {
    // SchemaDiff compares SHOW CREATE TABLE output between two MySQL instances.
    SchemaDiff(ctx context.Context, branchAddr, baseAddr string) ([]TableDiff, error)

    // RowDeltas compares information_schema.tables or table checksums.
    RowDeltas(ctx context.Context, branchAddr, baseAddr string) ([]TableRowDelta, error)
}
```

#### Implementation Strategy

**Schema diff:**
1. Connect to branch MySQL (via proxy or direct container address)
2. Connect to base MySQL (the base replica instance)
3. For each table: `SHOW CREATE TABLE` on both, parse and diff
4. Parsing: split CREATE TABLE into column definitions, indices, constraints; compare line-by-line
5. Produce structured `SchemaChange` list

The base replica is the MySQL instance running on the ZFS base dataset. Its address is available from the daemon config. The diff command calls a new API endpoint `GET /api/v1/branches/{name}/diff` that performs the comparison server-side (both MySQL instances are local to the branch host).

**Row deltas:**
1. Query `information_schema.tables` on both instances for `TABLE_ROWS` per table
2. Compare counts: `branch_rows - base_rows` gives approximate insert/delete delta
3. For update detection: use `CHECKSUM TABLE` on both sides; if checksums differ but row counts match, flag as updates

Limitation: `information_schema.tables.TABLE_ROWS` is an estimate for InnoDB. The diff output should note this. Exact counts require `SELECT COUNT(*)` which is expensive on large tables.

**Freshness warning:**
If the base snapshot is older than the configured `sync.snapshot_interval_minutes * 3`, print a warning that the diff may not reflect recent production changes.

#### API Endpoint

```
GET /api/v1/branches/{name}/diff

Response 200:
{
  "branch": "dev-alice",
  "base_snapshot": "snap-20260411-120000",
  "snapshot_age_seconds": 7200,
  "schema_changes": [...],
  "row_deltas": [...]
}
```

### 7.4 `mitosis verify migration`

#### New Package: `internal/verify`

```go
package verify

import (
    "context"
    "time"
)

// MigrationResult is the structured output of a migration verification.
type MigrationResult struct {
    Result      string            `json:"result"`       // "pass", "fail", "pass_with_warnings"
    File        string            `json:"file"`
    DurationMS  int64             `json:"duration_ms"`
    Statements  int               `json:"statements"`
    Error       string            `json:"error,omitempty"`
    SchemaDiff  *diff.Result      `json:"schema_diff,omitempty"`
    RiskSummary string            `json:"risk_summary"` // "safe", "caution", "danger"
    Risks       []RiskAssessment  `json:"risks"`
    Warnings    []string          `json:"warnings"`
    Caveat      string            `json:"caveat"`
}

type RiskAssessment struct {
    Statement   string `json:"statement"`
    Risk        string `json:"risk"`    // "safe", "caution", "danger"
    Reason      string `json:"reason"`
    TableSize   int64  `json:"table_size_bytes,omitempty"`
}

// Runner orchestrates the verify migration workflow.
type Runner struct {
    branchMgr   *branch.Manager
    diffEngine  diff.Engine
}

func NewRunner(mgr *branch.Manager, de diff.Engine) *Runner { ... }

// RunMigration executes the full verification pipeline.
func (r *Runner) RunMigration(ctx context.Context, req MigrationRequest) (*MigrationResult, error) { ... }

type MigrationRequest struct {
    SQL           string        // raw SQL content
    Tool          string        // "raw", "flyway", "liquibase", "goose"
    Keep          bool          // keep ephemeral branch after
    TTL           time.Duration // default: 5m
}
```

#### Verification Pipeline

1. **Create ephemeral branch**: auto-named `verify-<timestamp>`, short TTL (5 minutes), not listed in default `mitosis list` output
2. **Wait for ready**: poll `IsBranchReady()` with 30s timeout
3. **Capture pre-migration schema**: `SHOW CREATE TABLE` for all tables
4. **Apply migration**: execute SQL against the ephemeral branch via MySQL connection
   - For `raw`: execute statements directly
   - For `flyway`/`liquibase`/`goose`: shell out to the tool with the branch's DSN
5. **Capture post-migration schema**: `SHOW CREATE TABLE` for all tables
6. **Compute schema diff**: compare pre and post
7. **Assess lock risk**: parse each DDL statement and classify
8. **Build result**: structured `MigrationResult` with pass/fail, diff, risks
9. **Cleanup**: delete ephemeral branch unless `--keep` was specified

#### Lock Risk Heuristics

These are heuristics, not guarantees. The output always includes a caveat.

| Operation | MySQL 8.0+ | Classification | Rationale |
|---|---|---|---|
| `ADD COLUMN ... DEFAULT` | Instant DDL | SAFE | No table rebuild |
| `ADD COLUMN` (no default, nullable) | Instant DDL | SAFE | No table rebuild |
| `ADD INDEX` | INPLACE | SAFE | Online, non-blocking reads |
| `DROP INDEX` | INPLACE | SAFE | Metadata only |
| `DROP COLUMN` | INPLACE | CAUTION | Requires rebuild but online |
| `MODIFY COLUMN` (type change) | COPY | CAUTION | Table copy, blocks writes briefly |
| `ADD COLUMN` (non-null, pre-8.0) | COPY | CAUTION | Full table rebuild |
| `CHANGE COLUMN` (rename) | INPLACE | SAFE | Metadata only (8.0+) |
| Any DDL on table > 1GB | -- | DANGER | Long-running regardless of algorithm |
| `ALTER TABLE ... ALGORITHM=COPY` | COPY | DANGER | Explicit copy requested |

Implementation: parse DDL using simple regex matching (not a full SQL parser). Extract table name, look up table size from `information_schema.tables`, classify based on operation type + table size + MySQL version.

```go
// internal/verify/risk.go

package verify

// ClassifyRisk analyzes a single DDL statement and returns a risk assessment.
func ClassifyRisk(stmt string, tableSize int64, mysqlVersion string) RiskAssessment { ... }

// ClassifyAll analyzes all statements in a migration and returns the overall summary.
func ClassifyAll(stmts []string, tableSizes map[string]int64, mysqlVersion string) ([]RiskAssessment, string) { ... }
```

#### API Endpoint

```
POST /api/v1/verify/migration

Request:
{
  "sql": "ALTER TABLE users ADD COLUMN email_verified BOOLEAN DEFAULT false;\nCREATE INDEX idx_email_verified ON users (email_verified);",
  "tool": "raw",
  "keep": false
}

Response 200:
{
  "result": "pass",
  "duration_ms": 300,
  "statements": 2,
  "schema_diff": { ... },
  "risk_summary": "safe",
  "risks": [
    {"statement": "ALTER TABLE users ADD COLUMN ...", "risk": "safe", "reason": "instant DDL (MySQL 8.0+)"},
    {"statement": "CREATE INDEX ...", "risk": "safe", "reason": "INPLACE, non-blocking"}
  ],
  "warnings": [],
  "caveat": "Branch performance is not representative of production. Hardware, load, and buffer pool differ."
}
```

### 7.5 `mitosis verify backfill` (Wave 2)

Deferred to wave 2 to learn from `verify migration` usage first.

```
mitosis verify backfill <file> [flags]

Flags:
  --dry-run             EXPLAIN only, do not execute
  --keep                Keep ephemeral branch after verification
  --json                Output as JSON
```

Dry-run mode: `EXPLAIN` the query, estimate rows affected, classify risk based on row count.

Actual run mode: execute on ephemeral branch, report row deltas, duration.

Risk tiers:
- Low: < 10K rows affected
- Medium: 10K-1M rows affected
- High: > 1M rows or full table scan detected in EXPLAIN

### 7.6 Agent-Safe Data Masking (Wave 3)

#### Branch Classes

Branches have a `class` field: `"full"` or `"masked"`.

- `full`: unmasked production data. Creation requires admin-level auth or explicit `--full` flag.
- `masked`: default. Data is masked according to the connector's masking policy.

#### Masking Policy

Defined per connector in the connector config:

```yaml
connector:
  name: prod-mysql
  type: mysql
  masking:
    default_class: masked
    rules:
      - table: users
        columns:
          - name: email
            function: hash
          - name: full_name
            function: fake
          - name: ssn
            function: redact
          - name: phone
            function: null
      - table: payments
        columns:
          - name: card_number
            function: redact
          - name: billing_address
            function: fake
```

#### Implementation: Dump-Time Masking

The chosen approach applies masking during the sync dump phase, producing a separate masked base dataset.

Process:
1. Normal sync runs: dump, load, replicate into the "full" base dataset (existing flow)
2. A masking pipeline runs post-load: reads from the full base, applies masking transforms, writes to a "masked" base dataset
3. Masked branches are ZFS clones of the masked base
4. Full branches are ZFS clones of the full base (existing behavior)

This doubles storage for the base datasets but has zero query-time overhead and keeps the branch runtime simple.

The masking pipeline is a post-sync step in the `SyncManager`:

```go
// internal/connectors/mysql/masking.go

type MaskingPipeline struct {
    Policy     MaskingPolicy
    FullBase   string // ZFS dataset path for full base
    MaskedBase string // ZFS dataset path for masked base
    MySQL      mysql.Engine
}

func (mp *MaskingPipeline) Run(ctx context.Context) error { ... }
```

Masking functions:
- `hash`: deterministic SHA-256 of the value (preserves uniqueness, not reversible)
- `redact`: replace with `[REDACTED]`
- `fake`: generate realistic fake data using a seed derived from the original value (deterministic)
- `null`: set to NULL

Alternative considered and rejected for v2: query-time proxy masking. This would intercept SELECT results in the TCP proxy and apply masking transforms. Rejected because the MySQL wire protocol is complex (prepared statements, binary protocol, streaming results) and the performance overhead is unpredictable.

### 7.7 Lifecycle and Cleanup

#### Auto-Suspend

Unchanged from v1.5. Idle timeout is configured via `branches.idle_timeout_minutes` in `config.ServerConfig`. The `Manager.checkIdleBranches()` method in `internal/branch/manager.go` handles this on the polling loop in `MonitorIdle()`.

#### Auto-Resume on Connect

New in v2. Two mechanisms:

1. **Proxy-level**: TCP proxy detects that the target branch is suspended, calls `Manager.Resume()`, waits for `IsBranchReady()`, then forwards the connection. This is transparent to the client.

2. **API-level**: `POST /branches/{name}/connect` auto-resumes before returning connection info. This handles the CLI path.

#### Auto-Delete on TTL

Unchanged from v1.5. `Manager.deleteExpiredBranches()` in `internal/branch/manager.go` handles this.

#### Idempotent Delete

Change to `Manager.Delete()` in `internal/branch/manager.go`:

```go
func (mgr *Manager) Delete(name string) error {
    mgr.mu.Lock()
    b, exists := mgr.branches[name]
    if !exists {
        mgr.mu.Unlock()
        return nil // idempotent: branch already gone
    }
    // ... existing deletion logic ...
}
```

This is a one-line change. The current code returns `fmt.Errorf("branch %q not found", name)` (line 204). The API handler in `internal/api/server.go:deleteBranch()` should return 200 with `{"deleted": true}` in both cases.

#### Branch Limits

- `max_branches` counts all branches (running + suspended) toward the creation limit
- Suspended branches do NOT count toward compute limits (they consume no CPU/memory)
- Both limits are already enforced in `Manager.Create()` (line 104 in `internal/branch/manager.go`)

### 7.8 `mitosis status` (Redesigned)

Output includes all of the following:

```
Auth:             using API token (no login session)
Connector:        prod-mysql (healthy)
Snapshot:         snap-20260411-120000 (2h ago)
Replication Lag:  3s
Branches:         4 running, 2 suspended, 6 total (max 20)
Policies:         idle timeout 60 min, default TTL 72h, prefix "dev-"
Proxy:            listening on :3306 (user routing)
Disk Usage:       4.2 GB
```

Error state example:

```
Auth:             using API token (no login session)
Connector:        prod-mysql (error: replication stopped)
Snapshot:         snap-20260411-100000 (4h ago, STALE)
Replication Lag:  stopped
Branches:         4 running, 2 suspended, 6 total (max 20)
Policies:         idle timeout 60 min, default TTL 72h, prefix "dev-"
Proxy:            listening on :3306 (user routing)
Disk Usage:       4.2 GB

Recovery: run "mitosis admin sync repair" to restart replication.
```

Changes to `cmd/mitosis/main.go:statusCmd()` and `renderSystemStatus()`: add proxy status, auth state, snapshot freshness, recovery hints.

## 8. API Changes

### 8.1 New Endpoints

| Method | Path | Handler | Wave |
|---|---|---|---|
| GET | `/api/v1/branches/{name}/diff` | `diffBranch(mgr, diffEngine)` | 2 |
| POST | `/api/v1/verify/migration` | `verifyMigration(runner)` | 2 |
| GET | `/api/v1/connectors` | `listConnectors(registry)` | 1 |
| GET | `/api/v1/connectors/{name}` | `getConnector(registry)` | 1 |
| GET | `/api/v1/proxy/status` | `proxyStatus(proxy)` | 1 |

### 8.2 Modified Endpoints

| Endpoint | Change | Wave |
|---|---|---|
| `POST /api/v1/branches` | Add `dsn` field to response; add `masked` request field | 1 (dsn), 3 (masked) |
| `POST /api/v1/branches/{name}/connect` | Auto-resume suspended branches before returning | 1 |
| `DELETE /api/v1/branches/{name}` | Return 200 for non-existent branches (idempotent) | 1 |
| `GET /api/v1/status` | Add proxy status, auth state, snapshot freshness | 1 |

### 8.3 Response Schemas

#### Branch Create Response (v2)

```json
{
  "name": "string",
  "dsn": "string",
  "host": "string",
  "port": "number",
  "user": "string",
  "password": "string",
  "snapshot": "string",
  "snapshot_age_seconds": "number",
  "status": "string",
  "class": "string",
  "created_at": "string (RFC3339)",
  "expires_at": "string (RFC3339)",
  "ttl_remaining_seconds": "number",
  "disk_usage_bytes": "number"
}
```

#### Diff Response

```json
{
  "branch": "string",
  "base_snapshot": "string",
  "snapshot_age_seconds": "number",
  "schema_changes": [
    {
      "table": "string",
      "changes": [
        {
          "type": "string (add_column|drop_column|modify_column|add_index|drop_index|add_constraint|drop_constraint)",
          "column": "string?",
          "index": "string?",
          "constraint": "string?",
          "definition": "string?",
          "old_definition": "string?"
        }
      ]
    }
  ],
  "row_deltas": [
    {
      "table": "string",
      "inserts": "number",
      "updates": "number",
      "deletes": "number"
    }
  ]
}
```

#### Verify Migration Response

```json
{
  "result": "string (pass|fail|pass_with_warnings)",
  "file": "string",
  "duration_ms": "number",
  "statements": "number",
  "error": "string?",
  "schema_diff": "<Diff Response>",
  "risk_summary": "string (safe|caution|danger)",
  "risks": [
    {
      "statement": "string",
      "risk": "string (safe|caution|danger)",
      "reason": "string",
      "table_size_bytes": "number?"
    }
  ],
  "warnings": ["string"],
  "caveat": "string"
}
```

#### Connector Response

```json
{
  "name": "string",
  "type": "string",
  "health": {
    "status": "string (healthy|syncing|degraded|error)",
    "last_checked": "string (RFC3339)",
    "error_detail": "string?"
  },
  "source": {
    "host": "string",
    "port": "number"
  },
  "created_at": "string (RFC3339)"
}
```

## 9. New Packages

| Package | Purpose | Wave |
|---|---|---|
| `internal/proxy` | TCP proxy with MySQL handshake inspection and branch routing | 1 |
| `internal/diff` | Schema comparison and row delta computation | 2 |
| `internal/verify` | Migration verification orchestration and lock risk analysis | 2 |
| `internal/auth/device.go` | Device-code flow and OIDC session management | 3 |
| `internal/connectors/mysql/masking.go` | Dump-time masking pipeline | 3 |

## 10. Config Changes

### 10.1 Server Config Additions

```yaml
# New top-level section
proxy:
  enabled: true
  listen: "0.0.0.0:3306"
  routing_mode: "user"          # "user", "attribute", "sni"
  resume_timeout: "30s"
  max_connections: 200

# New optional section in connector config
masking:                         # wave 3
  default_class: "masked"
  rules:
    - table: users
      columns:
        - name: email
          function: hash
```

### 10.2 Client Config Additions

```yaml
# New optional section
auth:
  session_file: "~/.mitosis/session.json"  # wave 3

# Modified connect section
connect:
  host: "mitosis.internal"       # now points to proxy, not raw host
  # tunnel config remains for edge cases
```

## 11. Tests

### 11.1 Unit Tests

#### Wave 1: Proxy + Command Restructure

```
internal/proxy/proxy_test.go:
  TestProxy_RoutesByUsername          - user__branch extraction from handshake
  TestProxy_RoutesByAttribute        - connection attribute extraction
  TestProxy_AutoResumeOnConnect      - suspended branch triggers resume
  TestProxy_ResumeTimeout            - resume exceeds timeout, client gets error
  TestProxy_UnknownBranch            - request for non-existent branch returns MySQL error
  TestProxy_MaxConnections           - connection limit enforcement
  TestProxy_BidirectionalForward     - bytes forwarded correctly in both directions

cmd/mitosis/main_test.go:
  TestCommandTree_DeveloperCommands  - create/connect/diff/delete/list/status at top level
  TestCommandTree_AdminCommands      - admin subcommand tree
  TestCommandTree_V15Aliases         - deprecated aliases registered and warn
  TestCreate_OutputIncludesDSN       - DSN in human and JSON output
  TestConnect_AutoResume             - connect on suspended branch resumes first
  TestDelete_Idempotent              - delete non-existent branch returns success

internal/branch/manager_test.go:
  TestDelete_NonExistent_ReturnsNil  - idempotent delete behavior
```

#### Wave 2: Diff + Verify

```
internal/diff/diff_test.go:
  TestSchemaDiff_AddColumn           - detects added column
  TestSchemaDiff_DropColumn          - detects dropped column
  TestSchemaDiff_ModifyColumn        - detects type change
  TestSchemaDiff_AddIndex            - detects added index
  TestSchemaDiff_NoChanges           - identical schemas produce empty diff
  TestSchemaDiff_MultipleTablesChanged - changes across tables
  TestRowDeltas_InsertsOnly          - row count increase
  TestRowDeltas_DeletesOnly          - row count decrease
  TestRowDeltas_Mixed                - combination of changes

internal/verify/verify_test.go:
  TestVerifyMigration_PassSafe       - clean migration, safe risk
  TestVerifyMigration_PassWithWarnings - migration works but has caution risks
  TestVerifyMigration_Fail           - migration has SQL error
  TestVerifyMigration_DangerRisk     - migration on large table
  TestVerifyMigration_CleanupOnSuccess - ephemeral branch deleted
  TestVerifyMigration_KeepFlag       - ephemeral branch preserved
  TestVerifyMigration_Stdin          - SQL from stdin

internal/verify/risk_test.go:
  TestClassifyRisk_AddColumnInstant  - ADD COLUMN safe on 8.0
  TestClassifyRisk_AddIndex          - ADD INDEX safe
  TestClassifyRisk_ModifyColumnType  - type change is caution
  TestClassifyRisk_LargeTable        - any DDL on >1GB is danger
  TestClassifyRisk_ExplicitCopy      - ALGORITHM=COPY is danger
  TestClassifyRisk_DropColumn        - DROP COLUMN is caution
```

#### Wave 3: Auth + Masking

```
internal/auth/device_test.go:
  TestDeviceCodeFlow_Success         - full flow with mock OIDC provider
  TestDeviceCodeFlow_Timeout         - user doesn't complete auth
  TestSessionLoad_Valid              - loads and validates session
  TestSessionLoad_Expired            - expired session triggers refresh
  TestSessionRefresh_Success         - token refresh works
  TestFallbackToBearer               - no session, bearer token used

internal/connectors/mysql/masking_test.go:
  TestMasking_Hash                   - hash preserves uniqueness
  TestMasking_Redact                 - value replaced with [REDACTED]
  TestMasking_Fake                   - generates realistic replacement
  TestMasking_Null                   - value set to NULL
  TestMasking_MultipleColumns        - multiple columns in one table
  TestMasking_MultipleTables         - rules across tables
  TestMasking_NoRulesForTable        - unmasked tables pass through
```

### 11.2 Integration Tests

```
tests/integration/proxy_test.go:
  TestProxy_EndToEnd                 - create branch, connect via proxy, SELECT 1
  TestProxy_AutoResume               - suspend branch, connect via proxy, auto-resumes
  TestProxy_MultipleConnections      - concurrent connections to different branches

tests/integration/diff_test.go:
  TestDiff_EndToEnd                  - create branch, ALTER TABLE, diff shows change
  TestDiff_NoChanges                 - create branch, diff is empty

tests/integration/verify_test.go:
  TestVerifyMigration_EndToEnd       - verify a migration file, check result
  TestVerifyMigration_FailingSQL     - verify bad SQL, check error report
  TestVerifyMigration_JsonOutput     - verify --json output is valid

tests/integration/migration_test.go:
  TestV15CommandAliases              - old commands still work with deprecation warning
  TestTopLevelCreate                 - mitosis create works at top level
  TestAdminSync                      - mitosis admin sync init works
```

### 11.3 Manual QA Checklist

```
Wave 1:
  [ ] mitosis create (no name) generates a name and prints proxy DSN
  [ ] mitosis connect <name> --shell opens mysql via proxy
  [ ] mitosis connect <suspended-branch> auto-resumes and connects
  [ ] mitosis delete <nonexistent> returns success
  [ ] mitosis branch create still works with deprecation warning
  [ ] mitosis admin daemon starts with proxy listening
  [ ] mitosis admin sync init works
  [ ] mitosis status shows proxy status
  [ ] Direct port connections (4001-4050) still work for backward compat

Wave 2:
  [ ] mitosis diff <name> shows schema changes after ALTER TABLE
  [ ] mitosis diff <name> --json produces valid JSON
  [ ] mitosis verify migration <file> creates ephemeral branch, applies, reports
  [ ] mitosis verify migration <file> --json produces valid JSON
  [ ] mitosis verify migration <file> --keep preserves ephemeral branch
  [ ] Failing migration returns exit code 1 with error details
  [ ] Large table DDL shows DANGER risk assessment

Wave 3:
  [ ] mitosis login opens browser, completes auth, stores session
  [ ] mitosis create (with session) uses authenticated identity
  [ ] mitosis create --masked creates branch with masked data
  [ ] Masked branch does not contain PII in email/name columns
  [ ] mitosis status shows auth state when logged in
```

## 12. Build Waves

### Wave 1: Foundation (dev/admin split + proxy + lifecycle)

Scope:
- Developer/admin command restructure in `cmd/mitosis/main.go`
- v1.5 command aliases with deprecation warnings
- `internal/proxy` package: TCP proxy with MySQL handshake routing
- Proxy integration in daemon (`cmd/mitosis/daemon.go`)
- `mitosis create` with DSN output routed through proxy
- `mitosis connect` with auto-resume
- `mitosis delete` idempotent behavior
- `mitosis list` at top level
- `mitosis status` with proxy status, snapshot freshness
- `mitosis admin` subcommand tree
- Proxy config in `config.ServerConfig`
- New API endpoints: `/api/v1/connectors`, `/api/v1/proxy/status`
- Modified endpoints: idempotent delete, auto-resume connect, DSN in create response

Depends on: v1.5 complete (specifically: branch policies, CLI polish, setup, sync progress).

Risk: The TCP proxy is the highest-risk component. MySQL handshake inspection must handle:
- SSL upgrade requests (client sends `COM_CHANGE_USER` or TLS upgrade)
- Authentication plugins (`caching_sha2_password`, `mysql_native_password`)
- Connection attribute encoding varies by client library
- Timeout and error handling for half-open connections

Mitigation: start with user-based routing (simplest handshake inspection), add attribute and SNI routing as follow-up.

Exit criteria:
- Developer creates a branch and connects using only the DSN from `mitosis create`
- No port numbers, host IPs, or tunnel flags in the default developer workflow
- Suspended branches resume transparently on connect
- v1.5 commands still work with deprecation warnings

### Wave 2: Verification (diff + verify)

Scope:
- `internal/diff` package: schema diff and row deltas
- `internal/verify` package: migration verification and lock risk analysis
- `mitosis diff` command
- `mitosis verify migration` command
- Ephemeral branch lifecycle for verify operations
- Lock risk heuristics
- `--json` output for CI
- API endpoints: `/api/v1/branches/{name}/diff`, `/api/v1/verify/migration`

Depends on: wave 1 (proxy for ephemeral branch connectivity).

Risk: Schema diff parsing is fragile. `SHOW CREATE TABLE` output varies across MySQL versions (5.7 vs 8.0 vs 8.4). Row count estimates from `information_schema` can be wildly inaccurate on InnoDB tables with many deletes.

Mitigation: test against MySQL 8.0 only (matches the default Docker image `mysql:8.0`). Document accuracy limitations in output. Consider using `ANALYZE TABLE` before row count comparison for better estimates.

Exit criteria:
- Developer runs `mitosis diff <branch>` and sees what changed
- Developer runs `mitosis verify migration <file>` and gets a pass/fail with risk assessment
- CI can use `mitosis verify migration --json` with exit codes for gating

### Wave 3: Trust and Teams (auth + masking)

Scope:
- `mitosis login` / `mitosis logout` commands
- Device-code flow in `internal/auth/device.go`
- OIDC integration for self-hosted deployments
- Session management (`~/.mitosis/session.json`)
- Dump-time masking pipeline in `internal/connectors/mysql/masking.go`
- Masking policy per connector
- Branch classes (full/masked)
- `--masked` flag on `mitosis create`
- Status shows auth state

Depends on: wave 2.

Risk: OIDC integration varies significantly across providers (Okta, Google, Azure AD). Each has different token lifetimes, refresh behavior, and device-code support. Masking doubles base dataset storage and sync time.

Mitigation: start with the simplest OIDC flow (standard device authorization grant, RFC 8628). Test against one provider (Okta or Google) and document others. For masking, measure storage and sync time impact before committing to dump-time approach.

Exit criteria:
- Developer runs `mitosis login` and authenticates via browser
- Branches created by authenticated users show identity in logs
- Masked branches contain no PII in configured columns
- Bearer token fallback still works for teams not ready for OIDC

### Wave 4: Depth (deferred, not designed here)

- `mitosis verify backfill`
- Advanced lock analysis (integrate with `pt-online-schema-change` analysis)
- GitHub Action for verify-on-PR
- Webhook events for branch lifecycle
- Multi-connector UI/UX

## 13. Success Metrics

| Metric | Target | How to Measure |
|---|---|---|
| Developer command adoption | 70% of branch sessions use only top-level commands | CLI telemetry (opt-in) |
| Verify migration adoption | 50% of migration users adopt within 30 days | API request logs |
| Port/tunnel support tickets | Drop 80% | Support channel tracking |
| Time to first branch query | < 2 min from synced connector | API timestamps |
| Branch create success rate | > 99% on healthy connectors | Prometheus `mitosis_branch_create_total` |
| Warm create P95 | < 30s | Prometheus `mitosis_branch_create_duration_seconds` |
| Proxy connection success rate | > 99.5% | Prometheus `mitosis_proxy_connections_total` |
| Auto-resume latency P95 | < 15s | Prometheus `mitosis_proxy_resume_duration_seconds` |

## 14. Open Questions

1. **Proxy routing mode**: user-based (simplest, works without TLS) vs connection attribute (cleaner, needs client support) vs SNI (cleanest DSN, requires TLS + DNS). Recommendation: start with user-based, prototype attribute-based. Needs a spike with common MySQL client libraries (Go `database/sql`, Python `mysql-connector`, Node `mysql2`, Java JDBC).

2. **Auth provider scope**: self-hosted OIDC vs hosted control plane auth vs keep-it-simple bearer tokens. Depends on target customer size. For wave 3, implement device-code flow with a pluggable OIDC issuer. Defer hosted auth to the control plane phase.

3. **Masking approach**: dump-time (chosen) vs query-time (rejected for v2) vs view-based (MySQL views as masking layer -- simple but bypassable). Dump-time is the right call for v2. Revisit if storage costs become prohibitive for large datasets.

4. **Lock risk depth**: simple regex classification (v2 plan) vs full DDL parsing vs integration with `pt-online-schema-change` dry-run. Start with regex. If customers need more, build a DDL parser or integrate with `gh-ost` dry-run mode in a later release.

5. **Multi-connector**: v2 assumes one connector per host. The `connector.Registry` already supports multiple connectors. The deferred work is CLI/UX for selecting which connector a branch targets, and managing multiple base datasets.

6. **Proxy and direct port coexistence**: during wave 1, both the proxy (port 3306) and direct Docker ports (4001-4050) should work. This allows gradual migration. Direct port access can be deprecated in v3.

## 15. Implementation Notes

### File-Level Change Map

**Modified files:**

| File | Changes |
|---|---|
| `cmd/mitosis/main.go` | New command tree (top-level + admin), v1.5 aliases, `deprecatedAlias()` helper |
| `cmd/mitosis/daemon.go` | Start proxy goroutine, pass `BranchResolver` to proxy |
| `internal/api/server.go` | New endpoints (diff, verify, connectors, proxy status), modified responses |
| `internal/branch/manager.go` | Idempotent `Delete()`, proxy route registration hook |
| `internal/config/server.go` | Add `ProxyConfig` struct and field |
| `internal/config/config.go` | (no changes expected) |
| `internal/client/client.go` | Add `Diff()`, `VerifyMigration()`, `ListConnectors()` methods |

**New files:**

| File | Purpose |
|---|---|
| `internal/proxy/proxy.go` | TCP proxy core: listen, accept, route, forward |
| `internal/proxy/handshake.go` | MySQL handshake parsing and branch name extraction |
| `internal/proxy/resolver.go` | `ManagerResolver` adapter for `branch.Manager` |
| `internal/proxy/proxy_test.go` | Unit tests for proxy routing and lifecycle |
| `internal/diff/diff.go` | Schema diff engine interface and result types |
| `internal/diff/mysql.go` | MySQL-specific schema diff implementation |
| `internal/diff/diff_test.go` | Unit tests for diff operations |
| `internal/verify/verify.go` | Migration verification runner |
| `internal/verify/risk.go` | Lock risk classification heuristics |
| `internal/verify/verify_test.go` | Unit tests for verify pipeline |
| `internal/verify/risk_test.go` | Unit tests for risk classification |
| `internal/auth/device.go` | Device-code flow and OIDC (wave 3) |
| `internal/connectors/mysql/masking.go` | Dump-time masking pipeline (wave 3) |
| `cmd/mitosis/admin.go` | Admin subcommand tree |
| `cmd/mitosis/diff_cmd.go` | `mitosis diff` CLI command |
| `cmd/mitosis/verify_cmd.go` | `mitosis verify` CLI command |
| `cmd/mitosis/login_cmd.go` | `mitosis login` / `mitosis logout` (wave 3) |

### Dependency Additions

No new external dependencies are expected for wave 1. The TCP proxy uses `net` and `io` from the standard library. MySQL handshake parsing is custom code (the MySQL wire protocol is well-documented and the subset we need is small: greeting, handshake response, error packet).

For wave 3, consider `golang.org/x/oauth2` for OIDC token management, but evaluate whether the standard library `net/http` + `encoding/json` is sufficient for the device-code flow.

### Migration Path for Existing Deployments

Upgrading from v1.5 to v2:

1. **Binary update**: replace the `mitosis` binary. No config changes required for wave 1.
2. **Proxy opt-in**: add `proxy.enabled: true` to server config. The proxy starts alongside the existing direct-port setup.
3. **Client update**: update the client binary. Old commands continue to work with deprecation warnings.
4. **Gradual migration**: developers switch from `mitosis branch create` to `mitosis create` at their pace. Both work.
5. **Direct port deprecation**: once all developers use proxy DSNs, direct Docker port exposure can be removed in v3 by setting `proxy.enabled: true` as the default and removing the port range from security groups.

State file compatibility: `StateFileV2` (current schema in `internal/branch/state_v2.go`) is extended with new fields (proxy route, branch class). The state version increments to 3. The migration reads v2 state and adds default values for new fields.
