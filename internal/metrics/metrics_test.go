package metrics

import (
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/prometheus/common/expfmt"
)

// initVecMetrics initializes all vec metrics so they produce output when gathered.
func initVecMetrics() {
	BranchCount.WithLabelValues("running").Set(0)
	BranchCount.WithLabelValues("suspended").Set(0)
	ZFSQuotaUsage.WithLabelValues("_init").Set(0)
	APIRequestDuration.WithLabelValues("GET", "/").Observe(0)
	APIRequestTotal.WithLabelValues("GET", "/", "200").Add(0)
}

func TestRegister_NoPanic(t *testing.T) {
	// Register should not panic when called with a fresh registry.
	reg := prometheus.NewRegistry()
	Register(reg)
}

func TestRegister_AllMetricsCollectable(t *testing.T) {
	reg := prometheus.NewRegistry()
	Register(reg)

	// Vec-type metrics are lazy: they only emit time series once a label
	// combination has been used. Initialize them so Gather returns all families.
	initVecMetrics()

	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("gather failed: %v", err)
	}

	expectedFamilies := []string{
		"mitosis_branch_count",
		"mitosis_branch_create_duration_seconds",
		"mitosis_branch_suspend_total",
		"mitosis_branch_resume_total",
		"mitosis_sync_duration_seconds",
		"mitosis_snapshot_duration_seconds",
		"mitosis_replication_running",
		"mitosis_replication_lag_seconds",
		"mitosis_zfs_pool_usage_bytes",
		"mitosis_zfs_quota_usage_ratio",
		"mitosis_api_request_duration_seconds",
		"mitosis_api_request_total",
	}

	familyNames := make(map[string]bool)
	for _, mf := range mfs {
		familyNames[mf.GetName()] = true
	}

	for _, name := range expectedFamilies {
		if !familyNames[name] {
			t.Errorf("expected metric family %q not found in gathered metrics", name)
		}
	}
}

func TestBranchCount_Labels(t *testing.T) {
	BranchCount.WithLabelValues("running").Set(3)
	BranchCount.WithLabelValues("suspended").Set(2)

	val := testutil.ToFloat64(BranchCount.WithLabelValues("running"))
	if val != 3 {
		t.Errorf("expected running=3, got %f", val)
	}
	val = testutil.ToFloat64(BranchCount.WithLabelValues("suspended"))
	if val != 2 {
		t.Errorf("expected suspended=2, got %f", val)
	}
}

func TestAPIRequestMetrics_Labels(t *testing.T) {
	APIRequestTotal.WithLabelValues("GET", "/api/v1/branches", "200").Inc()

	val := testutil.ToFloat64(APIRequestTotal.WithLabelValues("GET", "/api/v1/branches", "200"))
	if val >= 1 {
		// Counter is cumulative across tests in the same process; just verify it's positive.
	} else {
		t.Errorf("expected count >= 1, got %f", val)
	}
}

func TestZFSQuotaUsage_Labels(t *testing.T) {
	ZFSQuotaUsage.WithLabelValues("my-branch").Set(0.75)

	val := testutil.ToFloat64(ZFSQuotaUsage.WithLabelValues("my-branch"))
	if val != 0.75 {
		t.Errorf("expected 0.75, got %f", val)
	}
}

func TestCounterIncrement(t *testing.T) {
	before := testutil.ToFloat64(BranchSuspendTotal)

	BranchSuspendTotal.Inc()
	BranchSuspendTotal.Inc()

	after := testutil.ToFloat64(BranchSuspendTotal)
	if after-before != 2 {
		t.Errorf("expected suspend delta=2, got %f", after-before)
	}

	beforeR := testutil.ToFloat64(BranchResumeTotal)
	BranchResumeTotal.Inc()
	afterR := testutil.ToFloat64(BranchResumeTotal)
	if afterR-beforeR != 1 {
		t.Errorf("expected resume delta=1, got %f", afterR-beforeR)
	}
}

func TestHistogramObserve(t *testing.T) {
	reg := prometheus.NewRegistry()
	Register(reg)

	BranchCreateDuration.Observe(1.5)
	SyncDuration.Observe(10.0)
	SnapshotDuration.Observe(5.0)

	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}

	found := false
	for _, mf := range mfs {
		if mf.GetName() == "mitosis_branch_create_duration_seconds" {
			found = true
			for _, m := range mf.GetMetric() {
				if m.GetHistogram().GetSampleCount() < 1 {
					t.Errorf("expected at least 1 observation, got %d", m.GetHistogram().GetSampleCount())
				}
			}
		}
	}
	if !found {
		t.Error("mitosis_branch_create_duration_seconds not found after observe")
	}
}

func TestMetricsOutput_ContainsExpectedNames(t *testing.T) {
	reg := prometheus.NewRegistry()
	Register(reg)

	// Prime all vec metrics so they appear in output.
	BranchCount.WithLabelValues("running").Set(1)
	APIRequestTotal.WithLabelValues("POST", "/api/v1/branches", "201").Inc()
	APIRequestDuration.WithLabelValues("POST", "/api/v1/branches").Observe(0.05)
	ZFSQuotaUsage.WithLabelValues("test").Set(0.5)

	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}

	var buf strings.Builder
	enc := expfmt.NewEncoder(&buf, expfmt.NewFormat(expfmt.TypeTextPlain))
	for _, mf := range mfs {
		if err := enc.Encode(mf); err != nil {
			t.Fatalf("Encode: %v", err)
		}
	}

	text := buf.String()
	expectedSubstrings := []string{
		"mitosis_branch_count",
		"mitosis_branch_create_duration_seconds",
		"mitosis_branch_suspend_total",
		"mitosis_branch_resume_total",
		"mitosis_sync_duration_seconds",
		"mitosis_snapshot_duration_seconds",
		"mitosis_replication_running",
		"mitosis_replication_lag_seconds",
		"mitosis_zfs_pool_usage_bytes",
		"mitosis_zfs_quota_usage_ratio",
		"mitosis_api_request_duration_seconds",
		"mitosis_api_request_total",
	}

	for _, sub := range expectedSubstrings {
		if !strings.Contains(text, sub) {
			t.Errorf("expected %q in metrics output, not found.\nOutput:\n%s", sub, text)
		}
	}
}
