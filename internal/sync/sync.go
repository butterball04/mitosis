package sync

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/anuragdhingra/mitosis/internal/config"
	"github.com/anuragdhingra/mitosis/internal/mysql"
	"github.com/anuragdhingra/mitosis/internal/zfs"
)

type Syncer struct {
	Source  config.SourceConfig
	ZFS    zfs.Manager
	MySQL  mysql.Engine
	DumpDir string
	Workers int
}

type ReplicationStatus struct {
	Running       bool   `json:"running"`
	SourceHost    string `json:"source_host"`
	BinlogFile    string `json:"binlog_file"`
	BinlogPos     int64  `json:"binlog_pos"`
	SecondsBehind *int   `json:"seconds_behind"`
	LastError     string `json:"last_error"`
}

type DumpConfig struct {
	Host     string
	Port     int
	User     string
	Password string
	Threads  int
	OutputDir string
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
}

// MydumperArgs constructs the command-line arguments for mydumper.
func MydumperArgs(cfg DumpConfig) []string {
	return []string{
		"-h", cfg.Host,
		"-P", strconv.Itoa(cfg.Port),
		"-u", cfg.User,
		"-p", cfg.Password,
		"-t", strconv.Itoa(cfg.Threads),
		"--triggers", "--routines", "--events",
		"--long-query-guard", "300",
		"--no-locks",
		"-o", cfg.OutputDir,
	}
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
	return fmt.Sprintf(`CHANGE REPLICATION SOURCE TO
  SOURCE_HOST = '%s',
  SOURCE_PORT = %d,
  SOURCE_USER = '%s',
  SOURCE_PASSWORD = '%s',
  SOURCE_LOG_FILE = '%s',
  SOURCE_LOG_POS = %d;`,
		cfg.Host, cfg.Port, cfg.User, cfg.Password,
		cfg.BinlogFile, cfg.BinlogPos)
}

// ParseReplicaStatus converts a SHOW REPLICA STATUS result map into ReplicationStatus.
func ParseReplicaStatus(status map[string]string) ReplicationStatus {
	rs := ReplicationStatus{
		SourceHost: status["Source_Host"],
		BinlogFile: status["Source_Log_File"],
		LastError:  status["Last_SQL_Error"],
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

// InitialSync performs the full initial sync from RDS:
// Phase 1: mydumper dump (skip if dump dir exists)
// Phase 2: Start base MySQL container
// Phase 3: myloader load
// Phase 4: Configure replication
// Phase 5: ZFS snapshot
// Phase 6: Cleanup dump
func (s *Syncer) InitialSync() error {
	dumpExists := false
	metadataPath := filepath.Join(s.DumpDir, "metadata")
	if _, err := os.Stat(metadataPath); err == nil {
		dumpExists = true
		fmt.Println("Existing dump found, skipping Phase 1 (dump)")
	}

	// Phase 1: Dump
	if !dumpExists {
		fmt.Println("Phase 1: Dumping from RDS...")
		args := MydumperArgs(DumpConfig{
			Host:      s.Source.Host,
			Port:      s.Source.Port,
			User:      s.Source.User,
			Password:  s.Source.Password,
			Threads:   s.Workers,
			OutputDir: s.DumpDir,
		})
		cmd := exec.Command("mydumper", args...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("mydumper failed: %w", err)
		}
		fmt.Println("Phase 1: Dump complete")
	}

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
	_, err = s.MySQL.StartBranch("base", "/mitosis/base", 3307)
	if err != nil {
		// If already running, that's fine
		fmt.Printf("Base container start: %v (may already be running)\n", err)
	}

	// Phase 3: Load dump
	fmt.Println("Phase 3: Loading dump into base instance...")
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
	if err := loadCmd.Run(); err != nil {
		return fmt.Errorf("myloader failed (dump preserved at %s): %w", s.DumpDir, err)
	}
	fmt.Println("Phase 3: Load complete")

	// Phase 4: Configure replication
	fmt.Println("Phase 4: Configuring replication...")
	replSQL := ChangeReplicationSourceSQL(ReplicationConfig{
		Host:       s.Source.Host,
		Port:       s.Source.Port,
		User:       s.Source.User,
		Password:   s.Source.Password,
		BinlogFile: binlogFile,
		BinlogPos:  binlogPos,
	})
	mysqlCmd := exec.Command("mysql", "-h", "127.0.0.1", "-P", "3307", "-u", "root", "-e", replSQL+"\nSTART REPLICA;")
	mysqlCmd.Stdout = os.Stdout
	mysqlCmd.Stderr = os.Stderr
	if err := mysqlCmd.Run(); err != nil {
		return fmt.Errorf("configure replication: %w", err)
	}
	fmt.Println("Phase 4: Replication started")

	// Phase 5: Take initial snapshot
	fmt.Println("Phase 5: Taking initial ZFS snapshot...")
	snapName, err := s.ZFS.CreateSnapshot("snap-init")
	if err != nil {
		return fmt.Errorf("create snapshot: %w", err)
	}
	fmt.Printf("Phase 5: Snapshot created: %s\n", snapName)

	// Phase 6: Cleanup
	fmt.Println("Phase 6: Cleaning up dump files...")
	os.RemoveAll(s.DumpDir)
	os.MkdirAll(s.DumpDir, 0755)
	fmt.Println("Sync complete!")

	return nil
}

// TakeSnapshot safely snapshots the live replica.
func (s *Syncer) TakeSnapshot() (string, error) {
	mysqlExec := func(sql string) {
		exec.Command("mysql", "-h", "127.0.0.1", "-P", "3307", "-u", "root", "-e", sql).Run()
	}

	// Stop SQL thread (IO thread keeps receiving)
	mysqlExec("STOP REPLICA SQL_THREAD;")

	// Flush tables to disk
	mysqlExec("FLUSH TABLES; FLUSH ENGINE LOGS;")

	// Take ZFS snapshot
	snapName := fmt.Sprintf("snap-%d", time.Now().Unix())
	name, err := s.ZFS.CreateSnapshot(snapName)

	// Resume SQL thread regardless of snapshot success
	mysqlExec("START REPLICA SQL_THREAD;")

	if err != nil {
		return "", fmt.Errorf("create snapshot: %w", err)
	}

	// Prune old snapshots
	s.ZFS.PruneSnapshots(5)

	return name, nil
}
