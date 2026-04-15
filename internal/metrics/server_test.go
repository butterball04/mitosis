package metrics

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

func TestNewServer_MetricsEndpoint(t *testing.T) {
	reg := prometheus.NewRegistry()
	Register(reg)

	// Prime a metric so output is non-empty.
	BranchCount.WithLabelValues("running").Set(5)

	srv := NewServer(":0", reg)

	// Use httptest to exercise the handler directly.
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, req)

	resp := rec.Result()
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}

	text := string(body)

	// Verify it's Prometheus text format (contains TYPE and HELP lines).
	if !strings.Contains(text, "# HELP") {
		t.Error("expected HELP lines in Prometheus output")
	}
	if !strings.Contains(text, "# TYPE") {
		t.Error("expected TYPE lines in Prometheus output")
	}

	// Check for specific metric names.
	expectedMetrics := []string{
		"mitosis_branch_count",
		"mitosis_branch_create_duration_seconds",
		"mitosis_branch_suspend_total",
		"mitosis_branch_resume_total",
		"mitosis_sync_duration_seconds",
		"mitosis_snapshot_duration_seconds",
		"mitosis_replication_running",
		"mitosis_replication_lag_seconds",
		"mitosis_zfs_pool_usage_bytes",
		"mitosis_api_request_duration_seconds",
		"mitosis_api_request_total",
	}

	for _, name := range expectedMetrics {
		if !strings.Contains(text, name) {
			t.Errorf("expected metric %q in /metrics output", name)
		}
	}
}

func TestNewServer_NonMetricsPath_404(t *testing.T) {
	reg := prometheus.NewRegistry()
	Register(reg)

	srv := NewServer(":0", reg)

	req := httptest.NewRequest(http.MethodGet, "/other", nil)
	rec := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404 for /other, got %d", rec.Code)
	}
}
