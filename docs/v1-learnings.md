# mitosis v0 PoC -- Learnings for v1

What we learned building and testing the v0 proof-of-concept against a ~2 GB Aurora MySQL staging database on a t4g.medium EC2 branch host with ZFS and Docker.

---

## What to Avoid

Things that caused problems or were bad decisions in v0.

### 1. Storing credentials in plaintext YAML

The server config stores the RDS password and API token in plain text in `~/.mitosis/config.yaml`. Anyone with read access to the file or the EC2 instance can extract production database credentials. v1 must integrate with AWS Secrets Manager or, at minimum, support environment variable references in the config file so secrets never land on disk.

### 2. mydumper without `--no-locks`

Aurora MySQL (and RDS with restricted grants) does not allow `LOCK TABLES` for normal users. The initial sync failed with a permissions error until we added `--no-locks` to the mydumper invocation. For v1, the sync module should detect whether the source is Aurora or vanilla RDS (via `SELECT AURORA_VERSION()` or checking the engine metadata) and adjust mydumper flags automatically.

### 3. mydumper without `--long-query-guard`

The default 60-second long-query guard caused mydumper to abort on staging because long-running analytical queries were active. We bumped the guard to 300 seconds to work around this. v1 should expose `long_query_guard_seconds` as a config option under the `sync:` section rather than relying on a hardcoded default.

### 4. RDS dump overwriting the mysql system database

mydumper dumps all databases by default, including `mysql`, `sys`, `performance_schema`, and `information_schema`. When myloader restores the `mysql` database, it overwrites the `mysql.user` table on the base instance, destroying the root user authentication that branches depend on. v1 must exclude system databases from the dump by passing `--regex '^(?!mysql\.|sys\.|performance_schema\.|information_schema\.)'` to mydumper, or by running a post-load SQL step that unconditionally re-creates the root user.

### 5. Assuming `/dev/xvdf` for the EBS device

The `setup-host.sh` script and user-data hardcode `/dev/xvdf` as the EBS volume device path. Nitro-based instances (which include r6g) expose EBS volumes as `/dev/nvme*` devices. The setup script waited forever for a device that did not exist. v1 should auto-detect the attached EBS volume using `lsblk` or NVMe identifiers (`nvme id-ctrl`) rather than assuming a fixed device path.

### 6. Deploying to the wrong VPC

We initially launched the EC2 branch host into a staging VPC that had no route to the RDS instance in the default VPC. The sync command hung on the mydumper connection attempt with no useful error message. v1 should validate VPC connectivity during `mitosis init --server` by testing a TCP connection to the RDS host and port before writing the config, and should surface a clear error if the connection fails.

---

## What to Improve

Things that work in v0 but need hardening for production.

### 1. Root user without password on branches

Branch MySQL containers run with `MYSQL_ALLOW_EMPTY_PASSWORD=1` and expose an unauthenticated root user. This was acceptable for the PoC because access is gated by AWS security groups, but v1 should generate a random password per branch at creation time. The password gets returned in the `branch create` API response and CLI output alongside the connection string. This gives each branch its own credential, so even if one branch's connection string leaks, other branches and the base replica remain inaccessible. The implementation is straightforward: generate a random token during `Create()`, pass it as `MYSQL_ROOT_PASSWORD` to the Docker container, and include it in the API response. The `branch connect --shell` command can inject it automatically so the UX stays frictionless.

### 2. No TLS on the REST API

All traffic between the CLI and the daemon (including the API token in the Authorization header) is sent in plaintext over HTTP. v1 must add TLS to the API listener, at minimum with a self-signed certificate generated during `mitosis init --server`, and ideally with support for user-provided certificates or ACME.

### 3. Daemon runs as root

The mitosis daemon runs as root because ZFS commands require elevated privileges. This means a vulnerability in the REST API handler could lead to full host compromise. v1 should use privilege separation: run the API server as an unprivileged user, and delegate ZFS and Docker operations to a small privileged helper process communicating over a Unix socket.

### 4. No replication in PoC

The `mitosis` RDS user lacked `REPLICATION SLAVE` grants in our test environment, so the v0 sync module only performs a dump-and-load without configuring binlog replication. Branches are created from a point-in-time snapshot of the initial dump and drift further from production over time. v1 must implement the continuous binlog replication path (Phases 4-6 in the design doc) so that new branches are created from near-real-time snapshots.

### 5. Single-user dump and replication

v0 uses one MySQL user (`mitosis`) for both the mydumper dump and binlog replication. If the dump user's grants are too broad, a configuration mistake could allow writes to production. v1 should use separate users: a read-only user with `SELECT, SHOW VIEW, TRIGGER, EVENT, LOCK TABLES, PROCESS` for dumps, and a dedicated replication user with only `REPLICATION SLAVE, REPLICATION CLIENT`.

### 6. `ensureRemoteRoot` is best-effort

After starting a branch container, the daemon runs a SQL statement to create `root@'%'` with no password. This silently fails if the dump included the `mysql.user` table (see "What to Avoid" item 4), leaving the branch inaccessible. v1 should exclude system databases from dumps entirely, making this post-start fixup unnecessary. As a fallback, the branch startup sequence should verify that root login works and fail loudly if it does not.

### 7. No progress reporting for sync

`mitosis sync` prints phase headers ("Dumping from RDS...", "Loading into base instance...") but does not show real-time progress. For a 28 GB database, the dump takes ~15 minutes and the load takes ~25 minutes with no feedback. v1 should parse mydumper and myloader output to stream progress (bytes dumped/loaded, tables completed, estimated time remaining).

### 8. State file has no versioning or migration logic

The `state.json` file includes a `"version": 1` field, but there is no code to handle schema evolution. If the state format changes between releases, existing state files will fail to load. v1 should implement a migration framework that reads the version field and applies transforms incrementally (v1 -> v2 -> v3, etc.) before loading.

### 9. Snapshot naming is inconsistent

During development we used `snap-init`, `snap-initial`, `snap-latest`, and `snap-{timestamp}` in different code paths and test runs. This made it difficult to reason about snapshot ordering and led to a bug where `GetLatestSnapshot()` returned an alphabetically-last name instead of the chronologically-last one. v1 should standardize on `snap-{YYYYMMDD-HHMMSS}` everywhere and sort by the ZFS `creation` property, not by name.

### 10. Docker SDK pulls heavy transitive dependencies

Adding `github.com/docker/docker` as a dependency brought in approximately 30 transitive modules including OpenTelemetry, gRPC, and protobuf packages. This bloats the binary and slows down builds. Consider replacing the Docker SDK with direct HTTP calls to the Docker Engine API via the `/var/run/docker.sock` Unix socket. The API surface we use (create container, start, stop, remove, exec, list) is straightforward REST.

---

## Must Think About for v1 (Production Grade)

Critical design decisions that were deferred or not addressed in v0.

### 1. Multi-database engine support

The interface abstractions (`zfs.Manager`, `mysql.Engine`) were designed with engine portability in mind. However, the sync module (`mydumper`/`myloader` invocations), container configuration (MySQL-specific flags like `--skip-log-bin`, `--server-id`), and health checks (`mysqladmin ping`) are all hardcoded for MySQL. Adding Postgres support requires a proper engine abstraction layer that encapsulates dump/load tooling, container config, health probes, and replication setup behind a common interface.

### 2. TCP proxy with wake-on-connect

Deferred from v0. For production deployments with many users, idle branches should auto-resume when a MySQL client connects. This requires a lightweight TCP proxy on each branch port that detects incoming connections, triggers `Resume()`, waits for MySQL to become ready, and then proxies the connection through. Without this, users must manually run `mitosis branch resume` before connecting to a suspended branch.

### 3. Observability

v0 uses `zerolog` for structured logging but has no metrics, traces, or alerting. For production, v1 needs:

- **Prometheus metrics:** branch count (by status), branch creation latency, ZFS pool usage and per-branch disk delta, replication lag (seconds behind source), sync duration, API request rate and latency.
- **Alerting:** replication stopped, replication lag exceeding threshold, ZFS pool usage above 80%, branch creation failures.
- A `/metrics` endpoint on the daemon for scraping.

### 4. Backup and disaster recovery

If the EBS volume or ZFS pool is lost, all branches and the base dataset are gone. The only recovery path is a full re-sync from RDS, which takes 40+ minutes for 28 GB. v1 should support:

- ZFS send/receive to stream snapshots to S3 (or another EBS volume) for disaster recovery.
- Periodic automated backups with configurable retention.
- Documented recovery runbook.

### 5. Resource limits per branch

v0 sets ZFS quotas (default 10 GB) to limit disk usage per branch, but places no CPU or memory constraints on the Docker containers. A single branch running a heavy query (e.g., a full table scan with a large sort) can consume all available memory or CPU, starving other branches and the base replica. v1 should set `--memory` and `--cpus` limits on branch containers, with configurable defaults.

### 6. Concurrent operations

The branch manager uses a single `sync.RWMutex` to serialize all operations. This is adequate for the v0 limit of 10 branches with a single admin, but will become a bottleneck with more users. Creating branch A blocks listing branch B. v1 should implement per-branch locking so that operations on different branches can proceed concurrently, with a global lock held only for port allocation and state persistence.

### 7. Graceful handling of ZFS pool full

When a ZFS pool reaches 100% capacity, it can enter a state where datasets become unmountable and `zfs destroy` may fail. Recovery requires manual intervention. v1 must:

- Monitor pool usage continuously and expose it via metrics.
- Refuse new branch creation when pool usage exceeds a configurable threshold (e.g., 85%).
- Auto-suspend idle branches to reclaim space when usage exceeds a warning threshold.
- Alert operators before the pool reaches critical capacity.

### 8. Data masking and PII scrubbing

Production database branches contain real user data, which may include PII (names, emails, addresses, payment info). For compliance with GDPR, CCPA, and internal data policies, v1 should support configurable scrubbing rules applied during the sync phase. These rules would define per-table, per-column transformations (e.g., hash emails, randomize names, mask credit card numbers) that run as a post-load SQL step or as a myloader filter.

### 9. Audit logging

v0 logs operational events (branch created, branch deleted) via zerolog, but has no structured audit trail. For compliance and incident response, v1 needs:

- Persistent audit log recording who (API token identity) performed what action (create, delete, suspend, resume) on which branch, and when.
- For MCP `run_query` calls: log the SQL statement, the branch it targeted, and the caller identity.
- Audit log should be queryable and exportable, not just written to stdout.

### 10. MCP `run_query` guardrails

The `run_query` tool is defined in the v0 design with guardrails (30-second timeout, 1000-row cap, 1 MB result cap) but these were not implemented in the PoC. Without guardrails, an agent can run a `SELECT *` on a large table and produce a multi-gigabyte result that exhausts memory. v1 must enforce:

- Statement timeout via `SET SESSION max_execution_time = 30000` (or `KILL QUERY` after deadline).
- Row limit by wrapping queries or streaming with an early cutoff.
- Result size cap by measuring serialized response size during streaming.
- ZFS quota enforcement: refuse queries if the branch is near its disk quota (to prevent transaction log growth from filling the pool).

### 11. Connection strings show private IPs unusable from local machines

The `branch create` and `branch connect` commands print the EC2 private IP (e.g. `172.31.33.79:4002`) as the connection host. This only works from within the VPC. Developers connecting from their laptops need SSH tunnels and must mentally replace the host with `127.0.0.1`.

v1 should solve this with a layered approach:

- **`connect_host` in client config** -- a client-side override (e.g. `connect_host: 127.0.0.1`) so the CLI prints the right address for each user's setup. Tunneling users set it to `127.0.0.1`, VPN users set it to the private IP, direct users set it to the public IP or DNS.
- **Built-in tunnel mode** -- `mitosis branch connect --tunnel <name>` establishes the SSH tunnel and MySQL connection in one step. The CLI knows the EC2 host from the API URL and the branch port from the API response.
- **WireGuard or Tailscale VPN** -- for teams, a lightweight VPN to the branch host eliminates tunnels entirely. The advertise_address becomes the VPN IP and everything works directly.
- **Public endpoint with TLS + auth** -- expose branch ports via a TLS-terminating reverse proxy (e.g. nginx or Caddy) with client certificate auth. Most secure, most complex, but lets developers connect from anywhere without tunnels or VPNs.

The right answer depends on team size and security posture. For small teams, `connect_host` + SSH tunnel is sufficient. For larger deployments, the VPN or TLS proxy approach scales better.
