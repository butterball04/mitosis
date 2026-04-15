# v1 Implementation Prompt

> Paste this into a fresh Claude Code session to begin implementation.

---

## Context

You are implementing mitosis v1 as specified in `docs/v1-design.md`. Read that document fully before doing anything.

The codebase is a Go project (`github.com/butterball04/mitosis`). The current state (v0) has:

- CLI commands in `cmd/mitosis/`
- Core packages in `internal/` — `api`, `branch`, `client`, `config`, `mysql`, `sync`, `zfs`
- Existing tests in `*_test.go` files alongside each package

## TDD Methodology

Read and follow `~/.agents/skills/tdd/SKILL.md` and its companion files (`tests.md`, `mocking.md`, `deep-modules.md`, `interface-design.md`, `refactoring.md`) as your development methodology for every step below.

Key principles from the skill — do not violate these:

- **Vertical slices, not horizontal.** ONE test → ONE implementation → repeat. Never write all tests for a step first, then all implementation. Each test responds to what you learned from the previous cycle.
- **Tests verify behavior through public interfaces, not implementation details.** A test should survive an internal refactor. If you rename a private function and a test breaks, that test was bad.
- **Mock only at system boundaries** (Docker API, ZFS commands, MySQL connections, filesystem). Never mock your own internal packages.
- **Confirm behaviors before coding.** At the start of each step, identify the behaviors to verify and confirm them with me before writing any code.
- **One test at a time, only enough code to pass that test.** Don't anticipate future tests.

## How to Execute Each Step

For each step below:

1. **Read** the referenced design doc sections.
2. **Plan** — identify the public interface changes needed and which behaviors matter most. Confirm with me.
3. **Tracer bullet** — write ONE test for the most fundamental behavior. Make it fail (RED). Write minimal code to pass (GREEN).
4. **Incremental loop** — pick the next most important behavior. RED → GREEN. Repeat.
5. **Refactor** — only after all behaviors pass. Never refactor while RED.
6. **Verify** — `go test ./...` passes. Review against the design doc. Commit.

## Implementation Order

Follow this exact sequence. Each step depends on the ones before it. Do not skip ahead.

---

### Step 1: Connector Abstraction Foundation

**Design doc:** Section 7

**Sub-tasks:**

1.1 `internal/connector/connector.go` — `Type` constant, `Connector` interface (`Type()`, `DisplayName()`, `ValidateServerConfig()`)
1.2 `internal/connector/registry.go` — thread-safe registry (Register, Get, List)
1.3 `internal/connectors/mysql/connector.go` — MySQL connector implementing the interface
1.4 `internal/connector/branch_runtime.go` — `BranchRuntime` interface (CreateBranch, DeleteBranch, SuspendBranch, ResumeBranch, IsBranchReady, GetActiveConnections)
1.5 Refactor `internal/branch/manager.go` to depend on `BranchRuntime` interface instead of direct `internal/mysql` calls
1.6 Move MySQL-specific sync logic into `internal/connectors/mysql/` (do not generalize — keep it MySQL-owned)

**Behaviors to verify:**

- Registering a connector and retrieving it by type works
- Retrieving an unregistered type returns a clear error
- Double-registering the same type is rejected
- MySQL connector reports its type and display name correctly
- MySQL connector validates server config (accepts valid, rejects missing host, rejects bad port)
- Branch manager creates/deletes branches using the runtime interface without importing `internal/mysql`

**Done when:** `internal/branch` has zero direct imports of `internal/mysql`. All existing tests still pass.

---

### Step 2: Config Split and Secret Resolution

**Design doc:** Section 8

**Sub-tasks:**

2.1 `internal/secret/secret.go` — `SecretRef` struct, `Resolve()` function (supports `Value` and `Env` sources)
2.2 `internal/config/server.go` — `ServerConfig` struct with secret refs, connector type, source, host, branches, docker, api, sync sections
2.3 `internal/config/client.go` — `ClientConfig` struct with api, connect, tunnel sections
2.4 `internal/config/compat.go` — backward-compatible loading of v0 config keys (`source.user`, `source.password`, `api.token` as string)
2.5 Config file location resolution (flag > env > default path)
2.6 `cmd/mitosis/init.go` — `mitosis init` (client) and `mitosis init --server` (server) commands
2.7 `cmd/mitosis/doctor.go` — `mitosis doctor` validation command (warnings only)

**Behaviors to verify:**

- Secret resolution: env var reference resolves from environment; inline value resolves with warning; missing env returns error; setting both sources returns error; setting neither returns error
- Server config: valid YAML parses correctly; missing connector.type is rejected; secret refs resolve during load
- Client config: valid YAML parses correctly; tunnel section gets sensible defaults
- Backward compat: v0 config keys (`source.user`, `source.password`, `api.token` as string) load into new model with deprecation warnings
- Config path resolution: flag beats env var beats default path; missing config gives clear error pointing to `mitosis init`
- `mitosis init` writes a valid client config file
- `mitosis init --server` writes a valid server config file, runs validation checks as warnings (not blockers)
- `mitosis doctor` reports pass/fail for each check

**Done when:** Config loads cleanly with new structs. v0 config files still load with warnings. `mitosis init` and `mitosis doctor` commands are wired up.

---

### Step 3: State v2 and Persist-After-Mutation

**Design doc:** Section 12

**Sub-tasks:**

3.1 `internal/branch/state.go` — `stateFileV2` struct with `Version`, `Connector`, `Sync` (SyncState), `Branches` fields
3.2 `SyncState` struct with `Phase`, `ErrorClass`, `ErrorDetail`, timestamps
3.3 `Branch` struct gains `Credentials` (custom marshal) and `CredentialsPending`
3.4 State migration: v1 → v2 (set sync.phase=idle, credentials_pending=true on existing branches)
3.5 Atomic write: write-to-temp-then-rename with `0600` permissions
3.6 Persist-after-mutation: every mutating operation calls save
3.7 Snapshot naming: `snap-YYYYMMDD-HHMMSS` UTC formatter
3.8 `branch.ValidateName()` — domain-level name validation

**Behaviors to verify:**

- State v2 round-trips correctly through marshal/unmarshal (including SyncState and credentials)
- Credentials appear in the on-disk file but are excluded from API serialization (`json:"-"`)
- Loading a v1 state file auto-migrates to v2 (sync.phase=idle, credentials_pending=true on all branches)
- Loading state with missing version treats it as v1
- Loading state with a future version fails with a clear error message
- State file is written atomically (temp + rename, not direct write)
- State file and temp file have `0600` permissions
- State file is updated after each mutating operation (create, delete, suspend, resume)
- Snapshot names match `snap-YYYYMMDD-HHMMSS` format, are always UTC, and sort lexicographically = chronologically
- Sync state transitions: idle→dumping→loading→replicating→ready; error state records class and detail
- `sync init` is refused when state is `ready` unless force is set
- `sync repair` is only valid when error_class is "replication"
- `sync snapshot` is only valid when state is `ready`
- Branch name validation: accepts lowercase alphanumeric with hyphens/underscores; rejects uppercase, special chars, leading digits, >63 chars, consecutive hyphens, reserved names (`base`, `main`, `default`)

**Done when:** State file is v2 format. Migration works. All mutations persist immediately with atomic writes. Snapshot names are UTC-standardized. Branch name validation is domain-level.

---

### Step 4: Branch Credential Generation

**Design doc:** Section 10

**Sub-tasks:**

4.1 Credential generation — 32-byte random password, `root` username, timestamp
4.2 Runtime change — `MYSQL_ROOT_PASSWORD` instead of `MYSQL_ALLOW_EMPTY_PASSWORD`
4.3 Post-start login verification
4.4 `credentials_pending` migration path — generate + apply on resume/reconciliation
4.5 API: `POST /api/v1/branches/{name}/connect` endpoint returning credentials
4.6 API: credentials in create response, redacted from list/status responses
4.7 CLI: `mitosis branch connect` with `--url` and `--shell` (using `--defaults-extra-file`)

**Behaviors to verify:**

- Generated credentials have 32+ byte password and "root" username
- Branch list and status API responses do not contain passwords
- Branch create response includes credentials
- Connect endpoint returns credentials for a running branch
- Connect endpoint returns 404 for nonexistent branch, error with resume hint for suspended branch
- MySQL container starts with `MYSQL_ROOT_PASSWORD` set (no empty password)
- Post-start verification confirms login works with generated credentials
- v0 branches with `credentials_pending=true` get credentials generated and applied on resume
- `--shell` passes credentials via `--defaults-extra-file` (temp file with 0600, deleted after subprocess exits)

**Done when:** No branch uses empty passwords. Credentials persist in state. API correctly redacts/exposes credentials per endpoint.

---

### Step 5: TLS Transport

**Design doc:** Section 9

**Sub-tasks:**

5.1 Certificate generation — CA key/cert + server key/cert, 1-year validity
5.2 `mitosis init --server` generates certs when `tls.mode: self_signed`
5.3 Daemon startup uses `ListenAndServeTLS`, refuses start if certs missing
5.4 30-day expiry warning on startup
5.5 Client: load CA cert, `--insecure-skip-tls-verify` flag
5.6 `mitosis init --ca-cert <path>` for client setup

**Behaviors to verify:**

- Cert generation produces a valid CA + server cert pair; server cert is signed by the CA; validity is 1 year
- Server starts and serves HTTPS with self-signed certs
- Server refuses to start when cert files are missing (clear error message)
- Server starts with user-provided certs (`provided` mode)
- Server starts without TLS (`disabled` mode)
- Server logs a warning when cert expires within 30 days
- Client connects successfully when given the correct CA cert
- Client rejects connection with wrong CA (TLS verification works)
- `--insecure-skip-tls-verify` bypasses CA verification

**Done when:** Daemon serves HTTPS by default. Self-signed certs are auto-generated. Client verifies server cert. Expiry warnings work.

---

### Step 6: Sync and Base Runtime Hardening

**Design doc:** Section 11

**Sub-tasks:**

6.1 Base runtime separation — MySQL connector owns base startup, not treated as a branch
6.2 mydumper args: `--no-locks`, `--trx-consistency-only`, system DB exclusion, separate users
6.3 `long_query_guard_seconds` — check PROCESSLIST before dump, defer if long queries running
6.4 Replication position parsing and persistence
6.5 Snapshot flow: stop SQL thread → record position → ZFS snapshot → resume → prune
6.6 Sync state machine with phase tracking and error classes
6.7 `sync repair` — narrow scope (replication reconnect only)
6.8 Automatic snapshots on `snapshot_interval_minutes`
6.9 Concurrency: mutex on mutating sync operations, 409 on conflict

**Behaviors to verify:**

- mydumper is invoked with correct flags (`--no-locks`, `--trx-consistency-only`) and excludes system databases
- Dump uses `dump_user`, not `replication_user`
- Long query guard defers dump when long queries are running; proceeds when clear
- Replication position is correctly parsed from GTID sets and binlog file/position metadata
- Snapshot flow: SQL thread is stopped, position recorded, ZFS snapshot taken, SQL thread resumed, old snapshots pruned to retention limit
- Snapshot is refused when base runtime is unhealthy
- SQL thread is resumed even if the ZFS snapshot step fails
- Replication position is stored as ZFS user properties on the snapshot
- Automatic snapshots fire on the configured interval, only when sync state is `ready`
- Base runtime starts as its own entity (not a branch), reports health/replication/lag
- Repair reconnects stopped IO/SQL threads; rejects repair for dump/load errors
- Concurrent mutating sync operations return 409

**Done when:** Sync is a reliable pipeline with explicit state tracking. Base runtime is separated. Snapshots are automated. Repair is narrowly scoped.

---

### Step 7: Sync/Status APIs and CLI

**Design doc:** Sections 11.7-11.10, 14.5, 17

**Sub-tasks:**

7.1 API endpoints: `POST /sync/init`, `GET /sync/status`, `POST /sync/snapshot`, `POST /sync/repair`, `GET /snapshots`
7.2 API error format: consistent JSON envelope with `code`, `message`, `status`
7.3 Enhanced `GET /status` with connector type, base runtime, replication, snapshots, branch totals
7.4 CLI: `mitosis sync init`, `mitosis sync status`, `mitosis sync snapshot`, `mitosis sync repair`
7.5 Progress reporting: CLI polls `GET /sync/status` every 2 seconds, renders phase transitions

**Behaviors to verify:**

- All API errors return `{"error": {"code": "...", "message": "...", "status": N}}` format
- Sync init from idle starts sync; sync init when ready (without force) returns error; sync init with force re-syncs
- Sync status returns current phase, error class, and progress metadata
- Sync snapshot succeeds when ready, fails when not ready
- Sync repair succeeds for replication errors, returns 400 with guidance for dump/load errors
- Snapshots list returns snapshot names, timestamps, replication positions; empty list returns `[]` not `null`
- Status endpoint includes connector type, base runtime status, replication running/lag, last snapshot, snapshot count, branch totals
- CLI commands invoke the correct API endpoints

**Done when:** All sync and status endpoints work. Error format is consistent across all API endpoints. CLI commands match API.

---

### Step 8: Connectivity UX

**Design doc:** Section 13

**Sub-tasks:**

8.1 Client config: `connect.host` override
8.2 `internal/tunnel/tunnel.go` — SSH tunnel using local `ssh` binary
8.3 CLI: `mitosis branch connect` with `--url`, `--shell`, `--tunnel`
8.4 `--shell` uses `--defaults-extra-file` for credential passing

**Behaviors to verify:**

- Tunnel generates correct `ssh -L` command with configured user, host, and a free local port
- Connection output uses `connect.host` override when configured instead of server's advertise_address
- `--url` prints a `mysql://` DSN
- `--shell` generates a `--defaults-extra-file` invocation (temp file with 0600 permissions)
- `--tunnel` establishes forwarding before printing connection info

**Done when:** Laptop developers can connect to branches via host override or SSH tunnel. `--shell` passes credentials securely.

---

### Step 9: Metrics

**Design doc:** Section 14

**Sub-tasks:**

9.1 `internal/metrics/metrics.go` — Prometheus metric registration
9.2 Separate metrics listener on `:9100`
9.3 Instrument: branch counts, create duration, suspend/resume, sync/snapshot duration, replication gauges, ZFS usage, quota percentage, API latency

**Behaviors to verify:**

- All expected metrics are registered and scrapable
- Metrics listener runs on the configured port, separate from the main API
- Branch count metric reflects current count by status
- Replication lag metric reflects current lag
- ZFS quota usage metric reports per-branch percentage
- API latency metric records request duration

**Done when:** Prometheus can scrape `/metrics` on port 9100. All specified metrics are emitted.

---

### Step 10: Daemon Lifecycle and Reconciliation

**Design doc:** Sections 12.7, 18

**Sub-tasks:**

10.1 Graceful shutdown: stop listener → drain requests → persist state → leave containers
10.2 Reconciliation report mode (default): detect and log inconsistencies, no deletions
10.3 Reconciliation cleanup mode (`--reconcile-cleanup`): opt-in destructive cleanup
10.4 Bearer token auto-generation in `init --server`
10.5 Port allocation: lowest available, TIME_WAIT retry, clear error on exhaustion
10.6 Idle timeout: SHOW PROCESSLIST polling, auto-suspend

**Behaviors to verify:**

- Graceful shutdown drains in-flight requests, persists state, leaves branch containers running
- Reconciliation report mode logs orphan datasets and stale state entries but deletes nothing
- Reconciliation report mode marks branches as suspended when their container is gone (non-destructive)
- Reconciliation cleanup mode removes orphan datasets and stale entries
- Cleanup mode skips datasets created less than 5 minutes ago
- `init --server` auto-generates a 32+ byte token if operator doesn't provide one
- Port allocation picks the lowest available port in range
- Port allocation skips ports in TIME_WAIT
- Suspended branches release their ports; resumed branches get a new port
- Port exhaustion returns a clear error with branch count and range info
- Idle timeout auto-suspends branches with zero non-system MySQL connections for the configured duration
- `idle_timeout_minutes: 0` disables auto-suspension

**Done when:** Daemon shuts down gracefully. Reconciliation is safe by default. Port allocation handles edge cases. Idle branches auto-suspend.

---

### Step 11: Final Doc and CLI Cleanup

**Design doc:** Section 15

**Sub-tasks:**

11.1 Verify all CLI commands exist and work: `init`, `init --server`, `daemon`, `sync init/status/snapshot/repair`, `branch create/list/connect/delete/suspend/resume`, `status`, `doctor`
11.2 README quickstart is executable as written
11.3 Config examples match actual schema
11.4 PostgreSQL described as v2, not v1
11.5 MCP marked as experimental

**Behaviors to verify:**

- Every required CLI command is registered and prints help
- `mitosis init` writes a valid client config
- `mitosis init --server` writes a valid server config
- `mitosis doctor` runs and reports all checks
- README quickstart can be followed step-by-step without errors

**Done when:** Every command in section 15.3 exists and works. README quickstart can be followed without errors. Docs match reality.

---

## Integration Tests

Unit-level TDD tests (above) mock system boundaries. Integration tests exercise the real stack end-to-end. They run against real Docker containers, real ZFS (or a test pool), and the real daemon process.

### Test Infrastructure

All integration tests live under `tests/integration/`. They are gated behind a build tag:

```go
//go:build integration
```

Run with: `go test -tags integration ./tests/integration/...`

Prerequisites (checked by a test helper that skips if missing):

- Docker daemon running
- ZFS available (a test pool `mitosis-test-pool`, created by a setup script)
- Ports 8400 and 4001-4010 available
- `mydumper` / `myloader` installed (or available via Docker)
- A MySQL source instance (Docker container spun up by the test harness)

The test harness provides:

- `TestMain` in `tests/integration/harness_test.go` — starts a MySQL source container, creates the ZFS test pool, and tears both down after all tests
- `startDaemon(t, config)` — starts the mitosis daemon as a subprocess with a temp data dir, returns an API client and cleanup func
- `waitForReady(client, timeout)` — polls `GET /status` until the daemon is ready
- `mustExec(t, args...)` — runs the `mitosis` CLI binary and fails the test on non-zero exit

### Integration Test Suites

Write these after the corresponding step's unit tests and implementation are complete. Each suite tests the feature end-to-end through the public surface (API or CLI), not internal functions.

#### IT-1: Setup and Init Flow (after Steps 1-2)

```
tests/integration/init_test.go:
```

- `TestInitServer_WritesConfigAndCerts` — run `mitosis init --server` with env vars set for source credentials. Verify: server config file exists at expected path, TLS certs generated, config is valid YAML that parses into ServerConfig.
- `TestInitClient_WritesConfig` — run `mitosis init --ca-cert <path>` with API URL. Verify: client config file exists, CA cert is referenced.
- `TestDoctor_ReportsStatus` — run `mitosis doctor` against a valid environment. Verify: all checks pass. Then break one (stop Docker), re-run, verify that check fails with actionable message.

#### IT-2: Daemon Startup and Status (after Steps 3-5)

```
tests/integration/daemon_test.go:
```

- `TestDaemonStartup_TLS` — start daemon with self-signed TLS config. Verify: HTTPS is serving, `GET /status` returns 200 with valid bearer token, plain HTTP is refused.
- `TestDaemonStartup_StateMigration` — place a v1 state file in the data dir, start daemon. Verify: state file is rewritten as v2, existing branches have `credentials_pending: true`, sync phase is `idle`.
- `TestDaemonStartup_ReconciliationReportMode` — create an orphan ZFS dataset (no state entry), start daemon without `--reconcile-cleanup`. Verify: orphan is logged as a warning but NOT deleted.
- `TestDaemonShutdown_Graceful` — start daemon, create a branch, send SIGTERM. Verify: state file is persisted, branch container is still running.

#### IT-3: Full Branch Lifecycle (after Steps 4-6)

```
tests/integration/branch_lifecycle_test.go:
```

- `TestBranchLifecycle_CreateConnectDeletee` — full cycle:
  1. `POST /branches` with name `test-branch` → 201, response includes credentials
  2. Wait for branch ready (`IsBranchReady` polling)
  3. Connect to the branch MySQL instance using returned credentials → `SELECT 1` succeeds
  4. `GET /branches` → branch is listed, credentials are NOT in response
  5. `POST /branches/test-branch/connect` → credentials returned
  6. `DELETE /branches/test-branch` → 200
  7. `GET /branches` → empty list
  8. Verify ZFS dataset is cleaned up

- `TestBranchLifecycle_SuspendResume` — create branch, verify MySQL is reachable, suspend, verify container is stopped and port is released, resume, verify MySQL is reachable on (possibly different) port with same data.

- `TestBranchLifecycle_CredentialsPending` — start daemon with v1 state containing a running branch with no credentials. Verify: on reconciliation, credentials are generated and applied. Connect to the branch with new credentials.

- `TestBranchLifecycle_NameValidation` — attempt to create branches with invalid names (`Base`, `feat/slash`, `123num`, `a--b`). Verify: all rejected with 400 and specific error messages.

#### IT-4: Sync Pipeline (after Steps 6-7)

```
tests/integration/sync_test.go:
```

- `TestSyncPipeline_InitToReady` — full sync cycle:
  1. Source MySQL has a test database with tables and rows
  2. `POST /sync/init` → 200
  3. Poll `GET /sync/status` until phase is `ready` (timeout 5 min)
  4. Verify phases progressed: dumping → loading → replicating → ready
  5. `GET /snapshots` → at least one snapshot exists

- `TestSyncPipeline_SnapshotAndBranch` — after sync is ready:
  1. Insert a row into the source
  2. Wait for replication to catch up (poll replication lag)
  3. `POST /sync/snapshot` → new snapshot created
  4. Create a branch → branch has the new row
  5. Insert another row into the source → branch does NOT have it (branch is point-in-time)

- `TestSyncPipeline_RepairAfterReplicationBreak` — after sync is ready:
  1. Stop the base MySQL container's replication (simulate network blip by stopping IO thread)
  2. `GET /sync/status` → phase is `error`, error_class is `replication`
  3. Restart the source (or fix the simulated break)
  4. `POST /sync/repair` → 200
  5. `GET /sync/status` → phase is `ready`

- `TestSyncPipeline_ConcurrentMutations` — while sync init is running, fire `POST /sync/snapshot`. Verify: 409 Conflict response.

- `TestSyncPipeline_ForceReInit` — after sync is ready, `POST /sync/init` without force → error. `POST /sync/init?force=true` → sync restarts from dumping.

#### IT-5: Connectivity (after Step 8)

```
tests/integration/connect_test.go:
```

- `TestConnect_HostOverride` — configure client with `connect.host: 127.0.0.1`. Run `mitosis branch connect test-branch --url`. Verify: DSN contains `127.0.0.1`, not the daemon's advertise_address.

- `TestConnect_Shell` — run `mitosis branch connect test-branch --shell`. Verify: the spawned command uses `--defaults-extra-file`, the temp file has `0600` permissions, the temp file is deleted after the process exits.

- `TestConnect_CLIOutputFormats` — create a branch, then verify:
  - default output shows host:port with masked password
  - `--url` shows a valid `mysql://` DSN
  - both formats use the correct (current) port

#### IT-6: Metrics (after Step 9)

```
tests/integration/metrics_test.go:
```

- `TestMetrics_Scrapable` — start daemon, scrape `http://127.0.0.1:9100/metrics`. Verify: response is valid Prometheus exposition format, contains expected metric names.

- `TestMetrics_BranchCountUpdates` — start daemon, scrape metrics (branch count = 0). Create a branch, scrape again (branch count = 1 running). Suspend it, scrape (running = 0, suspended = 1). Delete it, scrape (all = 0).

- `TestMetrics_ReplicationLag` — after sync is ready, scrape metrics. Verify: `mitosis_replication_lag_seconds` exists and is a finite number. `mitosis_replication_running` is 1.

#### IT-7: Idle Timeout and Port Allocation (after Step 10)

```
tests/integration/lifecycle_test.go:
```

- `TestIdleTimeout_AutoSuspend` — configure `idle_timeout_minutes: 1` (use a short interval for testing). Create a branch, do NOT connect to it. Wait >1 minute. Verify: branch is auto-suspended, port is released.

- `TestPortAllocation_ReuseAfterDelete` — create a branch (gets port N), delete it, create another. Verify: the new branch gets port N (lowest available).

- `TestPortAllocation_SuspendRelease` — create two branches (ports N, N+1). Suspend the first. Create a third. Verify: third branch gets port N (released by suspension), not N+2.

#### IT-8: End-to-End Quickstart (after Step 11)

```
tests/integration/quickstart_test.go:
```

- `TestQuickstart_FullFlow` — the README quickstart as a single test:
  1. `mitosis init --server` (with test config)
  2. Start daemon
  3. `mitosis sync init` (wait for ready)
  4. `mitosis branch create dev-1`
  5. `mitosis branch connect dev-1 --url` → get DSN
  6. Connect to branch MySQL using DSN → `SELECT 1` succeeds
  7. `mitosis branch list` → shows `dev-1`
  8. `mitosis status` → shows healthy system with 1 branch
  9. `mitosis branch delete dev-1`
  10. `mitosis status` → 0 branches
  11. Stop daemon gracefully

  This is the single most important integration test. If this passes, v1 works.

### Integration Test Checklist

- [ ] IT-1: Setup and init flow
- [ ] IT-2: Daemon startup and status
- [ ] IT-3: Full branch lifecycle
- [ ] IT-4: Sync pipeline
- [ ] IT-5: Connectivity
- [ ] IT-6: Metrics
- [ ] IT-7: Idle timeout and port allocation
- [ ] IT-8: End-to-end quickstart

### When to Write Integration Tests

Integration tests are written **after** the corresponding step's unit tests and implementation are green. They are not part of the RED-GREEN-REFACTOR loop — they are a verification layer on top.

Sequence:
1. Complete step N with TDD (unit tests + implementation)
2. Write the integration test suite for step N
3. If the integration test fails, diagnose and fix — this is a real bug, not a TDD cycle
4. Mark the integration test checklist item as done
5. Move to step N+1

Integration tests may be written by a **separate sub-agent** running in parallel with the next step's unit-level TDD work, as long as step N's implementation is merged and stable.

---

## Checklist

Use this checklist to track progress. Mark items `[x]` as they are completed. Update this file directly after each sub-task.

### Step 1: Connector Abstraction Foundation
- [x] 1.1 `internal/connector/connector.go` — Type constant + Connector interface
- [x] 1.2 `internal/connector/registry.go` — thread-safe registry
- [x] 1.3 `internal/connectors/mysql/connector.go` — MySQL connector impl
- [x] 1.4 `internal/connector/branch_runtime.go` — BranchRuntime interface
- [x] 1.5 Refactor `internal/branch/manager.go` to use BranchRuntime (zero `internal/mysql` imports)
- [x] 1.6 Move MySQL sync logic into `internal/connectors/mysql/`
- [x] Step 1 complete: `go test ./...` passes, review against design doc

### Step 2: Config Split and Secret Resolution
- [x] 2.1 `internal/secret/secret.go` — SecretRef + Resolve (Value, Env)
- [x] 2.2 `internal/config/server.go` — ServerConfig struct
- [x] 2.3 `internal/config/client.go` — ClientConfig struct
- [x] 2.4 `internal/config/compat.go` — v0 backward-compatible loading
- [x] 2.5 Config file location resolution (flag > env > default)
- [x] 2.6 `cmd/mitosis/init.go` — `mitosis init` + `mitosis init --server`
- [x] 2.7 `cmd/mitosis/doctor.go` — `mitosis doctor`
- [x] Step 2 complete: `go test ./...` passes, review against design doc
- [ ] **IT-1**: Integration test — setup and init flow

### Step 3: State v2 and Persist-After-Mutation
- [x] 3.1 `stateFileV2` struct with Version, Connector, Sync, Branches
- [x] 3.2 `SyncState` struct with Phase, ErrorClass, ErrorDetail, timestamps
- [x] 3.3 Branch gains Credentials (custom marshal) + CredentialsPending
- [x] 3.4 State migration v1 → v2
- [x] 3.5 Atomic write (temp + rename, 0600)
- [x] 3.6 Persist-after-mutation for all mutating operations
- [x] 3.7 Snapshot naming: `snap-YYYYMMDD-HHMMSS` UTC
- [x] 3.8 `branch.ValidateName()` — domain-level validation
- [x] Step 3 complete: `go test ./...` passes, review against design doc

### Step 4: Branch Credential Generation
- [x] 4.1 Credential generation (32-byte password, root username)
- [x] 4.2 Runtime: MYSQL_ROOT_PASSWORD instead of MYSQL_ALLOW_EMPTY_PASSWORD
- [x] 4.3 Post-start login verification
- [x] 4.4 credentials_pending migration path
- [x] 4.5 API: `POST /branches/{name}/connect` endpoint
- [x] 4.6 API: credentials in create response, redacted from list/status
- [x] 4.7 CLI: `branch connect` with `--url`, `--shell` (defaults-extra-file)
- [x] Step 4 complete: `go test ./...` passes, review against design doc

### Step 5: TLS Transport
- [x] 5.1 Certificate generation (CA + server cert, 1-year validity)
- [x] 5.2 `init --server` generates certs for self_signed mode
- [x] 5.3 Daemon uses ListenAndServeTLS, refuses start if certs missing
- [x] 5.4 30-day expiry warning
- [x] 5.5 Client: load CA cert, `--insecure-skip-tls-verify`
- [x] 5.6 `mitosis init --ca-cert <path>`
- [x] Step 5 complete: `go test ./...` passes, review against design doc
- [ ] **IT-2**: Integration test — daemon startup and status (TLS, state migration, reconciliation)
- [ ] **IT-3**: Integration test — full branch lifecycle (create, connect, suspend, resume, delete, credentials)

### Step 6: Sync and Base Runtime Hardening
- [x] 6.1 Base runtime separation (MySQL connector owns base startup)
- [x] 6.2 mydumper args (--no-locks, --trx-consistency-only, system DB exclusion)
- [x] 6.3 long_query_guard_seconds
- [x] 6.4 Replication position parsing and persistence
- [x] 6.5 Snapshot flow (stop SQL thread → record → ZFS snapshot → resume → prune)
- [x] 6.6 Sync state machine with phase tracking and error classes
- [x] 6.7 `sync repair` — replication reconnect only
- [x] 6.8 Automatic snapshots on interval
- [x] 6.9 Concurrency mutex, 409 on conflict
- [x] Step 6 complete: `go test ./...` passes, review against design doc

### Step 7: Sync/Status APIs and CLI
- [x] 7.1 Sync API endpoints (init, status, snapshot, repair, snapshots list)
- [x] 7.2 API error format (consistent JSON envelope)
- [x] 7.3 Enhanced `GET /status`
- [x] 7.4 CLI: `sync init/status/snapshot/repair`
- [x] 7.5 Progress reporting (CLI polls sync/status)
- [x] Step 7 complete: `go test ./...` passes, review against design doc
- [ ] **IT-4**: Integration test — sync pipeline (init→ready, snapshot+branch, repair, concurrency)

### Step 8: Connectivity UX
- [x] 8.1 Client config: `connect.host` override
- [x] 8.2 `internal/tunnel/tunnel.go` — SSH tunnel
- [x] 8.3 CLI: `branch connect` with `--url`, `--shell`, `--tunnel`
- [x] 8.4 `--shell` uses `--defaults-extra-file`
- [x] Step 8 complete: `go test ./...` passes, review against design doc
- [ ] **IT-5**: Integration test — connectivity (host override, shell, CLI output formats)

### Step 9: Metrics
- [x] 9.1 `internal/metrics/metrics.go` — Prometheus registration
- [x] 9.2 Separate metrics listener on :9100
- [x] 9.3 Instrument all specified metrics
- [x] Step 9 complete: `go test ./...` passes, review against design doc
- [ ] **IT-6**: Integration test — metrics (scrapable, branch count updates, replication lag)

### Step 10: Daemon Lifecycle and Reconciliation
- [x] 10.1 Graceful shutdown (drain → persist → leave containers)
- [x] 10.2 Reconciliation report mode (default, non-destructive)
- [x] 10.3 Reconciliation cleanup mode (`--reconcile-cleanup`)
- [x] 10.4 Bearer token auto-generation
- [x] 10.5 Port allocation (lowest available, TIME_WAIT retry)
- [x] 10.6 Idle timeout (SHOW PROCESSLIST polling, auto-suspend)
- [x] Step 10 complete: `go test ./...` passes, review against design doc
- [ ] **IT-7**: Integration test — idle timeout and port allocation

### Step 11: Final Doc and CLI Cleanup
- [x] 11.1 All CLI commands exist and print help
- [x] 11.2 README quickstart is executable
- [x] 11.3 Config examples match schema
- [x] 11.4 PostgreSQL described as v2
- [x] 11.5 MCP marked as experimental
- [ ] **IT-8**: Integration test — end-to-end quickstart (the README flow as a test)
- [x] Step 11 complete: `go test ./...` passes, all integration tests pass, v1 exit criteria met

---

## Parallelization with Sub-Agents

Within each step, some sub-tasks are independent and can be worked on concurrently using sub-agents. Use this when:

- Two sub-tasks touch **different packages** with no shared state
- Both sub-tasks have **well-defined interfaces** agreed upon in the planning phase
- Neither sub-task depends on the output of the other

### How to parallelize

1. **Agree on interfaces first.** Before spawning agents, define the shared types/interfaces both sides will use. Write these to disk so both agents see them.
2. **Spawn sub-agents in isolated worktrees.** Each agent gets `isolation: "worktree"` so they work on separate copies.
3. **Each agent follows the same TDD loop.** Every agent reads `~/.agents/skills/tdd/SKILL.md` and does RED → GREEN → REFACTOR independently.
4. **Merge sequentially.** When both agents complete, merge one at a time. Run `go test ./...` after each merge.
5. **Never parallelize within a TDD cycle.** One test → one implementation is always serial. Parallelism is between independent sub-tasks, not within a single behavior's RED-GREEN loop.

### Parallelization map

These sub-tasks within each step are safe to run concurrently:

**Step 1:**
- Agent A: 1.1 + 1.2 (connector package + registry)
- Agent B: 1.4 (BranchRuntime interface)
- Then serial: 1.3, 1.5, 1.6 (depend on outputs of A and B)

**Step 2:**
- Agent A: 2.1 (secret resolution)
- Agent B: 2.2 + 2.3 (server config + client config structs)
- Then serial: 2.4, 2.5, 2.6, 2.7 (depend on config structs + secret types)

**Step 3:**
- Agent A: 3.7 (snapshot naming) + 3.8 (branch name validation)
- Agent B: 3.1 + 3.2 + 3.3 (state v2 structs)
- Then serial: 3.4, 3.5, 3.6 (depend on state structs)

**Step 4:**
- Agent A: 4.1 (credential generation) + 4.2 (runtime change)
- Agent B: 4.5 + 4.6 (API endpoints)
- Then serial: 4.3, 4.4, 4.7 (integration across both)

**Step 5:**
- Agent A: 5.1 (cert generation library)
- Agent B: 5.5 (client CA loading + insecure flag)
- Then serial: 5.2, 5.3, 5.4, 5.6 (wiring)

**Step 6:**
- Agent A: 6.1 (base runtime separation) + 6.2 (mydumper args) + 6.3 (long query guard)
- Agent B: 6.4 (replication position parsing)
- Agent C: 6.6 (sync state machine)
- Then serial: 6.5, 6.7, 6.8, 6.9 (depend on state machine + replication + base runtime)

**Step 7:**
- Agent A: 7.2 (error format middleware)
- Agent B: 7.1 (sync endpoints)
- Then serial: 7.3, 7.4, 7.5

**Step 8:** Small enough to run serial.

**Step 9:** Small enough to run serial.

**Step 10:**
- Agent A: 10.1 (graceful shutdown) + 10.4 (token generation)
- Agent B: 10.5 (port allocation) + 10.6 (idle timeout)
- Then serial: 10.2, 10.3 (reconciliation — depends on understanding full state)

**Step 11:** Run serial (verification, not implementation).

### Sub-agent prompt template

When spawning a sub-agent, use this structure:

```
You are implementing sub-task {N.X} of mitosis v1.

Read these files before starting:
- docs/v1-design.md (section {N})
- ~/.agents/skills/tdd/SKILL.md and its companion files

Shared interfaces have been written to:
- internal/connector/connector.go (if applicable)
- internal/config/server.go (if applicable)

Your task: {description}

Behaviors to verify: {subset of behaviors for this sub-task}

Follow vertical-slice TDD: one test → one implementation → repeat.
Mock only at system boundaries.
Run `go test ./...` before marking complete.
```

---

## Rules

1. **Follow the TDD skill.** Read `~/.agents/skills/tdd/SKILL.md` and its companion files before starting. Follow the vertical-slice workflow exactly — never batch tests.
2. **One step at a time.** Complete step N before starting step N+1. Each step should end with all tests passing.
3. **Confirm behaviors first.** At the start of each step, present the behaviors you plan to verify and get my approval before writing any code.
4. **One test → one implementation → repeat.** Each test responds to what you learned from the previous cycle. Don't anticipate future tests.
5. **Tests verify behavior through public interfaces.** Mock only at system boundaries (Docker, ZFS, MySQL connections, filesystem). Never mock your own packages.
6. **Use worktrees for isolation.** Each major step gets its own branch. Merge to main when the step passes review.
7. **Run existing tests after every change.** Regressions are bugs. `go test ./...` must pass at every checkpoint.
8. **Check the design doc.** If you're unsure about a decision, re-read the relevant section of `docs/v1-design.md`. The design doc is the source of truth.
9. **Don't over-build.** If a test doesn't demand it, don't write it. If the design doc doesn't specify it, don't invent it.
10. **Commit after each sub-step.** Small, well-described commits. Not one giant commit per step.
11. **Parallelize where safe.** Use the parallelization map above. Spawn sub-agents with `isolation: "worktree"` for independent sub-tasks. Always agree on interfaces before spawning. Merge one at a time, test after each merge.
