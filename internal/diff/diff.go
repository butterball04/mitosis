package diff

import "context"

// Result is the output of comparing a branch to its base snapshot.
type Result struct {
	Branch             string          `json:"branch"`
	BaseSnapshot       string          `json:"base_snapshot"`
	SnapshotAgeSeconds int64           `json:"snapshot_age_seconds"`
	SchemaChanges      []TableDiff     `json:"schema_changes"`
	RowDeltas          []TableRowDelta `json:"row_deltas"`
}

type TableDiff struct {
	Table   string         `json:"table"`
	Changes []SchemaChange `json:"changes"`
}

type SchemaChange struct {
	Type       string `json:"type"`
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
	SchemaDiff(ctx context.Context, branchAddr, baseAddr string) ([]TableDiff, error)
	RowDeltas(ctx context.Context, branchAddr, baseAddr string) ([]TableRowDelta, error)
}
