package verify

import (
	"regexp"
	"strings"
)

const (
	RiskSafe    = "safe"
	RiskCaution = "caution"
	RiskDanger  = "danger"
)

var (
	addColumnDefaultPattern = regexp.MustCompile(`(?i)alter\s+table\s+([^\s]+)\s+add\s+column\s+([^\s]+).*\bdefault\b`)
	addColumnPattern        = regexp.MustCompile(`(?i)alter\s+table\s+([^\s]+)\s+add\s+column`)
	addIndexPattern         = regexp.MustCompile(`(?i)(alter\s+table\s+([^\s]+)\s+add\s+(unique\s+)?index|create\s+(unique\s+)?index\s+[^\s]+\s+on\s+([^\s]+))`)
	dropIndexPattern        = regexp.MustCompile(`(?i)alter\s+table\s+([^\s]+)\s+drop\s+index`)
	changeColumnPattern     = regexp.MustCompile(`(?i)alter\s+table\s+([^\s]+)\s+change\s+column`)
	dropColumnPattern       = regexp.MustCompile(`(?i)alter\s+table\s+([^\s]+)\s+drop\s+column`)
	modifyColumnPattern     = regexp.MustCompile(`(?i)alter\s+table\s+([^\s]+)\s+modify\s+column`)
	algorithmCopyPattern    = regexp.MustCompile(`(?i)alter\s+table\s+([^\s]+).*\balgorithm\s*=\s*copy\b`)
)

type RiskAssessment struct {
	Statement string `json:"statement"`
	Risk      string `json:"risk"`
	Reason    string `json:"reason"`
	TableSize int64  `json:"table_size_bytes,omitempty"`
}

func ClassifyRisk(stmt string, tableSize int64, mysqlVersion string) RiskAssessment {
	normalized := strings.TrimSpace(stmt)
	assessment := RiskAssessment{
		Statement: normalized,
		Risk:      RiskSafe,
		Reason:    "no significant lock risk detected",
		TableSize: tableSize,
	}

	if algorithmCopyPattern.MatchString(normalized) {
		assessment.Risk = RiskDanger
		assessment.Reason = "explicit ALGORITHM=COPY requested"
		return applyTableSizeOverride(assessment, tableSize)
	}

	switch {
	case addColumnDefaultPattern.MatchString(normalized):
		assessment.Reason = instantDDLReason(mysqlVersion)
	case addColumnPattern.MatchString(normalized):
		if strings.Contains(strings.ToLower(normalized), "not null") && !supportsInstantDDL(mysqlVersion) {
			assessment.Risk = RiskCaution
			assessment.Reason = "non-null add column can require table copy before MySQL 8.0"
		} else {
			assessment.Reason = instantDDLReason(mysqlVersion)
		}
	case addIndexPattern.MatchString(normalized):
		assessment.Reason = "online index build (INPLACE)"
	case dropIndexPattern.MatchString(normalized):
		assessment.Reason = "metadata/index drop (INPLACE)"
	case changeColumnPattern.MatchString(normalized):
		assessment.Reason = "metadata rename / INPLACE change"
	case dropColumnPattern.MatchString(normalized):
		assessment.Risk = RiskCaution
		assessment.Reason = "drop column can trigger rebuild"
	case modifyColumnPattern.MatchString(normalized):
		assessment.Risk = RiskCaution
		assessment.Reason = "column type change can require table copy"
	default:
		assessment.Risk = RiskCaution
		assessment.Reason = "unrecognized DDL; review manually"
	}

	return applyTableSizeOverride(assessment, tableSize)
}

func ClassifyAll(stmts []string, tableSizes map[string]int64, mysqlVersion string) ([]RiskAssessment, string) {
	assessments := make([]RiskAssessment, 0, len(stmts))
	overall := RiskSafe
	for _, stmt := range stmts {
		tableName := extractTableName(stmt)
		assessment := ClassifyRisk(stmt, tableSizes[tableName], mysqlVersion)
		assessments = append(assessments, assessment)
		if riskRank(assessment.Risk) > riskRank(overall) {
			overall = assessment.Risk
		}
	}
	return assessments, overall
}

func splitStatements(sql string) []string {
	parts := strings.Split(sql, ";")
	stmts := make([]string, 0, len(parts))
	for _, part := range parts {
		stmt := strings.TrimSpace(part)
		if stmt != "" {
			stmts = append(stmts, stmt)
		}
	}
	return stmts
}

func extractTableName(stmt string) string {
	for _, pattern := range []*regexp.Regexp{
		addColumnDefaultPattern,
		addColumnPattern,
		dropIndexPattern,
		changeColumnPattern,
		dropColumnPattern,
		modifyColumnPattern,
		algorithmCopyPattern,
	} {
		matches := pattern.FindStringSubmatch(stmt)
		if len(matches) > 1 {
			return trimIdentifier(matches[1])
		}
	}
	if matches := addIndexPattern.FindStringSubmatch(stmt); len(matches) > 2 {
		for _, idx := range []int{2, 5} {
			if idx < len(matches) && matches[idx] != "" {
				return trimIdentifier(matches[idx])
			}
		}
	}
	return ""
}

func trimIdentifier(value string) string {
	return strings.Trim(value, "` ")
}

func instantDDLReason(mysqlVersion string) string {
	if supportsInstantDDL(mysqlVersion) {
		return "instant DDL on MySQL 8.0+"
	}
	return "online column add"
}

func supportsInstantDDL(mysqlVersion string) bool {
	return strings.HasPrefix(mysqlVersion, "8.")
}

func applyTableSizeOverride(assessment RiskAssessment, tableSize int64) RiskAssessment {
	if tableSize > 1<<30 {
		assessment.Risk = RiskDanger
		assessment.Reason = "table larger than 1GB; migration may be long-running"
	}
	return assessment
}

func riskRank(risk string) int {
	switch risk {
	case RiskDanger:
		return 3
	case RiskCaution:
		return 2
	default:
		return 1
	}
}
