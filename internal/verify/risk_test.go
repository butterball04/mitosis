package verify

import "testing"

func TestClassifyRiskSafeInstantDDL(t *testing.T) {
	got := ClassifyRisk("ALTER TABLE users ADD COLUMN email_verified BOOLEAN DEFAULT false", 512, "8.0.36")
	if got.Risk != RiskSafe {
		t.Fatalf("risk = %q, want safe", got.Risk)
	}
}

func TestClassifyRiskCautionForDropColumn(t *testing.T) {
	got := ClassifyRisk("ALTER TABLE users DROP COLUMN old_flag", 512, "8.0.36")
	if got.Risk != RiskCaution {
		t.Fatalf("risk = %q, want caution", got.Risk)
	}
}

func TestClassifyRiskDangerForLargeTable(t *testing.T) {
	got := ClassifyRisk("ALTER TABLE users ADD INDEX idx_email (email)", 2<<30, "8.0.36")
	if got.Risk != RiskDanger {
		t.Fatalf("risk = %q, want danger", got.Risk)
	}
}

func TestClassifyRiskDangerForAlgorithmCopy(t *testing.T) {
	got := ClassifyRisk("ALTER TABLE users MODIFY COLUMN age BIGINT, ALGORITHM=COPY", 1024, "8.0.36")
	if got.Risk != RiskDanger {
		t.Fatalf("risk = %q, want danger", got.Risk)
	}
}

func TestClassifyAllReturnsWorstRisk(t *testing.T) {
	risks, summary := ClassifyAll([]string{
		"ALTER TABLE users ADD COLUMN email_verified BOOLEAN DEFAULT false",
		"ALTER TABLE users DROP COLUMN old_flag",
	}, map[string]int64{"users": 512}, "8.0.36")
	if len(risks) != 2 {
		t.Fatalf("len(risks) = %d, want 2", len(risks))
	}
	if summary != RiskCaution {
		t.Fatalf("summary = %q, want caution", summary)
	}
}

func TestSplitStatementsTrimsWhitespaceAndEmpties(t *testing.T) {
	got := splitStatements("ALTER TABLE users ADD COLUMN x INT; \n\n CREATE INDEX idx ON users (x); ;")
	if len(got) != 2 {
		t.Fatalf("len(statements) = %d, want 2", len(got))
	}
}
