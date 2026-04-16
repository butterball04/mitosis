package diff

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/butterball04/mitosis/internal/mysqlutil"
)

const (
	listTablesSQL = `
SELECT table_schema, table_name
FROM information_schema.tables
WHERE table_schema NOT IN ('mysql', 'information_schema', 'performance_schema', 'sys')
  AND table_type = 'BASE TABLE'
ORDER BY table_schema, table_name`
	tableStatsSQL = `
SELECT table_schema, table_name, COALESCE(table_rows, 0), COALESCE(data_length + index_length, 0)
FROM information_schema.tables
WHERE table_schema NOT IN ('mysql', 'information_schema', 'performance_schema', 'sys')
  AND table_type = 'BASE TABLE'
ORDER BY table_schema, table_name`
)

type queryRunner interface {
	Query(ctx context.Context, target string, sql string) (string, error)
	Exec(ctx context.Context, target string, sql string) error
}

// MySQLEngine implements Engine using the mysql CLI.
type MySQLEngine struct {
	runner queryRunner
}

func NewMySQLEngine(runner queryRunner) *MySQLEngine {
	if runner == nil {
		runner = &mysqlutil.CLIRunner{}
	}
	return &MySQLEngine{runner: runner}
}

func (e *MySQLEngine) SchemaDiff(ctx context.Context, branchAddr, baseAddr string) ([]TableDiff, error) {
	branchTables, err := e.listTables(ctx, branchAddr)
	if err != nil {
		return nil, err
	}
	baseTables, err := e.listTables(ctx, baseAddr)
	if err != nil {
		return nil, err
	}

	tableNames := unionTableNames(branchTables, baseTables)
	result := make([]TableDiff, 0, len(tableNames))
	for _, tableName := range tableNames {
		branchParsed := parsedTable{}
		baseParsed := parsedTable{}

		if ref, ok := branchTables[tableName]; ok {
			branchCreate, err := e.showCreateTable(ctx, branchAddr, ref)
			if err != nil {
				return nil, err
			}
			branchParsed = parseCreateTable(branchCreate)
		}
		if ref, ok := baseTables[tableName]; ok {
			baseCreate, err := e.showCreateTable(ctx, baseAddr, ref)
			if err != nil {
				return nil, err
			}
			baseParsed = parseCreateTable(baseCreate)
		}

		changes := diffParsedTables(baseParsed, branchParsed)
		if len(changes) == 0 {
			continue
		}
		result = append(result, TableDiff{Table: tableName, Changes: changes})
	}

	return result, nil
}

func (e *MySQLEngine) RowDeltas(ctx context.Context, branchAddr, baseAddr string) ([]TableRowDelta, error) {
	branchStats, err := e.tableStats(ctx, branchAddr)
	if err != nil {
		return nil, err
	}
	baseStats, err := e.tableStats(ctx, baseAddr)
	if err != nil {
		return nil, err
	}

	names := unionStatNames(branchStats, baseStats)
	result := make([]TableRowDelta, 0, len(names))
	for _, name := range names {
		branchStat := branchStats[name]
		baseStat := baseStats[name]

		delta := TableRowDelta{Table: name}
		switch {
		case branchStat.Rows > baseStat.Rows:
			delta.Inserts = branchStat.Rows - baseStat.Rows
		case baseStat.Rows > branchStat.Rows:
			delta.Deletes = baseStat.Rows - branchStat.Rows
		default:
			branchChecksum, err := e.checksum(ctx, branchAddr, branchStat.Ref)
			if err != nil {
				return nil, err
			}
			baseChecksum, err := e.checksum(ctx, baseAddr, baseStat.Ref)
			if err != nil {
				return nil, err
			}
			if branchChecksum != baseChecksum {
				delta.Updates = 1
			}
		}

		if delta.Inserts == 0 && delta.Updates == 0 && delta.Deletes == 0 {
			continue
		}
		result = append(result, delta)
	}
	return result, nil
}

type tableRef struct {
	Schema string
	Table  string
}

func (r tableRef) QualifiedName() string {
	return r.Schema + "." + r.Table
}

func (e *MySQLEngine) listTables(ctx context.Context, target string) (map[string]tableRef, error) {
	out, err := e.runner.Query(ctx, target, listTablesSQL)
	if err != nil {
		return nil, fmt.Errorf("list tables: %w", err)
	}
	result := map[string]tableRef{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 2 {
			continue
		}
		ref := tableRef{Schema: strings.TrimSpace(fields[0]), Table: strings.TrimSpace(fields[1])}
		result[ref.QualifiedName()] = ref
	}
	return result, nil
}

func (e *MySQLEngine) showCreateTable(ctx context.Context, target string, ref tableRef) (string, error) {
	out, err := e.runner.Query(ctx, target, fmt.Sprintf("SHOW CREATE TABLE `%s`.`%s`", ref.Schema, ref.Table))
	if err != nil {
		return "", fmt.Errorf("show create table %s: %w", ref.QualifiedName(), err)
	}
	idx := strings.Index(out, "\t")
	if idx < 0 {
		return strings.TrimSpace(out), nil
	}
	createStmt := out[idx+1:]
	createStmt = strings.ReplaceAll(createStmt, `\n`, "\n")
	createStmt = strings.ReplaceAll(createStmt, `\t`, "\t")
	return strings.TrimSpace(createStmt), nil
}

type tableStat struct {
	Ref       tableRef
	Rows      int64
	SizeBytes int64
}

func (e *MySQLEngine) tableStats(ctx context.Context, target string) (map[string]tableStat, error) {
	out, err := e.runner.Query(ctx, target, tableStatsSQL)
	if err != nil {
		return nil, fmt.Errorf("table stats: %w", err)
	}
	result := map[string]tableStat{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 4 {
			continue
		}
		var rows int64
		var sizeBytes int64
		fmt.Sscan(fields[2], &rows)
		fmt.Sscan(fields[3], &sizeBytes)
		ref := tableRef{Schema: strings.TrimSpace(fields[0]), Table: strings.TrimSpace(fields[1])}
		result[ref.QualifiedName()] = tableStat{Ref: ref, Rows: rows, SizeBytes: sizeBytes}
	}
	return result, nil
}

func (e *MySQLEngine) checksum(ctx context.Context, target string, ref tableRef) (string, error) {
	out, err := e.runner.Query(ctx, target, fmt.Sprintf("CHECKSUM TABLE `%s`.`%s`", ref.Schema, ref.Table))
	if err != nil {
		return "", fmt.Errorf("checksum %s: %w", ref.QualifiedName(), err)
	}
	fields := strings.Fields(strings.TrimSpace(out))
	if len(fields) == 0 {
		return "", nil
	}
	return fields[len(fields)-1], nil
}

type parsedTable struct {
	Columns     map[string]string
	Indexes     map[string]string
	Constraints map[string]string
}

func parseCreateTable(createStmt string) parsedTable {
	parsed := parsedTable{
		Columns:     map[string]string{},
		Indexes:     map[string]string{},
		Constraints: map[string]string{},
	}
	for _, rawLine := range strings.Split(createStmt, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(rawLine, ","))
		switch {
		case strings.HasPrefix(line, "`"):
			parts := strings.SplitN(line, "`", 3)
			if len(parts) >= 3 {
				name := parts[1]
				definition := strings.TrimSpace(parts[2])
				parsed.Columns[name] = definition
			}
		case strings.HasPrefix(line, "PRIMARY KEY"):
			parsed.Indexes["PRIMARY"] = line
		case strings.HasPrefix(line, "UNIQUE KEY"), strings.HasPrefix(line, "KEY"), strings.HasPrefix(line, "FULLTEXT KEY"):
			name := namedObject(line)
			if name != "" {
				parsed.Indexes[name] = line
			}
		case strings.HasPrefix(line, "CONSTRAINT"):
			name := namedObject(line)
			if name != "" {
				parsed.Constraints[name] = line
			}
		}
	}
	return parsed
}

func namedObject(line string) string {
	if strings.Contains(line, "`") {
		parts := strings.Split(line, "`")
		if len(parts) >= 3 {
			return parts[1]
		}
	}
	fields := strings.Fields(line)
	if len(fields) >= 2 {
		return fields[1]
	}
	return ""
}

func diffParsedTables(base, branch parsedTable) []SchemaChange {
	changes := make([]SchemaChange, 0)
	changes = append(changes, diffNamedDefinitions(base.Columns, branch.Columns, "column")...)
	changes = append(changes, diffNamedDefinitions(base.Indexes, branch.Indexes, "index")...)
	changes = append(changes, diffNamedDefinitions(base.Constraints, branch.Constraints, "constraint")...)
	return changes
}

func diffNamedDefinitions(base, branch map[string]string, kind string) []SchemaChange {
	names := make([]string, 0, len(base)+len(branch))
	seen := map[string]bool{}
	for name := range base {
		names = append(names, name)
		seen[name] = true
	}
	for name := range branch {
		if !seen[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)

	changes := make([]SchemaChange, 0)
	for _, name := range names {
		baseDef, baseOK := base[name]
		branchDef, branchOK := branch[name]
		switch {
		case !baseOK && branchOK:
			changes = append(changes, schemaChange("add_"+kind, name, branchDef, ""))
		case baseOK && !branchOK:
			changes = append(changes, schemaChange("drop_"+kind, name, "", baseDef))
		case baseOK && branchOK && baseDef != branchDef:
			changeType := "modify_" + kind
			if kind == "index" || kind == "constraint" {
				changeType = "drop_" + kind
				changes = append(changes, schemaChange(changeType, name, "", baseDef))
				changes = append(changes, schemaChange("add_"+kind, name, branchDef, ""))
				continue
			}
			changes = append(changes, schemaChange(changeType, name, branchDef, baseDef))
		}
	}
	return changes
}

func schemaChange(changeType, name, definition, oldDef string) SchemaChange {
	change := SchemaChange{Type: changeType, Definition: definition, OldDef: oldDef}
	switch {
	case strings.Contains(changeType, "column"):
		change.Column = name
	case strings.Contains(changeType, "index"):
		change.Index = name
	case strings.Contains(changeType, "constraint"):
		change.Constraint = name
	}
	return change
}

func unionTableNames(a, b map[string]tableRef) []string {
	names := make([]string, 0, len(a)+len(b))
	seen := map[string]bool{}
	for name := range a {
		names = append(names, name)
		seen[name] = true
	}
	for name := range b {
		if !seen[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func unionStatNames(a, b map[string]tableStat) []string {
	names := make([]string, 0, len(a)+len(b))
	seen := map[string]bool{}
	for name := range a {
		names = append(names, name)
		seen[name] = true
	}
	for name := range b {
		if !seen[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}
