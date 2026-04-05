# mitosis — v0 Build Specification

> An open-source CLI tool that creates instant, isolated copies (branches) of an AWS RDS MySQL database using ZFS copy-on-write snapshots on an EC2 instance. Coding agents like Claude Code can safely run queries and mutations against these branches with zero risk to production.

## Project Overview

**Name:** mitosis
**Language:** Go 1.22+
**Scope (v0):** AWS RDS MySQL only. Single EC2 branch host with ZFS. CLI + REST API + MCP server.
**Target database size:** ~28 GB (PoC). Document as the tested limit for r6g.xlarge.
**Max branches:** 10
**License:** Apache 2.0

**Repo structure:**

```
mitosis/
├── cmd/
│   └── mitosis/
│       └── main.go              # CLI entrypoint (cobra)
├── internal/
│   ├── config/
│   │   └── config.go            # YAML config loading (yaml.v3 + os.ReadFile)
│   ├── zfs/
│   │   └── zfs.go               # ZFS snapshot/clone operations (os/exec)
│   ├── mysql/
│   │   └── mysql.go             # MySQL lifecycle (Docker SDK)
│   ├── sync/
│   │   └── sync.go              # RDS → branch host data sync (mydumper only)
│   ├── branch/
│   │   └── manager.go           # Branch CRUD orchestration
│   └── api/
│       └── server.go            # REST API (chi router)
├── docker/
│   ├── mysql-8.0/
│   │   └── Dockerfile           # FROM mysql:8.0 (minimal, for future engine expansion)
│   └── mysql-8.4/
│       └── Dockerfile           # FROM mysql:8.4
├── scripts/
│   ├── setup-host.sh            # EC2 instance setup (ZFS, Docker, etc.)
│   └── setup-rds.sh             # RDS configuration helper
├── configs/
│   └── mitosis.example.yaml     # Example config
├── go.mod
├── go.sum
├── Makefile
└── README.md
```

**Note:** No `proxy/` package in v0. TCP proxy with wake-on-connect is deferred to v1.
**Note:** MCP server lives in `cmd/mitosis/` as the `mitosis mcp serve` subcommand, not a separate binary.

---

## Architecture

```
AWS Account
┌───────────────────────────────────────────────────────────────┐
│                                                               │
│  ┌─────────────────┐        ┌──────────────────────────────┐  │
│  │  RDS MySQL      │        │  EC2 Branch Host             │  │
│  │  (production)   │──dump──│  (r6g.xlarge, Ubuntu 22.04)  │  │
│  │                 │        │                              │  │
│  │                 │        │  EBS gp3 Volume (/dev/xvdf)  │  │
│  │                 │        │  └─ ZFS Pool: mitosis-pool   │  │
│  │                 │        │     ├─ base (MySQL datadir)  │  │
│  │                 │        │     ├─ branches/feat-1       │  │
│  │                 │        │     ├─ branches/debug-42     │  │
│  │                 │        │     └─ branches/test-migrate │  │
│  │                 │        │                              │  │
│  │                 │        │  Docker containers:          │  │
│  │                 │        │  ┌──────┐ ┌──────┐ ┌──────┐  │  │
│  │                 │        │  │mysql │ │mysql │ │mysql │  │  │
│  │                 │        │  │:4001 │ │:4002 │ │:4003 │  │  │
│  │                 │        │  └──────┘ └──────┘ └──────┘  │  │
│  │                 │        │                              │  │
│  │                 │        │  mitosis daemon:             │  │
│  │                 │        │  ├─ REST API (:8400)         │  │
│  │                 │        │  └─ idle monitor             │  │
│  └─────────────────┘        └──────────────────────────────┘  │
│                                                               │
│  Same VPC / Security Group allows EC2 → RDS on port 3306     │
└───────────────────────────────────────────────────────────────┘

Team access:
  Developers connect to the daemon REST API remotely.
  They configure ~/.mitosis/config.yaml with the API URL + token.
  Branch MySQL ports (4001-4010) must also be reachable.
```

**Deployment model:** One admin (you) sets up the EC2 host, runs initial sync, and starts the daemon. Team members install the CLI and point it at the daemon via config. They never interact with RDS, ZFS, or Docker directly.

---

## Component Specifications

### 1. Config (`internal/config/config.go`)

Load from `~/.mitosis/config.yaml` or `--config` flag. Uses `gopkg.in/yaml.v3` and `os.ReadFile` directly — no Viper.

**Server config** (on EC2 host, written by `mitosis init --server`):

```yaml
# ~/.mitosis/config.yaml (server)
source:
  host: "mydb.abc123.us-east-1.rds.amazonaws.com"
  port: 3306
  user: "mitosis"              # single user for dump + replication
  password: "secret"           # v0: plaintext. v1: AWS Secrets Manager
  database: ""                 # empty = all databases
  version: "8.0"               # MySQL version on RDS

host:
  zfs_pool: "mitosis-pool"
  zfs_dataset: "mitosis-pool/base"
  branch_dataset_prefix: "mitosis-pool/branches"
  data_dir: "/mitosis/base"
  branch_dir: "/mitosis/branches"
  dump_dir: "/mitosis/dump"           # on ZFS pool, not /tmp
  advertise_address: "10.0.1.50"      # IP/DNS clients use to reach branch ports

branches:
  port_range_start: 4001
  port_range_end: 4010
  idle_timeout_minutes: 60
  max_branches: 10
  default_zfs_quota: "10G"            # per-branch ZFS quota

docker:
  image: "mitosis/mysql:8.0"
  network: "mitosis-net"

api:
  listen: "0.0.0.0:8400"
  token: "your-api-token"

sync:
  parallelism: 4
  snapshot_interval_minutes: 30       # simple interval, not cron
  snapshot_retention: 5
```

**Client config** (on developer machines, written by `mitosis init`):

```yaml
# ~/.mitosis/config.yaml (client)
api:
  url: "http://10.0.1.50:8400"
  token: "your-api-token"
```

Go structs:

```go
type Config struct {
    Source   SourceConfig   `yaml:"source"`
    Host     HostConfig     `yaml:"host"`
    Branches BranchConfig   `yaml:"branches"`
    Docker   DockerConfig   `yaml:"docker"`
    API      APIConfig      `yaml:"api"`
    Sync     SyncConfig     `yaml:"sync"`
}

type SourceConfig struct {
    Host     string `yaml:"host"`
    Port     int    `yaml:"port"`
    User     string `yaml:"user"`
    Password string `yaml:"password"`
    Database string `yaml:"database"`
    Version  string `yaml:"version"`
}

type HostConfig struct {
    ZFSPool             string `yaml:"zfs_pool"`
    ZFSDataset          string `yaml:"zfs_dataset"`
    BranchDatasetPrefix string `yaml:"branch_dataset_prefix"`
    DataDir             string `yaml:"data_dir"`
    BranchDir           string `yaml:"branch_dir"`
    DumpDir             string `yaml:"dump_dir"`
    AdvertiseAddress    string `yaml:"advertise_address"`
}

type BranchConfig struct {
    PortRangeStart     int    `yaml:"port_range_start"`
    PortRangeEnd       int    `yaml:"port_range_end"`
    IdleTimeoutMinutes int    `yaml:"idle_timeout_minutes"`
    MaxBranches        int    `yaml:"max_branches"`
    DefaultZFSQuota    string `yaml:"default_zfs_quota"`
}

type DockerConfig struct {
    Image   string `yaml:"image"`
    Network string `yaml:"network"`
}

type APIConfig struct {
    Listen string `yaml:"listen"`
    URL    string `yaml:"url"`
    Token  string `yaml:"token"`
}

type SyncConfig struct {
    Parallelism             int `yaml:"parallelism"`
    SnapshotIntervalMinutes int `yaml:"snapshot_interval_minutes"`
    SnapshotRetention       int `yaml:"snapshot_retention"`
}
```

---

### 2. ZFS Module (`internal/zfs/zfs.go`)

Wraps ZFS CLI commands. All operations use `os/exec` to call `zfs` and `zpool` binaries.

```go
package zfs

// Manager interface for testability (mock in unit tests).
type Manager interface {
    CreateSnapshot(name string) (string, error)
    ListSnapshots() ([]Snapshot, error)
    CreateBranch(snapshotName string, branchName string) (string, error)
    DestroyBranch(branchName string) error
    GetLatestSnapshot() (string, error)
    GetBranchDiskUsage(branchName string) (uint64, error)
    PruneSnapshots(keep int) error
    SetQuota(branchName string, quota string) error
    ListBranchDatasets() ([]string, error)
}

type manager struct {
    Pool           string // "mitosis-pool"
    BaseDataset    string // "mitosis-pool/base"
    BranchPrefix   string // "mitosis-pool/branches"
}

// CreateSnapshot creates a ZFS snapshot of the base dataset.
// Name format: mitosis-pool/base@snap-{timestamp}
// Command: zfs snapshot mitosis-pool/base@snap-20260406-140000
func (m *manager) CreateSnapshot(name string) (string, error)

// ListSnapshots returns all snapshots of the base dataset.
// Command: zfs list -t snapshot -o name,creation,used -s creation mitosis-pool/base
func (m *manager) ListSnapshots() ([]Snapshot, error)

// CreateBranch clones a snapshot into the branches prefix.
// Command: zfs clone mitosis-pool/base@snap-latest mitosis-pool/branches/{name}
// Then: zfs set quota={quota} mitosis-pool/branches/{name}
// Returns the mountpoint path (e.g., /mitosis/branches/{name})
func (m *manager) CreateBranch(snapshotName string, branchName string) (string, error)

// DestroyBranch destroys a branch dataset.
// Command: zfs destroy mitosis-pool/branches/{name}
func (m *manager) DestroyBranch(branchName string) error

// GetLatestSnapshot returns the most recent snapshot name.
func (m *manager) GetLatestSnapshot() (string, error)

// GetBranchDiskUsage returns bytes used by this branch's delta.
// Command: zfs get -Hp -o value used mitosis-pool/branches/{name}
func (m *manager) GetBranchDiskUsage(branchName string) (uint64, error)

// PruneSnapshots keeps only the N most recent snapshots.
func (m *manager) PruneSnapshots(keep int) error

// SetQuota sets a ZFS quota on a branch dataset.
// Command: zfs set quota={quota} mitosis-pool/branches/{name}
func (m *manager) SetQuota(branchName string, quota string) error

// ListBranchDatasets returns all dataset names under the branch prefix.
// Used for reconciliation on startup.
func (m *manager) ListBranchDatasets() ([]string, error)

type Snapshot struct {
    Name      string
    Created   time.Time
    UsedBytes uint64
}
```

**Implementation details:**
- All ZFS commands require root or a user in the `zfs` group. The mitosis daemon runs as root.
- Parse ZFS output with `-Hp` flag (scripting mode, tab-separated, raw bytes).
- Validate branch names: alphanumeric + hyphens only, max 63 chars.
- Before destroying a branch, ensure no Docker container is using it.
- Set ZFS quota on each branch at creation time (default 10G) to prevent any single branch from filling the pool.

---

### 3. MySQL Lifecycle (`internal/mysql/mysql.go`)

Manages Docker containers running MySQL on branch data directories. Uses the Docker SDK (`github.com/docker/docker`) for container management.

```go
package mysql

// Engine interface for testability (mock the Docker client in unit tests).
type Engine interface {
    StartBranch(branchName string, dataDir string, port int) (*BranchInstance, error)
    StopBranch(branchName string) error
    IsReady(branchName string) bool
    GetActiveConnections(branchName string, port int) (int, error)
    ListContainers(prefix string) ([]ContainerInfo, error)
}

type engine struct {
    DockerImage string
    Network     string
    Client      *client.Client // Docker SDK client
}

type BranchInstance struct {
    Name          string
    ContainerID   string
    Port          int
    DataDir       string  // ZFS mount: /mitosis/branches/{name}
    Status        string  // "running" | "suspended" | "starting"
    CreatedAt     time.Time
    LastActivity  time.Time
}

type ContainerInfo struct {
    Name        string
    ContainerID string
    Running     bool
}

// StartBranch starts a MySQL Docker container on the given data directory.
//
// Docker container config (via SDK):
//   Image: mitosis/mysql:8.0
//   Name: mitosis-{branchName}
//   Network: mitosis-net
//   Volumes: {dataDir}:/var/lib/mysql
//   Ports: {port}:3306
//   Env: MYSQL_ALLOW_EMPTY_PASSWORD=1
//   Cmd: --innodb-file-per-table=1
//        --server-id={uniqueID}
//        --skip-log-bin
//        --skip-replica-start
//
// Before starting, delete {dataDir}/auto.cnf to force new server UUID.
//
// After starting, poll until ready:
//   mysqladmin ping -h 127.0.0.1 --silent (via docker exec)
//   Retry every 500ms, timeout after 30s.
//
// Returns BranchInstance with status "running".
func (e *engine) StartBranch(branchName string, dataDir string, port int) (*BranchInstance, error)

// StopBranch stops and removes the Docker container.
// Does NOT destroy the ZFS branch — data persists for resume.
func (e *engine) StopBranch(branchName string) error

// IsReady checks if MySQL is accepting connections.
func (e *engine) IsReady(branchName string) bool

// GetActiveConnections returns count of non-Sleep connections.
// Runs: SELECT COUNT(*) FROM information_schema.processlist WHERE command != 'Sleep'
func (e *engine) GetActiveConnections(branchName string, port int) (int, error)

// ListContainers returns all containers with the mitosis- prefix.
// Used for reconciliation on startup.
func (e *engine) ListContainers(prefix string) ([]ContainerInfo, error)
```

**MySQL branch startup sequence:**
1. ZFS clone is already mounted at `/mitosis/branches/{name}`
2. Delete `auto.cnf` from data directory (force new server UUID)
3. Docker container starts with that path as `/var/lib/mysql`
4. InnoDB crash recovery runs automatically (1-3 seconds)
5. `mysqladmin ping` succeeds → branch is ready
6. Total time: ~4-8 seconds

**Critical MySQL flags for branches:**
- `--skip-log-bin`: branches don't need binary logging
- `--skip-replica-start`: don't try to connect to any replication source
- `--server-id={unique}`: must differ from source and other branches
- `--innodb-file-per-table=1`: ensures CoW efficiency

---

### 4. Data Sync (`internal/sync/sync.go`)

Syncs data from RDS MySQL to the base ZFS dataset. Uses mydumper/myloader exclusively (no mysqldump fallback). Initial dump + continuous binlog replication. The base dataset runs a persistent MySQL replica that stays seconds behind production.

```go
package sync

type Syncer struct {
    Source     SourceConfig
    ZFS       zfs.Manager
    MySQL     mysql.Engine
    Workers   int
    DumpDir   string        // /mitosis/dump (on ZFS pool)
}

type ReplicationStatus struct {
    Running        bool   `json:"running"`
    SourceHost     string `json:"source_host"`
    BinlogFile     string `json:"binlog_file"`
    BinlogPos      int64  `json:"binlog_pos"`
    SecondsBehind  *int   `json:"seconds_behind"`
    LastError      string `json:"last_error"`
}

// InitialSync performs the first full data load from RDS and starts continuous replication.
// This is a foreground operation with streaming progress output.
//
// PHASE 1: Initial dump with binlog position capture
//
//   If /mitosis/dump already exists (previous failed attempt), skip this phase.
//
//   mydumper \
//     -h {rds_host} -P {rds_port} -u {user} -p {pass} \
//     -t {workers} \
//     --triggers --routines --events \
//     -o /mitosis/dump
//
//   mydumper records binlog position in /mitosis/dump/metadata.
//   Parse this file to extract binlog_file and binlog_pos.
//
// PHASE 2: Start the base MySQL replica instance
//
//   Persistent container (--restart unless-stopped).
//
//   Image: mitosis/mysql:8.0
//   Name: mitosis-base
//   Network: mitosis-net
//   Volumes: /mitosis/base:/var/lib/mysql
//   Ports: 3307:3306
//   Cmd: --server-id=999
//        --innodb-file-per-table=1
//        --read-only=1
//        --super-read-only=0
//        --relay-log=mitosis-relay
//        --log-slave-updates=1
//
//   Wait for MySQL ready: mysqladmin ping
//
// PHASE 3: Load the dump into the base instance
//
//   myloader \
//     -h 127.0.0.1 -P 3307 -u root \
//     -t {workers} \
//     -d /mitosis/dump \
//     --overwrite-tables
//
//   On failure: dump files are preserved at /mitosis/dump.
//   User fixes the issue, re-runs "mitosis sync". Phase 1 is skipped
//   (dump already exists), base dataset is cleared, load retries from scratch.
//
// PHASE 4: Configure and start binlog replication from RDS
//
//   CHANGE REPLICATION SOURCE TO
//     SOURCE_HOST = '{rds_host}',
//     SOURCE_PORT = {rds_port},
//     SOURCE_USER = '{user}',
//     SOURCE_PASSWORD = '{pass}',
//     SOURCE_LOG_FILE = '{binlog_file from metadata}',
//     SOURCE_LOG_POS = {binlog_pos from metadata};
//
//   START REPLICA;
//
//   Verify: SHOW REPLICA STATUS
//     - Replica_IO_Running: Yes
//     - Replica_SQL_Running: Yes
//     - Seconds_Behind_Source: 0 (after catch-up)
//
// PHASE 5: Take the first ZFS snapshot
//
//   Call TakeSnapshot().
//
// PHASE 6: Clean up dump files
//
//   rm -rf /mitosis/dump
//
func (s *Syncer) InitialSync() error

// TakeSnapshot safely snapshots the live replica.
//
// Coordination sequence:
//   1. Connect to base MySQL instance (port 3307)
//   2. Stop the replication SQL thread (IO thread keeps receiving):
//        STOP REPLICA SQL_THREAD;
//   3. Flush tables to ensure all pages are on disk:
//        FLUSH TABLES;
//        FLUSH ENGINE LOGS;
//   4. Record the replication position for metadata:
//        SHOW REPLICA STATUS;  → extract Exec_Source_Log_Pos
//   5. Take ZFS snapshot (instant, atomic):
//        zfs snapshot mitosis-pool/base@snap-{YYYYMMDD-HHMMSS}
//   6. Resume the replication SQL thread:
//        START REPLICA SQL_THREAD;
//   7. Prune old snapshots based on retention config.
//
// Total downtime of replication: ~100ms (just the snapshot command).
// Existing branches are NOT affected. New branches use the latest snapshot.
//
func (s *Syncer) TakeSnapshot() (string, error)

// ScheduleSnapshots starts a goroutine that takes snapshots on a fixed interval
// using time.Ticker. Default: every 30 minutes.
func (s *Syncer) ScheduleSnapshots(intervalMinutes int) error

// GetReplicationStatus returns the current state of binlog replication.
func (s *Syncer) GetReplicationStatus() (*ReplicationStatus, error)

// RepairReplication attempts to fix common replication issues:
//   - If SQL thread stopped on error: skip the error and restart
//   - If IO thread stopped: reconnect to source
//   - Log all repair actions for audit
func (s *Syncer) RepairReplication() error
```

**RDS Prerequisites (document in README and setup script):**

```bash
# scripts/setup-rds.sh — Run these on your RDS instance via mysql client

# 1. Verify binary logging is enabled
SHOW VARIABLES LIKE 'log_bin';          -- must be ON
SHOW VARIABLES LIKE 'binlog_format';    -- should be ROW

# 2. Set binlog retention
CALL mysql.rds_set_configuration('binlog retention hours', 24);

# 3. Create a single mitosis user (dump + replication)
CREATE USER 'mitosis'@'%' IDENTIFIED BY 'strong-password-here';
GRANT SELECT, SHOW VIEW, TRIGGER, EVENT, LOCK TABLES, PROCESS,
      RELOAD, REPLICATION SLAVE, REPLICATION CLIENT
      ON *.* TO 'mitosis'@'%';
FLUSH PRIVILEGES;

# 4. Security group: allow inbound MySQL (3306) from EC2 branch host
```

**RDS replication notes:**
- RDS MySQL supports external replicas via standard binlog protocol
- RDS automatically purges binlogs after the retention period — 24h is safe
- v0 uses binlog file+position. GTID-based replication deferred to v1.

---

### 5. Branch Manager (`internal/branch/manager.go`)

Orchestrates ZFS + MySQL lifecycle. This is the core business logic.

```go
package branch

type Manager struct {
    ZFS       zfs.Manager
    MySQL     mysql.Engine
    Config    *config.BranchConfig
    Host      *config.HostConfig
    Branches  map[string]*Branch
    mu        sync.RWMutex
    portPool  *PortPool
    stateFile string  // /mitosis/state.json
}

type Branch struct {
    Name           string    `json:"name"`
    Port           int       `json:"port"`
    Snapshot       string    `json:"snapshot"`
    DesiredStatus  string    `json:"desired_status"`  // "running" | "suspended"
    ActualStatus   string    `json:"actual_status"`   // "running" | "suspended" | "creating" | "gone"
    DataDir        string    `json:"data_dir"`
    ZFSDataset     string    `json:"zfs_dataset"`
    ContainerID    string    `json:"container_id"`
    CreatedAt      time.Time `json:"created_at"`
    LastActivity   time.Time `json:"last_activity"`
    DiskUsage      uint64    `json:"disk_usage_bytes"`
}

// Create creates a new branch.
//
// Flow:
//   1. Validate branch name (alphanumeric + hyphens, max 63 chars)
//   2. Check max_branches limit (10)
//   3. Get latest snapshot (or specific snapshot if --from is provided)
//   4. Allocate port from port pool
//   5. zfs.CreateBranch(snapshot, name) → dataDir
//   6. zfs.SetQuota(name, defaultZFSQuota)
//   7. Delete {dataDir}/auto.cnf (force new server UUID)
//   8. mysql.StartBranch(name, dataDir, port)
//   9. Wait for MySQL ready
//   10. Store branch in state, persist to disk
//   11. Return Branch with connection details
//
func (m *Manager) Create(name string, fromSnapshot string) (*Branch, error)

// Delete stops the MySQL container and destroys the ZFS branch.
//
// Flow:
//   1. mysql.StopBranch(name)
//   2. zfs.DestroyBranch(name)
//   3. Release port back to pool
//   4. Remove from state, persist to disk
//
func (m *Manager) Delete(name string) error

// List returns all branches with current status and disk usage.
func (m *Manager) List() ([]*Branch, error)

// Get returns a single branch by name.
func (m *Manager) Get(name string) (*Branch, error)

// Suspend stops the MySQL container but keeps the ZFS branch.
func (m *Manager) Suspend(name string) error

// Resume restarts MySQL on a suspended branch's data directory.
func (m *Manager) Resume(name string) error

// MonitorIdle runs in a background goroutine.
// Every 60 seconds, checks each running branch:
//   - Get active connections via mysql.GetActiveConnections()
//   - If 0 active connections, update LastActivity if not already set
//   - If LastActivity > idle_timeout_minutes ago, call Suspend()
//   - Log all suspend actions
func (m *Manager) MonitorIdle(ctx context.Context)

// Reconcile syncs state file with actual ZFS datasets and Docker containers.
// Run on daemon startup.
//
// 1. Orphan cleanup: ZFS datasets under branches/* not in state → destroy
// 2. Stale state cleanup: branches in state whose ZFS dataset is gone → remove from state
// 3. Container reconciliation: branches marked "running" but container gone → mark "suspended"
//
func (m *Manager) Reconcile() error

// PersistState saves branch state to state.json.
// Uses atomic write: write to state.json.tmp, then rename.
// Acquires flock on /mitosis/state.lock before writing.
func (m *Manager) PersistState() error

// LoadState restores branch state from state.json on startup.
func (m *Manager) LoadState() error
```

**State file format (`/mitosis/state.json`):**

```json
{
  "version": 1,
  "branches": {
    "debug-42": {
      "name": "debug-42",
      "port": 4001,
      "snapshot": "snap-20260406-140000",
      "desired_status": "running",
      "actual_status": "running",
      "data_dir": "/mitosis/branches/debug-42",
      "zfs_dataset": "mitosis-pool/branches/debug-42",
      "container_id": "abc123def456",
      "created_at": "2026-04-06T14:05:00Z",
      "last_activity": "2026-04-06T14:10:00Z",
      "disk_usage_bytes": 1258291
    }
  }
}
```

**State management:**
- **Locking:** `flock` on `/mitosis/state.lock` before any state mutation.
- **Atomic writes:** Write to `state.json.tmp`, then `os.Rename()` → `state.json`.
- **Reconciliation on startup:** Compare state file against actual ZFS datasets and Docker containers. Fix divergence automatically.

**PortPool:**
```go
type PortPool struct {
    Start    int          // 4001
    End      int          // 4010
    Used     map[int]bool
    mu       sync.Mutex
}

func (p *PortPool) Allocate() (int, error)   // returns next free port
func (p *PortPool) Release(port int)
```

---

### 6. REST API (`internal/api/server.go`)

HTTP API backing the CLI and MCP server. Uses `go-chi/chi` router.

```go
// Routes:
//
// POST   /api/v1/branches          Create branch
//        Body: {"name": "feat-1", "from_snapshot": ""}
//        Response: {"name": "feat-1", "host": "10.0.1.50", "port": 4001,
//                   "user": "root", "status": "running",
//                   "connection_string": "mysql://root@10.0.1.50:4001",
//                   "created_at": "..."}
//
// GET    /api/v1/branches          List branches
//        Response: [{"name": "feat-1", "host": "10.0.1.50", "port": 4001, ...}]
//
// GET    /api/v1/branches/{name}   Get branch details
//        Response: {"name": "feat-1", "host": "10.0.1.50", "port": 4001,
//                   "status": "running", "disk_usage_bytes": 1048576, ...}
//
// DELETE /api/v1/branches/{name}   Delete branch
//        Response: {"deleted": true}
//
// POST   /api/v1/branches/{name}/suspend   Suspend branch
//        Response: {"name": "feat-1", "status": "suspended"}
//
// POST   /api/v1/branches/{name}/resume    Resume branch
//        Response: {"name": "feat-1", "status": "running", "host": "10.0.1.50", "port": 4001}
//
// GET    /api/v1/snapshots         List available snapshots
//        Response: [{"name": "snap-20260406-140000", "created_at": "...", "used_bytes": ...}]
//
// POST   /api/v1/sync/init          Start initial dump + replication (foreground, streaming progress)
//        Response: {"status": "complete", "snapshot": "snap-...",
//                   "binlog_file": "...", "binlog_pos": 456789}
//
// POST   /api/v1/sync/snapshot       Trigger immediate snapshot
//        Response: {"snapshot": "snap-20260406-140000", "pause_ms": 85}
//
// GET    /api/v1/sync/status         Replication + snapshot status
//        Response: {"replication": {"running": true, "seconds_behind": 0, ...},
//                   "last_snapshot": "snap-...", "next_snapshot_in_seconds": 1080,
//                   "snapshot_count": 5}
//
// POST   /api/v1/sync/repair         Attempt to fix replication errors
//        Response: {"repaired": true, "action": "skipped 1 event"}
//
// GET    /api/v1/status             System status
//        Response: {"branches_active": 3, "branches_suspended": 1,
//                   "disk_total": ..., "disk_used": ...,
//                   "replication_running": true, "seconds_behind": 0,
//                   "last_snapshot": "...", "snapshot_count": 5}
//
// Auth: Bearer token in Authorization header. Compare against config.api.token.
```

**Response format:** All branch responses include structured fields (`host`, `port`, `user`) separately. The `connection_string` is a convenience field. CLI handles formatting for human display.

---

### 7. CLI (`cmd/mitosis/main.go`)

Use `cobra` for CLI framework. Each command calls the REST API. Output formatting uses `text/tabwriter` from stdlib.

---

#### `mitosis init`

Client setup. Prompts for API URL and token. Writes `~/.mitosis/config.yaml`. Tests API connectivity.

```
$ mitosis init
API URL: http://10.0.1.50:8400
API Token: ********
✓ Connected to mitosis daemon at 10.0.1.50:8400
Config written to ~/.mitosis/config.yaml
```

---

#### `mitosis init --server`

Server/admin setup. Prompts for RDS details, ZFS config, advertise address. Writes full server config. Tests RDS connectivity.

```
$ mitosis init --server
RDS Host: mydb.abc123.us-east-1.rds.amazonaws.com
RDS Port [3306]: 3306
MySQL User: mitosis
MySQL Password: ********
MySQL Version [8.0]: 8.0
Advertise Address (IP/DNS clients use to reach this host): 10.0.1.50
✓ Connected to RDS MySQL 8.0 at mydb.abc123.us-east-1.rds.amazonaws.com
Config written to ~/.mitosis/config.yaml
```

---

#### `mitosis sync`

First run: performs initial dump + starts continuous replication. Foreground operation with streaming progress. Calls `POST /api/v1/sync/init`.

```
$ mitosis sync
Dumping from RDS... 12.4 / 28.7 GB (43%)
Dumping from RDS... 28.7 / 28.7 GB (100%)
✓ Dump complete (28.7 GB, 4 threads)

Loading into base instance... 8.1 / 28.7 GB (28%)
Loading into base instance... 28.7 / 28.7 GB (100%)
✓ Load complete

Configuring replication...
✓ Binlog replication started from mysql-bin-changelog.000123:456789

Taking first snapshot...
✓ Snapshot snap-20260406-140000 created

✓ Initial sync complete. Snapshots every 30 minutes.
  Create your first branch: mitosis branch create my-branch
```

---

#### `mitosis sync status`

Shows replication and snapshot status. Calls `GET /api/v1/sync/status`.

```
$ mitosis sync status
Replication:   running (0s behind production)
Binlog pos:    mysql-bin-changelog.000127:891234
Last snapshot: snap-20260406-170000 (12 minutes ago)
Next snapshot: in 18 minutes
Snapshots:     5 available (oldest: 2.5 hours ago)
```

---

#### `mitosis sync snapshot`

Triggers an immediate snapshot. Calls `POST /api/v1/sync/snapshot`.

```
$ mitosis sync snapshot
✓ Snapshot snap-20260406-171200 created (replication paused 85ms)
```

---

#### `mitosis branch create [name]`

Creates a new branch. If no name given, generates one: `branch-{random-4-chars}`. Calls `POST /api/v1/branches`.

```
$ mitosis branch create debug-42
✓ Branch "debug-42" created in 5.3s

  Host:  10.0.1.50
  Port:  4001
  User:  root

  mysql -h 10.0.1.50 -P 4001 -u root
  mysql://root@10.0.1.50:4001

  Delete when done:
    mitosis branch delete debug-42
```

---

#### `mitosis branch list`

Lists all branches in a table. Calls `GET /api/v1/branches`.

```
$ mitosis branch list
NAME            PORT   STATUS      CREATED           DISK DELTA
debug-42        4001   running     2 minutes ago     1.2 MB
test-migrate    4002   suspended   1 hour ago        48.5 MB
feat-auth       4003   running     5 minutes ago     256 KB
```

---

#### `mitosis branch connect <name>`

Prints connection details. With `--shell`: directly opens mysql CLI.

```
$ mitosis branch connect debug-42
  Host:  10.0.1.50
  Port:  4001
  User:  root

  mysql -h 10.0.1.50 -P 4001 -u root
  mysql://root@10.0.1.50:4001

$ mitosis branch connect debug-42 --shell
# exec mysql -h 10.0.1.50 -P 4001 -u root
Welcome to the MySQL monitor...
mysql>
```

---

#### `mitosis branch delete <name>`

Deletes a branch. Calls `DELETE /api/v1/branches/{name}`.

```
$ mitosis branch delete debug-42
✓ Branch "debug-42" deleted (freed 1.2 MB)
```

---

#### `mitosis branch suspend <name>`

Suspends a branch (stops MySQL, keeps data). Calls `POST /api/v1/branches/{name}/suspend`.

```
$ mitosis branch suspend debug-42
✓ Branch "debug-42" suspended. Resume with: mitosis branch resume debug-42
```

---

#### `mitosis branch resume <name>`

Resumes a suspended branch. Calls `POST /api/v1/branches/{name}/resume`.

```
$ mitosis branch resume debug-42
✓ Branch "debug-42" resumed

  Host:  10.0.1.50
  Port:  4001
  User:  root

  mysql -h 10.0.1.50 -P 4001 -u root
```

---

#### `mitosis status`

System overview. Calls `GET /api/v1/status`.

```
$ mitosis status
Branches:      3 running, 1 suspended (max 10)
Disk:          28.7 GB base + 49.9 MB deltas (500 GB pool)
Replication:   running (0s behind production)
Last snapshot: 12 minutes ago (next in 18 minutes)
Source:        mydb.abc123.us-east-1.rds.amazonaws.com:3306
```

---

#### `mitosis daemon`

Starts the long-running daemon process. Admin only.

```
$ mitosis daemon
[2026-04-06T14:00:00Z] INF loading state from /mitosis/state.json
[2026-04-06T14:00:00Z] INF reconciling branch state with system
[2026-04-06T14:00:00Z] INF REST API listening on 0.0.0.0:8400
[2026-04-06T14:00:00Z] INF idle monitor started (timeout: 60m)
[2026-04-06T14:00:00Z] INF snapshot scheduler started (interval: 30m)
[2026-04-06T14:00:00Z] INF replication monitor started
```

---

#### Global flags

```
--config <path>     Config file (default: ~/.mitosis/config.yaml)
--api <url>         API endpoint override
--json              Output as JSON instead of human-readable
--url               Output only the connection string (for scripting)
```

---

### 8. MCP Server (`cmd/mitosis/` — `mitosis mcp serve` subcommand)

MCP server so Claude Code and other agents can create/delete branches as tool calls. Uses `github.com/mark3labs/mcp-go` SDK. Runs as stdio JSON-RPC, launched by Claude Code.

```
Tools exposed:

1. create_branch
   Input:  {"name": "string (optional)"}
   Output: {"name": "debug-42", "host": "10.0.1.50", "port": 4001,
            "user": "root", "connection_string": "mysql://root@10.0.1.50:4001"}

2. list_branches
   Input:  {}
   Output: [{"name": "debug-42", "port": 4001, "status": "running", ...}]

3. delete_branch
   Input:  {"name": "debug-42"}
   Output: {"deleted": true}

4. get_connection_string
   Input:  {"name": "debug-42"}
   Output: {"connection_string": "mysql://root@10.0.1.50:4001"}

5. run_query
   Input:  {"branch": "debug-42", "sql": "SELECT * FROM users LIMIT 10"}
   Output: {"columns": ["id","name","email"], "rows": [[1,"Alice","a@b.com"]], "row_count": 1}
   Guardrails:
     - Query timeout: 30 seconds (configurable)
     - Result cap: 1000 rows or 1 MB, whichever comes first
     - Queries exceeding limits return a truncation notice
```

The MCP server reads `~/.mitosis/config.yaml` for the API URL and token. Each tool handler calls the REST API internally.

**Claude Code config (`~/.claude/claude_desktop_config.json`):**
```json
{
  "mcpServers": {
    "mitosis": {
      "command": "mitosis",
      "args": ["mcp", "serve"]
    }
  }
}
```

---

### 9. EC2 Host Setup Script (`scripts/setup-host.sh`)

Provisions a fresh Ubuntu 22.04 EC2 instance as a mitosis branch host.

```bash
#!/bin/bash
set -euo pipefail

# Run as root on a fresh Ubuntu 22.04 EC2 instance.
# Prerequisites:
#   - Instance type: r6g.xlarge (4 vCPU, 32 GB RAM) or larger
#   - EBS volume attached at /dev/xvdf (gp3, size based on your DB)
#   - Security group allows:
#     - Inbound 3306 from RDS (for replication)
#     - Inbound 8400 from your team's IPs (API)
#     - Inbound 4001-4010 from your team's IPs (branch MySQL)

echo "=== Installing dependencies ==="
apt-get update
apt-get install -y \
  zfsutils-linux \
  docker.io \
  mysql-client \
  mydumper \
  jq \
  curl

systemctl enable docker
systemctl start docker

echo "=== Setting up ZFS pool ==="
# IMPORTANT: Replace /dev/xvdf with your actual device
zpool create mitosis-pool /dev/xvdf
zfs set compression=lz4 mitosis-pool
zfs set atime=off mitosis-pool

zfs create mitosis-pool/base
zfs set mountpoint=/mitosis/base mitosis-pool/base

zfs create mitosis-pool/branches
zfs set mountpoint=/mitosis/branches mitosis-pool/branches

echo "=== Creating Docker network ==="
docker network create mitosis-net 2>/dev/null || true

echo "=== Building MySQL branch image ==="
docker pull mysql:8.0
docker tag mysql:8.0 mitosis/mysql:8.0

echo "=== Creating directories ==="
mkdir -p /mitosis/state
mkdir -p /mitosis/dump
mkdir -p /root/.mitosis

echo "=== Setup complete ==="
zpool status mitosis-pool
echo ""
echo "Next steps:"
echo "  1. Run: mitosis init --server"
echo "  2. Run scripts/setup-rds.sh against your RDS instance"
echo "  3. Run: mitosis daemon &"
echo "  4. Run: mitosis sync"
echo "  5. Run: mitosis branch create my-first-branch"
```

**Security warning (document in README):**
> Branch MySQL instances have no authentication. Access is controlled entirely by AWS security groups. Restrict ports 4001-4010 and 8400 to trusted IPs only. The daemon runs as root. Do not expose these ports to the public internet.

---

### 10. CLAUDE.md Template

Include this in repos where agents use mitosis:

```markdown
## Database Access — IMPORTANT

This project uses mitosis for safe database branching.

**NEVER connect directly to production.** The production DSN is in .env as DATABASE_URL.
Do not use it for any write operations or experimental queries.

**ALWAYS create a branch first:**
```
mitosis branch create <descriptive-name>
```

This returns a MySQL connection string. Use it for:
- Debugging data issues
- Testing migrations
- Running analytical queries
- Any write operations (INSERT, UPDATE, DELETE, ALTER TABLE)

**When finished, delete the branch:**
```
mitosis branch delete <name>
```

Branches auto-suspend after 60 minutes of inactivity.

**Quick reference:**
- Create branch: `mitosis branch create fix-user-counts`
- Connect: `mitosis branch connect fix-user-counts --shell`
- List branches: `mitosis branch list`
- Delete: `mitosis branch delete fix-user-counts`
```

---

## Daemon Mode

The `mitosis daemon` command starts a long-running process that:
1. Loads state from `/mitosis/state.json`
2. Reconciles branch state with actual Docker containers and ZFS datasets
3. Starts the REST API on `:8400`
4. Starts the idle monitor (checks every 60s)
5. Starts the snapshot scheduler (`time.Ticker`, every 30 minutes)
6. Monitors replication health (checks `SHOW REPLICA STATUS` every 30s, logs warnings if `Seconds_Behind_Source > 60` or if any thread stops)

**Graceful shutdown (SIGTERM/SIGINT):** Persist state and exit. Docker containers keep running independently. On restart, the reconciler picks up where it left off. To explicitly stop all branches before shutdown, run `mitosis branch suspend --all`.

The base MySQL replica container (`mitosis-base`) runs independently of the daemon — it's started with `--restart unless-stopped` during initial sync and stays running.

---

## Dependencies

```
Go modules:
  github.com/spf13/cobra            # CLI framework
  github.com/go-chi/chi/v5          # HTTP router
  github.com/go-sql-driver/mysql    # MySQL driver (health checks, run_query)
  github.com/docker/docker           # Docker SDK for Go
  github.com/mark3labs/mcp-go       # MCP server SDK
  github.com/rs/zerolog             # structured logging
  gopkg.in/yaml.v3                  # YAML config parsing

Standard library (no external dep needed):
  text/tabwriter                    # CLI table output
  time.Ticker                       # snapshot scheduling
  os.ReadFile + yaml.v3             # config loading (no Viper)

System dependencies (on EC2 host):
  zfsutils-linux                    # ZFS commands
  docker.io                        # container runtime
  mysql-client                     # mysql CLI for branch connect --shell
  mydumper                         # parallel MySQL dump/load (only sync method)
```

---

## Build & Run

```makefile
.PHONY: build install test test-integration clean

build:
	go build -o bin/mitosis ./cmd/mitosis

install:
	go install ./cmd/mitosis

test:
	go test ./...

test-integration:
	go test -tags=integration ./...

docker-image:
	docker build -t mitosis/mysql:8.0 ./docker/mysql-8.0

setup-host:
	sudo bash scripts/setup-host.sh

run-daemon:
	./bin/mitosis daemon
```

---

## Testing Strategy

Use TDD (test-driven development) for implementation. Define interfaces for external dependencies so core logic is unit-testable with mocks.

**Interfaces for mocking:**
- `zfs.Manager` — mock ZFS operations in unit tests
- `mysql.Engine` — mock Docker/MySQL operations in unit tests

**Test split:**

| Layer | Test type | Runs where |
|-------|-----------|------------|
| Config loading | Unit | Anywhere |
| Branch manager | Unit (mocked ZFS + Docker) | Anywhere |
| REST API handlers | Unit (`httptest`) | Anywhere |
| MCP server | Unit (mock HTTP server) | Anywhere |
| ZFS module | Integration (`//go:build integration`) | EC2 host with ZFS |
| MySQL module | Integration (`//go:build integration`) | EC2 host with Docker |
| Sync module | Integration (`//go:build integration`) | EC2 host with RDS access |
| End-to-end | Integration (`//go:build integration`) | Fully provisioned EC2 host |

---

## v1 Improvements (Not in v0)

- TCP proxy with wake-on-connect (auto-resume suspended branches on MySQL connection)
- Separate MySQL users for dump vs. replication (least-privilege)
- TLS on the REST API
- Daemon privilege separation (drop root for API server, use privileged helper for ZFS)
- Token rotation for API auth
- AWS Secrets Manager for credentials
- GTID-based replication (simpler failover)
- Postgres support
- Data masking / PII scrubbing
- Web UI dashboard
- GitHub Actions integration
- Terraform modules
- Multi-host / distributed architecture
- User management / multi-tenancy
- BYOK / encryption
