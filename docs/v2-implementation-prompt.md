# v2 Implementation Prompt — Developer-First Database Verification

> Paste this into a fresh Claude Code session to begin implementation.

---

## Context

v1.5 shipped a complete client onboarding experience: guided server setup, binary distribution, sync progress with ETA, branch policies (TTL, naming prefixes), polished CLI with color and `--json`, and documentation that gets a new team from zero to branches in 30 minutes.

**v2 restructures mitosis around one thesis: "Prove my DB change is safe before merge."**

Today, developers interact with mitosis through infrastructure primitives -- ports, hosts, tunnels, Docker containers. v2 hides that machinery behind a developer-facing command surface where every command maps to a workflow, not a system component. A TCP proxy routes connections by branch name on a single port, `mitosis diff` shows exactly what changed, and `mitosis verify migration` creates an ephemeral branch, applies the migration, and reports pass/fail with lock risk analysis. Auth and data masking complete the trust story for teams and agents.

Read these files before doing anything:
- `docs/v2-design.md` -- the v2 design (source of truth for all features)
- `docs/v1.5-implementation-prompt.md` -- the v1.5 implementation structure (this doc mirrors it)
- `docs/product-strategy.md` -- the broader product vision

The codebase is a Go project (`github.com/butterball04/mitosis`). v1.5 packages exist under `internal/` and `cmd/mitosis/`.

## Target State: Developer-First Database Verification

The golden path for v2 -- what the developer experience looks like when everything is built:

```
1. Admin runs `mitosis admin connector add`     (5 min -- guided)
2. Admin runs `mitosis admin sync init`         (5-20 min)
3. Developer installs mitosis                    (30 sec)
4. Developer runs `mitosis create dev-feature`   (< 30s)
5. Developer runs `mitosis connect dev-feature --shell`  (instant, auto-resume)
6. Developer runs `mitosis verify migration ./migration.sql`  (creates ephemeral branch, applies, reports pass/fail + risk)
7. Developer runs `mitosis diff dev-feature`     (schema + row deltas)
8. Developer runs `mitosis delete dev-feature`   (idempotent)
```

No ports. No host IPs. No tunnel flags. No manual resume. The developer surface is five commands: create, connect, diff, verify, delete.

## TDD Methodology

Read and follow `~/.agents/skills/tdd/SKILL.md` and its companion files (`tests.md`, `mocking.md`, `deep-modules.md`, `interface-design.md`, `refactoring.md`) as your development methodology for every step below.

Key principles -- do not violate these:

- **Vertical slices, not horizontal.** ONE test -> ONE implementation -> repeat.
- **Tests verify behavior through public interfaces, not implementation details.**
- **Mock only at system boundaries** (Docker API, ZFS commands, MySQL connections, filesystem, AWS APIs).
- **Confirm behaviors before coding.** Present the behaviors to verify and confirm with me before writing any code.
- **One test at a time, only enough code to pass that test.**

## How to Execute Each Step

For each step below:

1. **Read** the referenced sections.
2. **Plan** -- identify public interface changes and which behaviors matter most. Confirm with me.
3. **Tracer bullet** -- write ONE test for the most fundamental behavior. RED -> GREEN.
4. **Incremental loop** -- pick the next most important behavior. RED -> GREEN. Repeat.
5. **Refactor** -- only after all behaviors pass.
6. **Verify** -- `go test ./...` passes. Commit.

## Implementation Order

Follow this exact sequence. Each step depends on the ones before it. The steps are organized into three waves.

---

### Wave 1: Foundation

---

### Step 1: Developer/Admin Command Split

**Problem:** The current CLI mixes operator and developer concerns in a flat namespace. `mitosis branch create`, `mitosis sync init`, `mitosis daemon`, and `mitosis setup` all sit at the same level. A developer who just wants to create a branch sees infrastructure commands in `--help` that don't apply to them.

**Goal:** Top-level `--help` shows only developer commands. Admin flows live under `mitosis admin`. v1.5 commands continue to work via deprecation aliases.

**Sub-tasks:**

1.1 Create `cmd/mitosis/admin.go` -- admin subcommand tree. Register: `connector add`, `connector list`, `sync init`, `sync status`, `sync snapshot`, `sync repair`, `policy show`, `policy set`, `health`, `daemon`, `suspend`. Each delegates to the existing handler function (no logic duplication).

1.2 Restructure `buildRootCmd()` in `cmd/mitosis/main.go` -- top-level commands become: `create`, `connect`, `diff`, `verify`, `delete`, `list`, `status`, `version`. The `admin` subcommand tree from 1.1 is attached. Remove `branch`, `sync`, `daemon`, `setup`, `doctor`, `init` from top level.

1.3 Add `deprecatedAlias()` helper in `cmd/mitosis/main.go`. For each v1.5 command, register a hidden alias that prints a deprecation warning once per session, then delegates to the new command. Alias mapping:

| v1.5 Command | v2 Target |
|---|---|
| `mitosis branch create` | `mitosis create` |
| `mitosis branch connect` | `mitosis connect` |
| `mitosis branch list` | `mitosis list` |
| `mitosis branch delete` | `mitosis delete` |
| `mitosis branch suspend` | `mitosis admin suspend` |
| `mitosis setup` | `mitosis admin connector add` |
| `mitosis daemon` | `mitosis admin daemon` |
| `mitosis sync init` | `mitosis admin sync init` |
| `mitosis sync status` | `mitosis admin sync status` |
| `mitosis doctor` | `mitosis admin health` |

1.4 Update `mitosis --help` output to show the developer-first command list. The help text should lead with the developer workflow: create, connect, diff, verify, delete, list.

**Behaviors to verify:**

- `mitosis --help` shows: create, connect, diff, verify, delete, list, status, version, admin
- `mitosis --help` does NOT show: branch, sync, daemon, setup, doctor, init
- `mitosis admin --help` shows: connector, sync, policy, health, daemon, suspend
- `mitosis branch create foo` prints deprecation warning and delegates to `mitosis create foo`
- `mitosis sync init` prints deprecation warning and delegates to `mitosis admin sync init`
- `mitosis doctor` prints deprecation warning and delegates to `mitosis admin health`
- Deprecation warning includes the new command to use and a note about removal in v3
- Deprecated aliases are hidden in `--help` output
- All existing flags on aliased commands continue to work (e.g., `--ttl`, `--json`)

**Done when:** `mitosis --help` reads like a developer tool, not an infrastructure tool.

---

### Step 2: TCP Proxy

**Problem:** v1.5 exposes each branch as a Docker container on a unique port (4001-4050). Developers must know the host IP, the specific port, and often set up SSH tunnels. Suspended branches require manual `mitosis branch resume` before connecting. Connection strings are unstable across suspend/resume cycles if ports change.

**Goal:** A single TCP entry point on port 3306 that routes by branch name, enables auto-resume on connect, and provides a stable DSN.

**Sub-tasks:**

2.1 `internal/proxy/proxy.go` -- TCP proxy core. Types: `Config` (ListenAddr, ReadTimeout, ResumeTimeout, MaxConnections), `Proxy` struct with `New(cfg, resolver)` constructor and `ListenAndServe(ctx)` method. Accept loop: accept TCP connection, spawn goroutine, enforce `MaxConnections` limit, handle graceful shutdown on context cancellation.

2.2 `internal/proxy/handshake.go` -- MySQL handshake parsing and branch name extraction. The proxy sends a MySQL greeting packet (server version, capabilities, auth challenge). The client replies with a handshake response containing the username. Extract branch name from username using `user__branch` format (e.g., `root__dev-alice` -> branch `dev-alice`). Support a `RoutingMode` config field (`"user"`, `"attribute"`, `"sni"`) for future extensibility; implement `"user"` mode first. Build and send MySQL error packets for routing failures.

2.3 `internal/proxy/resolver.go` -- `ManagerResolver` adapter. Implements `BranchResolver` interface: `ResolveBranch(ctx, name) (addr, error)`, `ResumeBranchIfSuspended(ctx, name) error`, `IsBranchReady(ctx, name) bool`. Backed by `branch.Manager`. `ResolveBranch` returns `127.0.0.1:<port>` for the branch container. `ResumeBranchIfSuspended` checks status and calls `Manager.Resume()` if suspended. `IsBranchReady` delegates to the connector runtime.

2.4 Add `ProxyConfig` struct to `internal/config/server.go`: `Enabled bool`, `Listen string` (default `"0.0.0.0:3306"`), `RoutingMode string` (default `"user"`), `ResumeTimeout string` (default `"30s"`), `MaxConns int` (default `200`). Add `Proxy ProxyConfig` field to `ServerConfig`.

2.5 Integration in `cmd/mitosis/daemon.go` -- when `Proxy.Enabled` is true, create a `ManagerResolver` from the `branch.Manager`, instantiate the proxy, start it as a goroutine alongside the API server. Log proxy listen address at startup. Shut down proxy when daemon context is cancelled.

2.6 Connection lifecycle: TCP accept -> proxy sends MySQL greeting -> client sends handshake response -> proxy extracts branch name from routing mode -> proxy calls `ResolveBranch` -> if branch is suspended, call `ResumeBranchIfSuspended`, poll `IsBranchReady` with backoff up to `ResumeTimeout` -> if timeout, send MySQL error packet and close -> proxy connects to backend container -> proxy replays client handshake to backend -> bidirectional byte-level forwarding until either side closes.

**Behaviors to verify:**

- Proxy listens on configured address and accepts TCP connections
- Username `root__dev-alice` routes to the `dev-alice` branch container
- Username without `__` separator returns a MySQL error to the client
- Connection to a non-existent branch returns a MySQL error with branch name
- Connection to a suspended branch triggers auto-resume and waits for ready
- Resume timeout exceeded sends a MySQL error and closes the connection
- `MaxConnections` limit is enforced; excess connections get a MySQL error
- Bidirectional forwarding: bytes sent by client reach backend, bytes from backend reach client
- Proxy shuts down gracefully when context is cancelled (in-flight connections drain)
- Proxy config defaults are applied when not specified in YAML
- Daemon starts proxy goroutine when `proxy.enabled: true`
- Daemon does NOT start proxy when `proxy.enabled: false` or missing

**Done when:** A MySQL client connects to `mitosis-host:3306` with username `root__dev-alice` and reaches the correct branch container, with auto-resume if the branch was suspended.

---

### Step 3: Stable DSN Create + Auto-Resume Connect + Idempotent Delete

**Problem:** `mitosis create` output shows raw `host:port` of the Docker container. `mitosis connect` fails on suspended branches. `mitosis delete` errors on branches that don't exist. These friction points add up -- especially in CI scripts.

**Goal:** `create` returns a proxy-routed DSN, `connect` auto-resumes transparently, `delete` is idempotent.

**Sub-tasks:**

3.1 Modify `POST /api/v1/branches` response in `internal/api/server.go:createBranch()` -- add `dsn` field containing the proxy-routed URL (`mysql://user__branch:pass@proxy-host:proxy-port`). Add `snapshot_age_seconds` field (difference between now and snapshot creation time). When proxy is enabled, the DSN uses the proxy address; when disabled, fall back to container host:port.

3.2 Modify `POST /api/v1/branches/{name}/connect` in `internal/api/server.go` -- if branch status is `suspended`, call `Manager.Resume()`, wait for ready with backoff (max 30s), then return connection info. Return the proxy DSN instead of raw container address.

3.3 Modify `DELETE /api/v1/branches/{name}` in `internal/api/server.go` and `Manager.Delete()` in `internal/branch/manager.go` -- return success (200) when deleting a branch that does not exist. The current code returns `fmt.Errorf("branch %q not found", name)`. Change to return `nil`.

3.4 Update `mitosis create` CLI output in `cmd/mitosis/main.go` -- print DSN, snapshot freshness (e.g., "2h old"), expiry time, and quick-reference commands (`mitosis connect`, `mitosis delete`). JSON output includes all fields from the API response.

3.5 Update `mitosis connect` CLI -- `--shell` uses the proxy DSN for `mysql` client invocation. Print "Resuming branch..." when auto-resume is triggered. Default output shows proxy DSN. Keep `--tunnel` available but hidden.

3.6 Update `mitosis delete` CLI -- print success message even if the branch did not exist. Add a note distinguishing "deleted" from "not found" for clarity.

3.7 Update `mitosis status` -- add proxy status line (listening address, routing mode, active connections). Add snapshot freshness. Add recovery hints for error states.

**Behaviors to verify:**

- `mitosis create` returns DSN with proxy host:port, not Docker container port
- `mitosis create --json` includes `dsn`, `snapshot_age_seconds`, `expires_at`, `ttl_remaining_seconds`
- `mitosis connect suspended-branch` prints "Resuming branch..." then returns DSN
- `mitosis connect suspended-branch --shell` auto-resumes and opens mysql CLI
- `mitosis connect running-branch` returns DSN immediately (no resume message)
- `mitosis delete nonexistent` returns exit code 0 with a note
- `mitosis delete existing` returns exit code 0 with "deleted" confirmation
- `DELETE /api/v1/branches/nonexistent` returns HTTP 200
- `POST /api/v1/branches/{name}/connect` on a suspended branch waits for ready and returns proxy DSN
- `mitosis status` shows proxy listening address and routing mode
- `mitosis status` shows snapshot age with staleness warning when applicable
- `mitosis status --json` includes proxy status object

**Done when:** A developer can `create` -> `connect --shell` -> `delete` without ever seeing a port number, and CI scripts can safely call `delete` without checking existence first.

---

### Wave 2: Verification

---

### Step 4: Schema Diff (`mitosis diff`)

**Problem:** After creating a branch and making schema changes or running DML, there is no way to see exactly what changed relative to the base snapshot. Developers must manually compare tables.

**Goal:** Structured schema diff and row deltas between a branch and its base snapshot, accessible from CLI and API.

**Sub-tasks:**

4.1 `internal/diff/diff.go` -- result types and engine interface. Types: `Result` (Branch, BaseSnapshot, SnapshotAgeSeconds, SchemaChanges, RowDeltas), `TableDiff` (Table, Changes), `SchemaChange` (Type, Column, Index, Constraint, Definition, OldDef), `TableRowDelta` (Table, Inserts, Updates, Deletes). Interface: `Engine` with `SchemaDiff(ctx, branchAddr, baseAddr string) ([]TableDiff, error)` and `RowDeltas(ctx, branchAddr, baseAddr string) ([]TableRowDelta, error)`.

4.2 `internal/diff/mysql.go` -- MySQL implementation of `Engine`. Schema diff: connect to both instances, `SHOW CREATE TABLE` for each table, parse column definitions / indices / constraints line-by-line, produce structured `SchemaChange` list. Row deltas: query `information_schema.tables` on both instances for `TABLE_ROWS` per table, compare counts. Use `CHECKSUM TABLE` for update detection when row counts match but checksums differ. Note in output that `TABLE_ROWS` is an InnoDB estimate.

4.3 `GET /api/v1/branches/{name}/diff` endpoint in `internal/api/server.go` -- calls diff engine with the branch container address and the base replica address. Returns `diff.Result` as JSON. The base replica address is available from the daemon config.

4.4 `cmd/mitosis/diff_cmd.go` -- `mitosis diff <name>` command. Flags: `--json`, `--tables <comma-list>` (limit diff to specific tables), `--schema-only` (skip row count deltas). Human output shows schema changes grouped by table, then a row delta table. JSON output matches the API response schema.

4.5 Freshness warning -- if the base snapshot is older than `sync.snapshot_interval_minutes * 3`, print a warning: "Snapshot is Xh old. Diff may not reflect recent production changes."

**Behaviors to verify:**

- `mitosis diff branch-name` shows schema changes when a column was added
- `mitosis diff branch-name` shows schema changes when an index was added or dropped
- `mitosis diff branch-name` shows row deltas (inserts, updates, deletes per table)
- `mitosis diff branch-name` shows "(no changes)" for tables with identical schemas
- `mitosis diff branch-name --tables users,orders` limits output to those tables
- `mitosis diff branch-name --schema-only` omits the row delta section
- `mitosis diff branch-name --json` produces valid JSON matching the API response schema
- Stale snapshot triggers a freshness warning in human output
- `GET /api/v1/branches/{name}/diff` returns structured diff result with snapshot age
- Diff on a branch with no changes returns empty `schema_changes` and zero deltas
- Row delta notes that counts are InnoDB estimates

**Done when:** A developer runs `mitosis diff dev-feature` and sees exactly what schema and data changes exist on their branch.

---

### Step 5: Migration Verification (`mitosis verify migration`)

**Problem:** There is no safe way to test a database migration against real production data before merging the PR. Developers either run migrations against empty test databases (missing edge cases) or yolo-apply to staging.

**Goal:** `mitosis verify migration` creates an ephemeral branch, applies the migration, and reports pass/fail with a structured schema diff and DDL lock risk analysis.

**Sub-tasks:**

5.1 `internal/verify/verify.go` -- `Runner` struct and `MigrationResult` types. `Runner` holds a `branch.Manager` and `diff.Engine`. `RunMigration(ctx, MigrationRequest) (*MigrationResult, error)` orchestrates the pipeline: create ephemeral branch -> wait for ready -> capture pre-migration schema -> apply SQL -> capture post-migration schema -> compute diff -> assess risk -> cleanup. `MigrationRequest` has fields: `SQL string`, `Tool string` ("raw", "flyway", "liquibase", "goose"), `Keep bool`, `TTL time.Duration` (default 5m).

5.2 `internal/verify/risk.go` -- `ClassifyRisk(stmt string, tableSize int64, mysqlVersion string) RiskAssessment` and `ClassifyAll(stmts []string, tableSizes map[string]int64, mysqlVersion string) ([]RiskAssessment, string)`. DDL heuristics table:

| Operation | MySQL 8.0+ | Classification |
|---|---|---|
| `ADD COLUMN ... DEFAULT` | Instant DDL | SAFE |
| `ADD COLUMN` (nullable, no default) | Instant DDL | SAFE |
| `ADD INDEX` | INPLACE | SAFE |
| `DROP INDEX` | INPLACE | SAFE |
| `CHANGE COLUMN` (rename) | INPLACE | SAFE |
| `DROP COLUMN` | INPLACE | CAUTION |
| `MODIFY COLUMN` (type change) | COPY | CAUTION |
| `ADD COLUMN` (non-null, pre-8.0) | COPY | CAUTION |
| Any DDL on table > 1GB | -- | DANGER |
| `ALTER TABLE ... ALGORITHM=COPY` | COPY | DANGER |

Parse DDL using regex matching (not a full SQL parser). Extract table name, look up table size from `information_schema.tables`, classify based on operation + size + version. Overall summary is the worst risk level across all statements.

5.3 `POST /api/v1/verify/migration` endpoint in `internal/api/server.go` -- accepts `{sql, tool, keep}`, calls `Runner.RunMigration()`, returns `MigrationResult` as JSON.

5.4 `cmd/mitosis/verify_cmd.go` -- `mitosis verify migration <file>` command. Flags: `--migration-tool <tool>` (raw/flyway/liquibase/goose, default raw), `--keep` (preserve ephemeral branch), `--json`, `--quiet` (exit code only). Reads SQL from file path or `"-"` for stdin. Human output shows: progress phases (creating branch, applying, analyzing), result (PASS/FAIL), duration, statement count, schema diff, risk analysis, caveat about branch performance. Always prints: "Note: Branch performance is not representative of production. Hardware, load, and buffer pool differ."

5.5 Ephemeral branch lifecycle -- branches are auto-named `verify-<timestamp>`, created with short TTL (5 minutes), excluded from default `mitosis list` output (filtered by prefix). Cleanup happens after verification completes unless `--keep` is specified. If verification crashes, the TTL ensures cleanup.

5.6 Exit codes: 0 = pass (all risks SAFE), 1 = fail (migration error or any DANGER risk), 2 = pass with warnings (migration succeeded but has CAUTION-level risks).

**Behaviors to verify:**

- `mitosis verify migration ./add_column.sql` creates an ephemeral branch, applies SQL, reports PASS
- `mitosis verify migration ./bad_syntax.sql` reports FAIL with the SQL error message
- `mitosis verify migration ./drop_column.sql` reports PASS with CAUTION risk warning (exit code 2)
- `mitosis verify migration ./alter_huge_table.sql` on a >1GB table reports DANGER (exit code 1)
- `mitosis verify migration - < migration.sql` reads SQL from stdin
- `mitosis verify migration ./add_column.sql --keep` preserves the ephemeral branch after verification
- `mitosis verify migration ./add_column.sql --json` produces valid JSON with result, diff, risks
- `mitosis verify migration ./add_column.sql --quiet` prints nothing, returns exit code 0
- Ephemeral branches are auto-named with `verify-` prefix and have short TTL
- Ephemeral branches do not appear in `mitosis list` (filtered by prefix)
- Schema diff section shows exactly what the migration changed
- Risk analysis section shows per-statement classification with rationale
- Output always includes the performance caveat
- `POST /api/v1/verify/migration` returns structured `MigrationResult`
- Ephemeral branch is deleted after verification (unless `--keep`)

**Done when:** A developer runs `mitosis verify migration ./002_add_email_verified.sql` and knows whether it is safe to merge, with a clear risk assessment.

---

### Wave 3: Trust & Teams

---

### Step 6: Auth (`mitosis login`)

**Problem:** Bearer tokens require manual copy/paste from an admin, there is no user identity attached to branch operations, and API access has no session lifecycle.

**Goal:** Device-code authentication flow, session management, OIDC support for self-hosted deployments. Bearer token fallback for backward compatibility.

**Sub-tasks:**

6.1 `internal/auth/device.go` -- device-code flow implementation (RFC 8628). Functions: `StartDeviceAuth(issuer string) (*DeviceAuthResponse, error)`, `PollForToken(ctx, deviceCode, pollInterval, timeout) (*TokenResponse, error)`. Session storage: `SaveSession(path, session)`, `LoadSession(path) (*Session, error)`, `RefreshSession(issuer, refreshToken) (*TokenResponse, error)`. `Session` struct: AccessToken, RefreshToken, ExpiresAt, Issuer, User, Org.

6.2 `cmd/mitosis/login_cmd.go` -- `mitosis login` command. Opens browser to device auth URL, prints fallback URL and user code, polls for completion, stores session at `~/.mitosis/session.json`, prints authenticated identity. `mitosis logout` clears the session file. Flags: `--issuer <url>` for self-hosted OIDC.

6.3 Session file at `~/.mitosis/session.json` -- JSON with access token, refresh token, expiry, issuer, user email, org. File permissions `0600`. Automatic token refresh when expired.

6.4 Bearer token fallback -- if no session file exists or auth is not configured, fall back to `MITOSIS_API_TOKEN` env var or `api.token` in client config. No breaking change to existing deployments.

6.5 `mitosis status` shows auth state: "Authenticated as alice@acme.com" or "Using API token (no login session)".

**Behaviors to verify:**

- `mitosis login` initiates device-code flow and prints verification URL and user code
- `mitosis login` polls for token completion and stores session on success
- `mitosis login --issuer https://acme.okta.com` uses the specified OIDC provider
- `mitosis login` timeout prints a clear error if user does not complete auth
- `mitosis logout` removes the session file
- Session file is created with 0600 permissions
- Expired access token triggers automatic refresh using refresh token
- Failed refresh prompts re-login
- No session file falls back to bearer token auth transparently
- `mitosis status` shows "Authenticated as <email>" when session exists
- `mitosis status` shows "Using API token" when only bearer token is configured
- API requests include the access token from the session when available

**Done when:** A developer runs `mitosis login`, authenticates via browser, and all subsequent commands use their identity without manual token management.

---

### Step 7: Agent-Safe Data Masking

**Problem:** Developers and coding agents should not access raw PII by default. There is no mechanism to create branches with masked data, and no policy framework for controlling data exposure.

**Goal:** A masking pipeline that produces masked branch datasets at dump time, branch classes (full/masked), and per-connector masking policy configuration.

**Sub-tasks:**

7.1 Masking policy config -- per connector in `ConnectorConfig.Masking`: `default_class` ("masked" or "full"), `rules` (list of table rules, each with column name and masking function). Masking functions: `hash` (deterministic SHA-256, preserves uniqueness), `redact` (replace with `[REDACTED]`), `fake` (deterministic realistic fake data), `null` (set to NULL).

7.2 `internal/connectors/mysql/masking.go` -- dump-time masking pipeline. `MaskingPipeline` struct holds the policy, full base ZFS dataset path, masked base ZFS dataset path, and MySQL engine. `Run(ctx) error` reads from the full base, applies masking transforms per column, writes to the masked base. Runs as a post-sync step in the `SyncManager`. Storage doubles for base datasets but query-time overhead is zero.

7.3 Branch classes: `"full"` (unmasked, existing behavior) and `"masked"` (default when masking policy exists). `full` creation requires admin auth or explicit `--full` flag. Masked branches are ZFS clones of the masked base dataset. Full branches are ZFS clones of the full base dataset (existing behavior). Branch state includes `class` field.

7.4 `--masked` flag on `mitosis create` (default when masking policy exists and user is not admin). `--full` flag overrides to request full data. Agent contexts (detected via user-agent or env var) default to `--masked`.

7.5 Branch metadata shows masking class: `mitosis list` includes a `CLASS` column, `mitosis status` shows the default masking class, branch create output includes the class.

**Behaviors to verify:**

- `mitosis create dev-feature` with masking policy creates a masked branch by default
- `mitosis create dev-feature --full` creates an unmasked branch (requires admin)
- Masked branch email column contains SHA-256 hashes, not real emails (hash function)
- Masked branch SSN column contains `[REDACTED]` (redact function)
- Masked branch phone column contains NULL (null function)
- Tables without masking rules pass through unmasked
- `mitosis list` shows CLASS column (full/masked) for each branch
- `mitosis create --json` includes `class` field
- Masking pipeline runs after sync load phase
- Masking is deterministic: same input produces same masked output across runs
- Branch create output notes the masking class
- `mitosis status` shows the default masking class from connector policy

**Done when:** An agent or developer creates a branch and gets masked data by default, with no PII in configured columns.

---

## Integration Tests

Integration tests exercise the full flow end-to-end. They live under `tests/integration/` with the `//go:build integration` tag.

### IT-V2-1: Command Split and Aliases (after Step 1)

```
tests/integration/command_split_test.go:
```

- `TestCommandTree_DeveloperSurface` -- `mitosis --help` shows create/connect/diff/verify/delete/list/status/version/admin
- `TestCommandTree_AdminSurface` -- `mitosis admin --help` shows connector/sync/policy/health/daemon/suspend
- `TestDeprecatedAlias_BranchCreate` -- `mitosis branch create test-1` works, prints deprecation warning, creates branch
- `TestDeprecatedAlias_SyncInit` -- `mitosis sync init` works, prints deprecation warning, delegates to admin sync init
- `TestTopLevel_Create` -- `mitosis create test-2` creates branch at top level without deprecation warning

### IT-V2-2: TCP Proxy (after Step 2)

```
tests/integration/proxy_test.go:
```

- `TestProxy_EndToEnd` -- create branch, connect via proxy with `root__branch` username, `SELECT 1` succeeds
- `TestProxy_AutoResume` -- suspend branch, connect via proxy, auto-resumes, `SELECT 1` succeeds
- `TestProxy_MultipleConnections` -- connect to two different branches concurrently via proxy, both succeed
- `TestProxy_UnknownBranch` -- connect with unknown branch name, receive MySQL error
- `TestProxy_MaxConnections` -- exceed connection limit, last connection gets MySQL error

### IT-V2-3: Stable DSN and Lifecycle (after Step 3)

```
tests/integration/lifecycle_test.go:
```

- `TestCreate_ReturnsDSN` -- `mitosis create` output includes proxy DSN, not container port
- `TestConnect_AutoResume` -- suspend branch, `mitosis connect --shell` auto-resumes and connects
- `TestDelete_Idempotent` -- delete branch, delete again, both return exit code 0
- `TestStatus_ShowsProxy` -- `mitosis status --json` includes proxy status object

### IT-V2-4: Schema Diff (after Step 4)

```
tests/integration/diff_test.go:
```

- `TestDiff_EndToEnd` -- create branch, `ALTER TABLE users ADD COLUMN email_verified BOOLEAN`, `mitosis diff` shows the added column
- `TestDiff_NoChanges` -- create branch, `mitosis diff` returns empty schema changes and zero deltas
- `TestDiff_RowDeltas` -- create branch, `INSERT` rows, `mitosis diff` shows insert count
- `TestDiff_JsonOutput` -- `mitosis diff --json` produces valid JSON matching the response schema
- `TestDiff_TableFilter` -- `mitosis diff --tables users` shows only users table

### IT-V2-5: Migration Verification (after Step 5)

```
tests/integration/verify_test.go:
```

- `TestVerifyMigration_EndToEnd` -- verify a valid migration file, result is PASS with SAFE risk
- `TestVerifyMigration_FailingSQL` -- verify a file with bad syntax, result is FAIL with error detail
- `TestVerifyMigration_CautionRisk` -- verify `DROP COLUMN`, result is PASS with CAUTION (exit code 2)
- `TestVerifyMigration_JsonOutput` -- `--json` output is valid JSON with all fields
- `TestVerifyMigration_Cleanup` -- ephemeral branch is deleted after verification
- `TestVerifyMigration_KeepFlag` -- `--keep` preserves ephemeral branch

### IT-V2-6: Auth Flow (after Step 6)

```
tests/integration/auth_test.go:
```

- `TestLogin_DeviceCodeFlow` -- mock OIDC provider, `mitosis login` completes and stores session
- `TestLogin_BearerFallback` -- no session, `MITOSIS_API_TOKEN` set, API calls succeed
- `TestLogout_ClearsSession` -- `mitosis logout` removes session file
- `TestStatus_ShowsAuthState` -- `mitosis status` shows authenticated identity

### IT-V2-7: Data Masking (after Step 7)

```
tests/integration/masking_test.go:
```

- `TestMasking_DefaultMasked` -- with masking policy, `mitosis create` produces a masked branch by default
- `TestMasking_FullOverride` -- `mitosis create --full` produces unmasked branch
- `TestMasking_EmailHashed` -- query masked branch, email column contains hashes not real emails
- `TestMasking_RedactedColumn` -- query masked branch, SSN column contains `[REDACTED]`

### IT-V2-8: End-to-End Golden Path (after all steps)

```
tests/integration/golden_path_v2_test.go:
```

- `TestGoldenPath_V2` -- the complete v2 developer flow as a single test:
  1. Start daemon with proxy enabled
  2. Configure connector, run sync
  3. `mitosis create dev-test` -- returns proxy DSN
  4. Connect via proxy, `SELECT 1` succeeds
  5. `ALTER TABLE users ADD COLUMN email_verified BOOLEAN DEFAULT false`
  6. `mitosis diff dev-test` -- shows the added column
  7. `mitosis verify migration ./test_migration.sql` -- PASS, SAFE
  8. `mitosis delete dev-test` -- success
  9. `mitosis delete dev-test` -- idempotent, success
  10. Stop daemon

  This is the most important integration test. If this passes, v2 works.

---

## Checklist

Use this checklist to track progress. Mark items `[x]` as they are completed. Update this file directly after each sub-task.

### Step 1: Developer/Admin Command Split
- [ ] 1.1 Admin subcommand tree (`cmd/mitosis/admin.go`)
- [ ] 1.2 Top-level developer commands in `buildRootCmd()`
- [ ] 1.3 `deprecatedAlias()` helper and v1.5 command aliases
- [ ] 1.4 Developer-first `--help` output
- [ ] Step 1 complete: `go test ./...` passes
- [ ] **IT-V2-1**: Command split and aliases integration test

### Step 2: TCP Proxy
- [ ] 2.1 TCP proxy core (`internal/proxy/proxy.go`)
- [ ] 2.2 MySQL handshake parsing and branch extraction (`internal/proxy/handshake.go`)
- [ ] 2.3 ManagerResolver adapter (`internal/proxy/resolver.go`)
- [ ] 2.4 ProxyConfig in server config
- [ ] 2.5 Proxy integration in daemon
- [ ] 2.6 Connection lifecycle (accept -> route -> resume -> forward)
- [ ] Step 2 complete: `go test ./...` passes
- [ ] **IT-V2-2**: TCP proxy integration test

### Step 3: Stable DSN Create + Auto-Resume Connect + Idempotent Delete
- [ ] 3.1 DSN and snapshot age in branch create response
- [ ] 3.2 Auto-resume in connect endpoint
- [ ] 3.3 Idempotent delete in API and manager
- [ ] 3.4 Updated `mitosis create` CLI output
- [ ] 3.5 Updated `mitosis connect` CLI with auto-resume
- [ ] 3.6 Updated `mitosis delete` CLI (idempotent)
- [ ] 3.7 Updated `mitosis status` with proxy and snapshot freshness
- [ ] Step 3 complete: `go test ./...` passes
- [ ] **IT-V2-3**: Stable DSN and lifecycle integration test

### Step 4: Schema Diff (`mitosis diff`)
- [ ] 4.1 Diff result types and engine interface (`internal/diff/diff.go`)
- [ ] 4.2 MySQL diff implementation (`internal/diff/mysql.go`)
- [ ] 4.3 `GET /api/v1/branches/{name}/diff` endpoint
- [ ] 4.4 `mitosis diff` command (`cmd/mitosis/diff_cmd.go`)
- [ ] 4.5 Snapshot freshness warning
- [ ] Step 4 complete: `go test ./...` passes
- [ ] **IT-V2-4**: Schema diff integration test

### Step 5: Migration Verification (`mitosis verify migration`)
- [ ] 5.1 Verify runner and result types (`internal/verify/verify.go`)
- [ ] 5.2 Risk classification heuristics (`internal/verify/risk.go`)
- [ ] 5.3 `POST /api/v1/verify/migration` endpoint
- [ ] 5.4 `mitosis verify migration` command (`cmd/mitosis/verify_cmd.go`)
- [ ] 5.5 Ephemeral branch lifecycle (auto-name, short TTL, auto-cleanup)
- [ ] 5.6 Exit codes (0=pass, 1=fail, 2=pass with warnings)
- [ ] Step 5 complete: `go test ./...` passes
- [ ] **IT-V2-5**: Migration verification integration test

### Step 6: Auth (`mitosis login`)
- [ ] 6.1 Device-code flow and session storage (`internal/auth/device.go`)
- [ ] 6.2 Login/logout commands (`cmd/mitosis/login_cmd.go`)
- [ ] 6.3 Session file at `~/.mitosis/session.json`
- [ ] 6.4 Bearer token fallback (no breaking change)
- [ ] 6.5 Status shows auth state
- [ ] Step 6 complete: `go test ./...` passes
- [ ] **IT-V2-6**: Auth flow integration test

### Step 7: Agent-Safe Data Masking
- [ ] 7.1 Masking policy config (per connector: table, column, function)
- [ ] 7.2 Dump-time masking pipeline (`internal/connectors/mysql/masking.go`)
- [ ] 7.3 Branch classes: full (admin-only) and masked (default)
- [ ] 7.4 `--masked` flag on create (default for agent contexts)
- [ ] 7.5 Branch metadata shows masking class
- [ ] Step 7 complete: `go test ./...` passes
- [ ] **IT-V2-7**: Data masking integration test
- [ ] **IT-V2-8**: End-to-end golden path integration test

---

## Parallelization with Sub-Agents

### How to parallelize

1. **Agree on interfaces first.** Before spawning agents, define shared types/interfaces both sides will use. Write these to disk.
2. **Spawn sub-agents in isolated worktrees.** Each agent gets `isolation: "worktree"`.
3. **Each agent follows the same TDD loop.** Every agent reads `~/.agents/skills/tdd/SKILL.md`.
4. **Merge sequentially.** Run `go test ./...` after each merge.

### Parallelization map

**Step 1:**
- Agent A: 1.1 + 1.2 (admin subcommand tree + root command restructure)
- Agent B: 1.3 (deprecatedAlias helper + alias registration)
- Then serial: 1.4 (help output depends on both)

**Step 2:**
- Agent A: 2.1 + 2.2 (proxy core + handshake parsing)
- Agent B: 2.3 + 2.4 (resolver adapter + config)
- Then serial: 2.5, 2.6 (daemon integration, connection lifecycle wiring)

**Step 3:** Mostly serial (API changes feed CLI changes). Can parallelize:
- Agent A: 3.1 + 3.2 + 3.3 (API-side changes: DSN response, auto-resume, idempotent delete)
- Agent B: 3.4 + 3.5 + 3.6 (CLI-side output changes)
- Then serial: 3.7 (status depends on proxy from step 2)

**Step 4:**
- Agent A: 4.1 + 4.2 (diff types + MySQL implementation)
- Agent B: 4.4 (CLI command, can stub the client method)
- Then serial: 4.3, 4.5 (API endpoint, freshness warning)

**Step 5:**
- Agent A: 5.2 (risk classification -- standalone logic, no dependencies)
- Agent B: 5.1 (verify runner -- depends on diff from step 4)
- Then serial: 5.3, 5.4, 5.5, 5.6 (API, CLI, lifecycle, exit codes)

**Step 6:** Mostly serial (auth flow is sequential). Can parallelize:
- Agent A: 6.1 (device-code flow and session management)
- Agent B: 6.2 (login/logout CLI commands -- can stub auth functions)
- Then serial: 6.3, 6.4, 6.5

**Step 7:**
- Agent A: 7.1 + 7.2 (masking policy config + pipeline)
- Agent B: 7.3 + 7.4 (branch classes + create flag)
- Then serial: 7.5 (metadata display)

### Sub-agent prompt template

```
You are implementing sub-task {N.X} of mitosis v2 (Developer-First Database Verification).

Read these files before starting:
- docs/v2-implementation-prompt.md (step {N})
- docs/v2-design.md (for architecture and API contracts)
- docs/v1.5-implementation-prompt.md (for existing patterns)
- ~/.agents/skills/tdd/SKILL.md and its companion files

Shared interfaces have been written to:
- {list of interface files}

Your task: {description}

Behaviors to verify: {subset of behaviors for this sub-task}

Follow vertical-slice TDD: one test -> one implementation -> repeat.
Mock only at system boundaries.
Run `go test ./...` before marking complete.
```

---

## Exit Criteria

v2 is complete when all of the following are true:

- `mitosis --help` shows a developer-first command surface; admin commands live under `mitosis admin`
- v1.5 commands work via deprecated aliases with clear migration warnings
- A TCP proxy on port 3306 routes MySQL connections to the correct branch by username
- `mitosis create` returns a proxy-routed DSN with snapshot freshness -- no port numbers in the default output
- `mitosis connect` auto-resumes suspended branches transparently
- `mitosis delete` is idempotent and safe for CI cleanup scripts
- `mitosis diff` shows structured schema and row changes between a branch and its base snapshot
- `mitosis verify migration` creates an ephemeral branch, applies the migration, and reports pass/fail with lock risk analysis
- `mitosis login` authenticates via device-code flow; bearer token fallback works for existing deployments
- Masked branches contain no PII in configured columns by default
- The golden path integration test (IT-V2-8) passes end-to-end

---

## Rules

1. **Follow the TDD skill.** Read `~/.agents/skills/tdd/SKILL.md` and its companion files before starting. Follow the vertical-slice workflow exactly -- never batch tests.
2. **One step at a time.** Complete step N before starting step N+1. Each step should end with all tests passing.
3. **Confirm behaviors first.** At the start of each step, present the behaviors you plan to verify and get my approval before writing any code.
4. **One test -> one implementation -> repeat.** Each test responds to what you learned from the previous cycle. Don't anticipate future tests.
5. **Tests verify behavior through public interfaces.** Mock only at system boundaries. Never mock your own packages.
6. **Use worktrees for isolation.** Each major step gets its own branch. Merge to main when the step passes review.
7. **Run existing tests after every change.** Regressions are bugs. `go test ./...` must pass at every checkpoint.
8. **Check the design doc.** If you're unsure about a decision, re-read `docs/v2-design.md`. The design doc is the source of truth for existing behavior.
9. **Don't over-build.** If a test doesn't demand it, don't write it.
10. **Commit after each sub-step.** Small, well-described commits.
11. **Parallelize where safe.** Use the parallelization map above. Spawn sub-agents with `isolation: "worktree"` for independent sub-tasks. Always agree on interfaces before spawning. Merge one at a time, test after each merge.
