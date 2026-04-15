package metrics

import "github.com/prometheus/client_golang/prometheus"

var (
	// BranchCount tracks the number of branches by status (running, suspended).
	BranchCount = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "mitosis_branch_count",
		Help: "Number of branches by status.",
	}, []string{"status"})

	// BranchCreateDuration tracks the duration of branch creation in seconds.
	BranchCreateDuration = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "mitosis_branch_create_duration_seconds",
		Help:    "Duration of branch creation in seconds.",
		Buckets: prometheus.DefBuckets,
	})

	// BranchSuspendTotal counts the total number of branch suspends.
	BranchSuspendTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "mitosis_branch_suspend_total",
		Help: "Total number of branch suspend operations.",
	})

	// BranchResumeTotal counts the total number of branch resumes.
	BranchResumeTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "mitosis_branch_resume_total",
		Help: "Total number of branch resume operations.",
	})

	// SyncDuration tracks the duration of sync operations in seconds.
	SyncDuration = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "mitosis_sync_duration_seconds",
		Help:    "Duration of sync operations in seconds.",
		Buckets: prometheus.DefBuckets,
	})

	// SnapshotDuration tracks the duration of snapshot operations in seconds.
	SnapshotDuration = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "mitosis_snapshot_duration_seconds",
		Help:    "Duration of snapshot operations in seconds.",
		Buckets: prometheus.DefBuckets,
	})

	// ReplicationRunning indicates whether replication is currently active (1) or not (0).
	ReplicationRunning = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "mitosis_replication_running",
		Help: "Whether replication is currently running (1=yes, 0=no).",
	})

	// ReplicationLag tracks the replication lag in seconds.
	ReplicationLag = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "mitosis_replication_lag_seconds",
		Help: "Replication lag in seconds.",
	})

	// ZFSPoolUsage tracks total ZFS pool usage in bytes.
	ZFSPoolUsage = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "mitosis_zfs_pool_usage_bytes",
		Help: "ZFS pool usage in bytes.",
	})

	// ZFSQuotaUsage tracks per-branch ZFS quota usage as a ratio (0.0 to 1.0).
	ZFSQuotaUsage = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "mitosis_zfs_quota_usage_ratio",
		Help: "Per-branch ZFS quota usage as a ratio (0.0 to 1.0).",
	}, []string{"branch"})

	// APIRequestDuration tracks API request duration in seconds, by method and path.
	APIRequestDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "mitosis_api_request_duration_seconds",
		Help:    "API request duration in seconds.",
		Buckets: prometheus.DefBuckets,
	}, []string{"method", "path"})

	// APIRequestTotal counts API requests by method, path, and status code.
	APIRequestTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "mitosis_api_request_total",
		Help: "Total API requests by method, path, and HTTP status code.",
	}, []string{"method", "path", "status"})
)

// allCollectors returns all metric collectors for registration.
func allCollectors() []prometheus.Collector {
	return []prometheus.Collector{
		BranchCount,
		BranchCreateDuration,
		BranchSuspendTotal,
		BranchResumeTotal,
		SyncDuration,
		SnapshotDuration,
		ReplicationRunning,
		ReplicationLag,
		ZFSPoolUsage,
		ZFSQuotaUsage,
		APIRequestDuration,
		APIRequestTotal,
	}
}

// Register registers all mitosis metrics with the given registry.
func Register(reg prometheus.Registerer) {
	for _, c := range allCollectors() {
		reg.MustRegister(c)
	}
}
