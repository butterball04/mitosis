package mysql

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/butterball04/mitosis/internal/branch"
	internalmysql "github.com/butterball04/mitosis/internal/mysql"
	"github.com/butterball04/mitosis/internal/zfs"
)

type ReplicationStatus struct {
	Running       bool   `json:"running"`
	SourceHost    string `json:"source_host"`
	BinlogFile    string `json:"binlog_file"`
	BinlogPos     int64  `json:"binlog_pos"`
	SecondsBehind *int   `json:"seconds_behind"`
	LastError     string `json:"last_error"`
}

func (r ReplicationStatus) SnapshotEligibility(maxLagSeconds int) error {
	if !r.Running {
		return fmt.Errorf("replication is not running")
	}
	if r.SecondsBehind == nil {
		return fmt.Errorf("replication lag is unknown")
	}
	if *r.SecondsBehind > maxLagSeconds {
		return fmt.Errorf("replication lag is %ds, maximum is %ds", *r.SecondsBehind, maxLagSeconds)
	}
	return nil
}

// ReplicationPosition captures the exact replication coordinates for a snapshot.
type ReplicationPosition struct {
	GTIDSet    string `json:"gtid_set,omitempty"`
	BinlogFile string `json:"binlog_file"`
	BinlogPos  int64  `json:"binlog_pos"`
}

// SnapshotResult holds the result of a successful snapshot operation.
type SnapshotResult struct {
	Name     string
	Position ReplicationPosition
}

// SyncProgress captures the current sync progress for API/CLI reporting.
type SyncProgress struct {
	Phase                     branch.SyncPhase
	TablesTotal               int
	TablesCompleted           int
	BytesTotal                int64
	BytesTransferred          int64
	ThroughputBytesPerSec     float64
	EstimatedRemainingSeconds int64
	LastSnapshotName          string
}

// ParseReplicationPosition extracts replication coordinates from a SHOW REPLICA STATUS result map.
func ParseReplicationPosition(status map[string]string) ReplicationPosition {
	pos := ReplicationPosition{
		GTIDSet:    status["Executed_Gtid_Set"],
		BinlogFile: status["Relay_Source_Log_File"],
	}
	if pos.BinlogFile == "" {
		pos.BinlogFile = status["Source_Log_File"]
	}
	if p, err := strconv.ParseInt(status["Exec_Source_Log_Pos"], 10, 64); err == nil {
		pos.BinlogPos = p
	}
	return pos
}

type DumpConfig struct {
	Host      string
	Port      int
	User      string
	Password  string
	Threads   int
	OutputDir string
	TLSCAFile string
}

type LoadConfig struct {
	Host     string
	Port     int
	User     string
	Threads  int
	InputDir string
}

type ReplicationConfig struct {
	Host       string
	Port       int
	User       string
	Password   string
	BinlogFile string
	BinlogPos  int64
	TLSCAFile  string
}

// SourceEndpoint identifies the upstream MySQL server independently from the
// credentials used for each operation.
type SourceEndpoint struct {
	Host      string
	Port      int
	TLSCAFile string
}

// SourceCredentials contains one least-privilege upstream identity.
type SourceCredentials struct {
	User     string
	Password string
}

// MySQLSource keeps dump and replication identities separate by construction.
type MySQLSource struct {
	Endpoint    SourceEndpoint
	Dump        SourceCredentials
	Replication SourceCredentials
}

// Syncer orchestrates MySQL-specific sync from an RDS source.
type Syncer struct {
	Source      MySQLSource
	ZFS         zfs.Manager
	MySQL       internalmysql.Engine
	DumpDir     string
	BaseDir     string
	Workers     int
	Progress    func(SyncProgress)
	ExecBaseSQL func(string) error
}

// MydumperArgs constructs the command-line arguments for mydumper.
//
// `--ssl` is always enabled so MySQL 8 users authenticated via
// caching_sha2_password (the default in Aurora MySQL) can connect; that plugin
// refuses to transmit credentials over a plaintext connection.
func MydumperArgs(cfg DumpConfig) []string {
	args := []string{
		"-h", cfg.Host,
		"-P", strconv.Itoa(cfg.Port),
		"-u", cfg.User,
		"-t", strconv.Itoa(cfg.Threads),
		"--ssl",
	}
	if cfg.TLSCAFile != "" {
		args = append(args, "--ssl-verify-server-cert", "--ssl-ca", cfg.TLSCAFile)
	}
	return append(args,
		// Deliberately omit --routines and --events: both require privileges that
		// managed MySQL services (notably RDS/Aurora) often refuse to GRANT to a
		// non-admin user. Triggers are kept because they're table-scoped and use
		// the same SELECT privilege already granted for data dumping.
		"--triggers",
		"--long-query-guard", "300",
		"--no-locks",
		"--trx-consistency-only",
		"--regex", `^(?!(mysql|information_schema|performance_schema|sys)\.)`,
		"-o", cfg.OutputDir,
	)
}

// MyloaderArgs constructs the command-line arguments for myloader.
func MyloaderArgs(cfg LoadConfig) []string {
	return []string{
		"-h", cfg.Host,
		"-P", strconv.Itoa(cfg.Port),
		"-u", cfg.User,
		"-t", strconv.Itoa(cfg.Threads),
		"-d", cfg.InputDir,
		"--overwrite-tables",
	}
}

// ParseMydumperMetadata parses the mydumper metadata file to extract
// the binlog file and position recorded at dump time.
func ParseMydumperMetadata(content string) (string, int64, error) {
	var binlogFile string
	var binlogPos int64

	lines := strings.Split(content, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "Log:") {
			binlogFile = strings.TrimSpace(strings.TrimPrefix(trimmed, "Log:"))
		}
		if strings.HasPrefix(trimmed, "Pos:") {
			posStr := strings.TrimSpace(strings.TrimPrefix(trimmed, "Pos:"))
			var err error
			binlogPos, err = strconv.ParseInt(posStr, 10, 64)
			if err != nil {
				return "", 0, fmt.Errorf("parse binlog pos at line %d: %w", i+1, err)
			}
		}
	}

	if binlogFile == "" {
		return "", 0, fmt.Errorf("binlog file not found in metadata")
	}
	return binlogFile, binlogPos, nil
}

// ChangeReplicationSourceSQL generates the SQL to configure replication.
func ChangeReplicationSourceSQL(cfg ReplicationConfig) string {
	tlsVerification := ""
	if cfg.TLSCAFile != "" {
		tlsVerification = fmt.Sprintf(",\n  SOURCE_SSL_VERIFY_SERVER_CERT = 1,\n  SOURCE_SSL_CA = '%s'", escapeMySQLString(cfg.TLSCAFile))
	}
	return fmt.Sprintf(`CHANGE REPLICATION SOURCE TO
  SOURCE_HOST = '%s',
  SOURCE_PORT = %d,
  SOURCE_USER = '%s',
  SOURCE_PASSWORD = '%s',
  SOURCE_SSL = 1%s,
  SOURCE_LOG_FILE = '%s',
  SOURCE_LOG_POS = %d;`,
		escapeMySQLString(cfg.Host), cfg.Port, escapeMySQLString(cfg.User), escapeMySQLString(cfg.Password), tlsVerification,
		cfg.BinlogFile, cfg.BinlogPos)
}

// ParseReplicaStatus converts a SHOW REPLICA STATUS result map into ReplicationStatus.
func ParseReplicaStatus(status map[string]string) ReplicationStatus {
	lastError := status["Last_SQL_Error"]
	if lastError == "" {
		lastError = status["Last_IO_Error"]
	}
	rs := ReplicationStatus{
		SourceHost: status["Source_Host"],
		BinlogFile: status["Relay_Source_Log_File"],
		LastError:  lastError,
	}
	if rs.BinlogFile == "" {
		rs.BinlogFile = status["Source_Log_File"]
	}

	rs.Running = status["Replica_IO_Running"] == "Yes" && status["Replica_SQL_Running"] == "Yes"

	if pos, err := strconv.ParseInt(status["Exec_Source_Log_Pos"], 10, 64); err == nil {
		rs.BinlogPos = pos
	}

	if sbStr, ok := status["Seconds_Behind_Source"]; ok && sbStr != "NULL" && sbStr != "" {
		if sb, err := strconv.Atoi(sbStr); err == nil {
			rs.SecondsBehind = &sb
		}
	}

	return rs
}

// ReplicaStatus returns the live state of the base replica channel.
func (s *Syncer) ReplicaStatus() (ReplicationStatus, error) {
	cmd := exec.Command(
		"mysql",
		"-h", "127.0.0.1",
		"-P", "3307",
		"-u", "root",
		"--batch",
		"--raw",
		"-e", "SHOW REPLICA STATUS",
	)
	output, err := cmd.Output()
	if err != nil {
		return ReplicationStatus{}, fmt.Errorf("show replica status: %w", err)
	}
	rows := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(rows) < 2 {
		return ReplicationStatus{}, fmt.Errorf("show replica status returned no replication channel")
	}
	headings := strings.Split(rows[0], "\t")
	values := strings.Split(rows[1], "\t")
	status := make(map[string]string, len(headings))
	for i, heading := range headings {
		if i < len(values) {
			status[heading] = values[i]
		}
	}
	return ParseReplicaStatus(status), nil
}

// InitialSync performs the full initial sync from RDS. Force discards partial
// dump and base working data while preserving ZFS snapshots and branch clones.
func (s *Syncer) InitialSync(force bool) error {
	if force {
		if err := os.RemoveAll(s.DumpDir); err != nil {
			return fmt.Errorf("clear dump directory: %w", err)
		}
		if err := os.MkdirAll(s.DumpDir, 0755); err != nil {
			return fmt.Errorf("create dump directory: %w", err)
		}
	}
	estimate := s.sourceWorkEstimate()
	s.emitProgress(SyncProgress{
		Phase:       branch.SyncPhaseDumping,
		TablesTotal: estimate.TablesTotal,
		BytesTotal:  estimate.BytesTotal,
	})

	dumpExists := false
	metadataPath := filepath.Join(s.DumpDir, "metadata")
	if _, err := os.Stat(metadataPath); err == nil {
		dumpExists = true
		fmt.Println("Existing dump found, skipping Phase 1 (dump)")
	}

	// Phase 1: Dump
	if !dumpExists {
		fmt.Println("Phase 1: Dumping from RDS...")
		dumpDone := make(chan struct{})
		dumpMonitorDone := make(chan struct{})
		go func() {
			s.monitorDumpProgress(estimate, dumpDone)
			close(dumpMonitorDone)
		}()

		args := MydumperArgs(DumpConfig{
			Host:      s.Source.Endpoint.Host,
			Port:      s.Source.Endpoint.Port,
			User:      s.Source.Dump.User,
			Password:  s.Source.Dump.Password,
			Threads:   s.Workers,
			OutputDir: s.DumpDir,
			TLSCAFile: s.Source.Endpoint.TLSCAFile,
		})
		cmd := exec.Command("mydumper", args...)
		setMySQLPassword(cmd, s.Source.Dump.Password)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		err := cmd.Run()
		close(dumpDone)
		<-dumpMonitorDone
		if err != nil {
			return fmt.Errorf("mydumper failed: %w", err)
		}
		fmt.Println("Phase 1: Dump complete")
	}

	tablesCompleted, dumpBytes, _ := scanDumpDirectoryProgress(s.DumpDir)
	if estimate.TablesTotal == 0 {
		estimate.TablesTotal = tablesCompleted
	}
	if estimate.BytesTotal == 0 {
		estimate.BytesTotal = dumpBytes
	}
	s.emitProgress(SyncProgress{
		Phase:            branch.SyncPhaseLoading,
		TablesTotal:      estimate.TablesTotal,
		TablesCompleted:  maxInt(tablesCompleted, estimate.TablesTotal),
		BytesTotal:       estimate.BytesTotal,
		BytesTransferred: dumpBytes,
		LastSnapshotName: "",
	})

	// Parse metadata for binlog position
	metaContent, err := os.ReadFile(metadataPath)
	if err != nil {
		return fmt.Errorf("read metadata: %w", err)
	}
	binlogFile, binlogPos, err := ParseMydumperMetadata(string(metaContent))
	if err != nil {
		return fmt.Errorf("parse metadata: %w", err)
	}
	fmt.Printf("Binlog position: %s:%d\n", binlogFile, binlogPos)

	// Phase 2: Start base MySQL container
	fmt.Println("Phase 2: Starting base MySQL instance...")
	if force {
		_ = s.MySQL.StopBranch("base")
		if err := clearDirectoryContents(s.currentBaseDir()); err != nil {
			return fmt.Errorf("clear base directory: %w", err)
		}
	}
	_, err = s.MySQL.StartBranch("base", s.currentBaseDir(), 3307, "")
	if err != nil {
		return fmt.Errorf("start base mysql: %w", err)
	}

	// Phase 3: Load dump
	fmt.Println("Phase 3: Loading dump into base instance...")
	loadDone := make(chan struct{})
	loadMonitorDone := make(chan struct{})
	go func() {
		s.monitorLoadProgress(estimate, loadDone)
		close(loadMonitorDone)
	}()

	loaderArgs := MyloaderArgs(LoadConfig{
		Host:     "127.0.0.1",
		Port:     3307,
		User:     "root",
		Threads:  s.Workers,
		InputDir: s.DumpDir,
	})
	loadCmd := exec.Command("myloader", loaderArgs...)
	loadCmd.Stdout = os.Stdout
	loadCmd.Stderr = os.Stderr
	err = loadCmd.Run()
	close(loadDone)
	<-loadMonitorDone
	if err != nil {
		return fmt.Errorf("myloader failed (dump preserved at %s): %w", s.DumpDir, err)
	}
	s.emitProgress(SyncProgress{
		Phase:            branch.SyncPhaseReplicating,
		TablesTotal:      estimate.TablesTotal,
		TablesCompleted:  estimate.TablesTotal,
		BytesTotal:       estimate.BytesTotal,
		BytesTransferred: estimate.BytesTotal,
	})
	fmt.Println("Phase 3: Load complete")

	// Phase 4: Configure replication
	fmt.Println("Phase 4: Configuring replication...")
	replSQL := s.replicationSourceSQL(binlogFile, binlogPos)
	mysqlCmd := exec.Command("mysql", "-h", "127.0.0.1", "-P", "3307", "-u", "root")
	mysqlCmd.Stdin = strings.NewReader(replSQL + "\nSTART REPLICA;\n")
	mysqlCmd.Stdout = os.Stdout
	mysqlCmd.Stderr = os.Stderr
	if err := mysqlCmd.Run(); err != nil {
		return fmt.Errorf("configure replication: %w", err)
	}
	fmt.Println("Phase 4: Replication started")

	// Phase 5: Wait for replication to be healthy, then take a quiesced snapshot.
	fmt.Println("Phase 5: Waiting for replication and taking initial ZFS snapshot...")
	if err := s.waitForReplicationHealthy(5*time.Minute, 120); err != nil {
		return fmt.Errorf("wait for replica before initial snapshot: %w", err)
	}
	snapshot, err := s.TakeSnapshotV2()
	if err != nil {
		return fmt.Errorf("create snapshot: %w", err)
	}
	snapName := snapshot.Name
	s.emitProgress(SyncProgress{
		Phase:            branch.SyncPhaseReplicating,
		TablesTotal:      estimate.TablesTotal,
		TablesCompleted:  estimate.TablesTotal,
		BytesTotal:       estimate.BytesTotal,
		BytesTransferred: estimate.BytesTotal,
		LastSnapshotName: snapName,
	})
	fmt.Printf("Phase 5: Snapshot created: %s\n", snapName)

	// Phase 6: Cleanup
	fmt.Println("Phase 6: Cleaning up dump files...")
	os.RemoveAll(s.DumpDir)
	os.MkdirAll(s.DumpDir, 0755)
	fmt.Println("Sync complete!")

	return nil
}

func (s *Syncer) waitForReplicationHealthy(timeout time.Duration, maxLagSeconds int) error {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		status, err := s.ReplicaStatus()
		if err == nil {
			err = status.SnapshotEligibility(maxLagSeconds)
		}
		if err == nil {
			return nil
		}
		lastErr = err
		time.Sleep(2 * time.Second)
	}
	return fmt.Errorf("replication did not become snapshot-eligible within %s: %w", timeout, lastErr)
}

func clearDirectoryContents(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return os.MkdirAll(dir, 0755)
		}
		return err
	}
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

// TakeSnapshot safely snapshots the live replica.
func (s *Syncer) TakeSnapshot() (string, error) {
	mysqlExec := func(sql string) {
		exec.Command("mysql", "-h", "127.0.0.1", "-P", "3307", "-u", "root", "-e", sql).Run()
	}

	mysqlExec("STOP REPLICA SQL_THREAD;")
	mysqlExec("FLUSH TABLES; FLUSH ENGINE LOGS;")

	snapName := fmt.Sprintf("snap-%d", time.Now().Unix())
	name, err := s.ZFS.CreateSnapshot(snapName)

	mysqlExec("START REPLICA SQL_THREAD;")

	if err != nil {
		return "", fmt.Errorf("create snapshot: %w", err)
	}

	s.ZFS.PruneSnapshots(5)

	return name, nil
}

// TakeSnapshotV2 takes a snapshot using the UTC-formatted name from
// branch.FormatSnapshotName and returns a SnapshotResult with replication
// position. The SQL thread is always resumed, even if the ZFS snapshot fails.
func (s *Syncer) TakeSnapshotV2() (*SnapshotResult, error) {
	if err := s.StopSQLThread(); err != nil {
		return nil, fmt.Errorf("stop replica SQL thread: %w", err)
	}
	if err := s.FlushTables(); err != nil {
		_ = s.StartSQLThread()
		return nil, fmt.Errorf("flush base replica: %w", err)
	}

	snapName := branch.FormatSnapshotName(time.Now())
	name, err := s.ZFS.CreateSnapshot(snapName)

	// Always resume the SQL thread, regardless of snapshot success.
	startErr := s.StartSQLThread()

	if err != nil {
		return nil, fmt.Errorf("create snapshot: %w", err)
	}
	if startErr != nil {
		return nil, fmt.Errorf("resume replica SQL thread after snapshot %s: %w", name, startErr)
	}

	// Retention is best-effort: snapshots with live branch clones cannot be
	// destroyed. A maintenance failure must not hide a successful new snapshot.
	_ = s.ZFS.PruneSnapshots(5)

	return &SnapshotResult{
		Name:     name,
		Position: ReplicationPosition{}, // filled by caller when replica status is queried
	}, nil
}

// StopSQLThread stops the replica SQL thread.
func (s *Syncer) StopSQLThread() error {
	return s.execBaseSQL("STOP REPLICA SQL_THREAD;")
}

// StartSQLThread resumes the replica SQL thread.
func (s *Syncer) StartSQLThread() error {
	return s.execBaseSQL("START REPLICA SQL_THREAD;")
}

// FlushTables flushes tables and engine logs before snapshot.
func (s *Syncer) FlushTables() error {
	return s.execBaseSQL("FLUSH TABLES; FLUSH ENGINE LOGS;")
}

func (s *Syncer) execBaseSQL(sql string) error {
	if s.ExecBaseSQL != nil {
		return s.ExecBaseSQL(sql)
	}
	cmd := exec.Command("mysql", "-h", "127.0.0.1", "-P", "3307", "-u", "root")
	cmd.Stdin = strings.NewReader(sql + "\n")
	output, err := cmd.CombinedOutput()
	if err != nil {
		detail := strings.TrimSpace(string(output))
		if detail != "" {
			return fmt.Errorf("mysql: %w: %s", err, detail)
		}
		return fmt.Errorf("mysql: %w", err)
	}
	return nil
}

// StartReplica issues START REPLICA to reconnect replication.
func (s *Syncer) StartReplica() error {
	status, err := s.ReplicaStatus()
	if err != nil {
		return fmt.Errorf("read replica position before repair: %w", err)
	}
	cmd := exec.Command("mysql", "-h", "127.0.0.1", "-P", "3307", "-u", "root")
	cmd.Stdin = strings.NewReader(s.replicationRepairSQL(status))
	if output, err := cmd.CombinedOutput(); err != nil {
		detail := strings.TrimSpace(string(output))
		if detail != "" {
			return fmt.Errorf("start replica: %w: %s", err, detail)
		}
		return fmt.Errorf("start replica: %w", err)
	}
	return nil
}

func (s *Syncer) replicationRepairSQL(status ReplicationStatus) string {
	coordinates := ""
	if status.BinlogFile != "" && status.BinlogPos > 0 {
		coordinates = fmt.Sprintf(",\n  SOURCE_LOG_FILE = '%s',\n  SOURCE_LOG_POS = %d", status.BinlogFile, status.BinlogPos)
	}
	tlsVerification := ""
	if s.Source.Endpoint.TLSCAFile != "" {
		tlsVerification = fmt.Sprintf(",\n  SOURCE_SSL_VERIFY_SERVER_CERT = 1,\n  SOURCE_SSL_CA = '%s'", escapeMySQLString(s.Source.Endpoint.TLSCAFile))
	}
	return fmt.Sprintf(`STOP REPLICA;
CHANGE REPLICATION SOURCE TO
  SOURCE_HOST = '%s',
  SOURCE_PORT = %d,
  SOURCE_USER = '%s',
  SOURCE_PASSWORD = '%s',
  SOURCE_SSL = 1%s%s;
START REPLICA;
`,
		escapeMySQLString(s.Source.Endpoint.Host),
		s.Source.Endpoint.Port,
		escapeMySQLString(s.Source.Replication.User),
		escapeMySQLString(s.Source.Replication.Password),
		tlsVerification,
		coordinates,
	)
}

type syncWorkEstimate struct {
	TablesTotal int
	BytesTotal  int64
}

func (s *Syncer) currentBaseDir() string {
	if s.BaseDir != "" {
		return s.BaseDir
	}
	return "/mitosis/base"
}

func (s *Syncer) emitProgress(progress SyncProgress) {
	if s.Progress != nil {
		s.Progress(progress)
	}
}

func (s *Syncer) sourceWorkEstimate() syncWorkEstimate {
	out, err := s.runSourceQuery(`
SELECT
  COUNT(*),
  COALESCE(SUM(data_length + index_length), 0)
FROM information_schema.tables
WHERE table_schema NOT IN ('mysql', 'information_schema', 'performance_schema', 'sys')
`)
	if err != nil {
		return syncWorkEstimate{}
	}

	fields := strings.Fields(strings.TrimSpace(out))
	if len(fields) < 2 {
		return syncWorkEstimate{}
	}

	tablesTotal, err := strconv.Atoi(fields[0])
	if err != nil {
		return syncWorkEstimate{}
	}
	bytesTotal, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil {
		return syncWorkEstimate{TablesTotal: tablesTotal}
	}

	return syncWorkEstimate{
		TablesTotal: tablesTotal,
		BytesTotal:  bytesTotal,
	}
}

func (s *Syncer) runSourceQuery(sql string) (string, error) {
	args := []string{
		"-h", s.Source.Endpoint.Host,
		"-P", strconv.Itoa(s.Source.Endpoint.Port),
		"-u", s.Source.Dump.User,
		"--batch",
		"--skip-column-names",
	}
	if s.Source.Endpoint.TLSCAFile != "" {
		args = append(args, "--ssl-mode=VERIFY_IDENTITY", "--ssl-ca="+s.Source.Endpoint.TLSCAFile)
	}
	args = append(args, "-e", sql)
	cmd := exec.Command("mysql", args...)
	setMySQLPassword(cmd, s.Source.Dump.Password)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func setMySQLPassword(cmd *exec.Cmd, password string) {
	if password == "" {
		return
	}
	const prefix = "MYSQL_PWD="
	env := make([]string, 0, len(os.Environ())+1)
	for _, item := range os.Environ() {
		if !strings.HasPrefix(item, prefix) {
			env = append(env, item)
		}
	}
	cmd.Env = append(env, prefix+password)
}

func (s *Syncer) replicationSourceSQL(binlogFile string, binlogPos int64) string {
	return ChangeReplicationSourceSQL(ReplicationConfig{
		Host:       s.Source.Endpoint.Host,
		Port:       s.Source.Endpoint.Port,
		User:       s.Source.Replication.User,
		Password:   s.Source.Replication.Password,
		BinlogFile: binlogFile,
		BinlogPos:  binlogPos,
		TLSCAFile:  s.Source.Endpoint.TLSCAFile,
	})
}

func escapeMySQLString(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	return strings.ReplaceAll(value, `'`, `\'`)
}

func (s *Syncer) monitorDumpProgress(estimate syncWorkEstimate, done <-chan struct{}) {
	started := time.Now()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	report := func() {
		tablesCompleted, bytesTransferred, err := scanDumpDirectoryProgress(s.DumpDir)
		if err != nil {
			return
		}
		bytesTotal := maxInt64(estimate.BytesTotal, bytesTransferred)
		tablesTotal := maxInt(estimate.TablesTotal, tablesCompleted)
		throughput, eta := calculateThroughputAndETA(started, bytesTransferred, bytesTotal)
		s.emitProgress(SyncProgress{
			Phase:                     branch.SyncPhaseDumping,
			TablesTotal:               tablesTotal,
			TablesCompleted:           tablesCompleted,
			BytesTotal:                bytesTotal,
			BytesTransferred:          bytesTransferred,
			ThroughputBytesPerSec:     throughput,
			EstimatedRemainingSeconds: eta,
		})
	}

	report()
	for {
		select {
		case <-ticker.C:
			report()
		case <-done:
			report()
			return
		}
	}
}

func (s *Syncer) monitorLoadProgress(estimate syncWorkEstimate, done <-chan struct{}) {
	started := time.Now()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	baseDir := s.currentBaseDir()
	baseline, _ := directorySize(baseDir)

	report := func() {
		current, err := directorySize(baseDir)
		if err != nil {
			return
		}
		bytesTransferred := current - baseline
		if bytesTransferred < 0 {
			bytesTransferred = 0
		}
		if estimate.BytesTotal > 0 && bytesTransferred > estimate.BytesTotal {
			bytesTransferred = estimate.BytesTotal
		}
		bytesTotal := estimate.BytesTotal
		if bytesTotal == 0 {
			bytesTotal = bytesTransferred
		}
		throughput, eta := calculateThroughputAndETA(started, bytesTransferred, bytesTotal)
		s.emitProgress(SyncProgress{
			Phase:                     branch.SyncPhaseLoading,
			TablesTotal:               estimate.TablesTotal,
			TablesCompleted:           estimate.TablesTotal,
			BytesTotal:                bytesTotal,
			BytesTransferred:          bytesTransferred,
			ThroughputBytesPerSec:     throughput,
			EstimatedRemainingSeconds: eta,
		})
	}

	report()
	for {
		select {
		case <-ticker.C:
			report()
		case <-done:
			report()
			return
		}
	}
}

func scanDumpDirectoryProgress(root string) (int, int64, error) {
	tableKeys := map[string]struct{}{}
	var bytesTransferred int64

	if _, err := os.Stat(root); err != nil {
		if os.IsNotExist(err) {
			return 0, 0, nil
		}
		return 0, 0, err
	}

	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		bytesTransferred += info.Size()
		if key := dumpTableKey(info.Name()); key != "" {
			tableKeys[key] = struct{}{}
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}

	return len(tableKeys), bytesTransferred, nil
}

func dumpTableKey(name string) string {
	switch {
	case strings.HasPrefix(name, "metadata"):
		return ""
	case strings.HasSuffix(name, "-schema.sql"):
		return strings.TrimSuffix(name, "-schema.sql")
	case strings.HasSuffix(name, "-schema-view.sql"):
		return strings.TrimSuffix(name, "-schema-view.sql")
	case strings.HasSuffix(name, "-schema-post.sql"):
		return strings.TrimSuffix(name, "-schema-post.sql")
	case strings.HasSuffix(name, ".sql"):
		trimmed := strings.TrimSuffix(name, ".sql")
		lastDot := strings.LastIndex(trimmed, ".")
		if lastDot == -1 {
			return ""
		}
		suffix := trimmed[lastDot+1:]
		if isDigits(suffix) {
			return trimmed[:lastDot]
		}
	}
	return ""
}

func directorySize(root string) (int64, error) {
	if _, err := os.Stat(root); err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}

	var total int64
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		total += info.Size()
		return nil
	})
	return total, err
}

func calculateThroughputAndETA(started time.Time, bytesTransferred int64, bytesTotal int64) (float64, int64) {
	elapsed := time.Since(started).Seconds()
	if elapsed <= 0 {
		return 0, 0
	}

	throughput := float64(bytesTransferred) / elapsed
	if elapsed < 10 || throughput <= 0 || bytesTotal <= bytesTransferred {
		return throughput, 0
	}

	remaining := float64(bytesTotal-bytesTransferred) / throughput
	return throughput, int64(remaining)
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
