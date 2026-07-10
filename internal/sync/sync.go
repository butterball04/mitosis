// Package sync re-exports MySQL sync types from the MySQL connector.
// The actual implementation lives in internal/connectors/mysql.
// This package exists for backward compatibility with existing callers.
package sync

import (
	mysqlconn "github.com/butterball04/mitosis/internal/connectors/mysql"
)

// Type aliases for backward compatibility.
type ReplicationStatus = mysqlconn.ReplicationStatus
type DumpConfig = mysqlconn.DumpConfig
type LoadConfig = mysqlconn.LoadConfig
type ReplicationConfig = mysqlconn.ReplicationConfig
type SourceEndpoint = mysqlconn.SourceEndpoint
type SourceCredentials = mysqlconn.SourceCredentials
type MySQLSource = mysqlconn.MySQLSource
type Syncer = mysqlconn.Syncer

// Function re-exports.
var (
	MydumperArgs               = mysqlconn.MydumperArgs
	MyloaderArgs               = mysqlconn.MyloaderArgs
	ParseMydumperMetadata      = mysqlconn.ParseMydumperMetadata
	ChangeReplicationSourceSQL = mysqlconn.ChangeReplicationSourceSQL
	ParseReplicaStatus         = mysqlconn.ParseReplicaStatus
)
