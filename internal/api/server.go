package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/butterball04/mitosis/internal/branch"
	"github.com/butterball04/mitosis/internal/diff"
	"github.com/butterball04/mitosis/internal/verify"
	"github.com/go-chi/chi/v5"
)

// SyncHandler is the interface the API server uses for sync operations.
// It is implemented by mysql.SyncManager and can be nil when sync
// endpoints are not needed (e.g., in tests that only exercise branch APIs).
type SyncHandler interface {
	Init(force bool, background bool) error
	Snapshot() error
	Repair() error
	Status() branch.SyncState
}

func NewRouter(mgr *branch.Manager, token string, opts ...RouterOption) http.Handler {
	cfg := routerConfig{}
	for _, o := range opts {
		o(&cfg)
	}

	r := chi.NewRouter()

	r.Use(authMiddleware(token))

	r.Route("/api/v1", func(r chi.Router) {
		r.Post("/branches", createBranch(mgr, cfg.proxy, cfg.sync, cfg.diff))
		r.Get("/branches", listBranches(mgr))
		r.Get("/branches/{name}", getBranch(mgr))
		r.Delete("/branches/{name}", deleteBranch(mgr))
		r.Post("/branches/{name}/suspend", suspendBranch(mgr))
		r.Post("/branches/{name}/resume", resumeBranch(mgr))
		r.Post("/branches/{name}/connect", connectBranch(mgr, cfg.proxy))
		if cfg.diff.Engine != nil {
			r.Get("/branches/{name}/diff", diffBranch(mgr, cfg.diff))
		}
		r.Get("/status", getStatus(mgr, cfg.sync, cfg.proxy, cfg.diff))

		// Sync endpoints — only registered when a SyncHandler is provided.
		if cfg.sync != nil {
			r.Post("/sync/init", syncInit(cfg.sync))
			r.Get("/sync/status", syncStatus(cfg.sync))
			r.Post("/sync/snapshot", syncSnapshot(cfg.sync))
			r.Post("/sync/repair", syncRepair(cfg.sync))
		}

		r.Get("/snapshots", listSnapshots(mgr))
		if cfg.verifyRunner != nil {
			r.Post("/verify/migration", verifyMigration(cfg.verifyRunner))
		}
	})

	return r
}

// RouterOption configures optional behaviour on the API router.
type RouterOption func(*routerConfig)

type routerConfig struct {
	sync         SyncHandler
	proxy        ProxyStatus
	diff         DiffConfig
	verifyRunner VerifyMigrationRunner
}

// WithSyncHandler registers a SyncHandler for the sync API endpoints.
func WithSyncHandler(sh SyncHandler) RouterOption {
	return func(c *routerConfig) { c.sync = sh }
}

// ProxyStatus describes the API-visible proxy configuration and current state.
type ProxyStatus struct {
	Enabled           bool
	Listen            string
	RoutingMode       string
	ActiveConnections func() int64
}

// WithProxyStatus registers proxy metadata for DSN rendering and status output.
func WithProxyStatus(proxy ProxyStatus) RouterOption {
	return func(c *routerConfig) { c.proxy = proxy }
}

// DiffConfig describes how API handlers should compute diffs.
type DiffConfig struct {
	Engine                  diff.Engine
	BaseAddr                string
	SnapshotIntervalMinutes int
}

// WithDiffConfig registers diff support for the API.
func WithDiffConfig(cfg DiffConfig) RouterOption {
	return func(c *routerConfig) { c.diff = cfg }
}

// VerifyMigrationRunner is implemented by verify.Runner.
type VerifyMigrationRunner interface {
	RunMigration(ctx context.Context, req verify.MigrationRequest) (*verify.MigrationResult, error)
}

// WithVerifyRunner registers migration verification support for the API.
func WithVerifyRunner(runner VerifyMigrationRunner) RouterOption {
	return func(c *routerConfig) { c.verifyRunner = runner }
}

func authMiddleware(token string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			auth := r.Header.Get("Authorization")
			if !strings.HasPrefix(auth, "Bearer ") || strings.TrimPrefix(auth, "Bearer ") != token {
				writeErrorWithHint(w, http.StatusUnauthorized, "unauthorized", "invalid or missing bearer token", "set a valid bearer token in the Authorization header and retry")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// --- Error helpers ---

// apiError is the structured error envelope per section 17.1 of the design doc.
type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Status  int    `json:"status"`
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeErrorWithHint(w, status, code, message, "")
}

func writeErrorWithHint(w http.ResponseWriter, status int, code, message, hint string) {
	resp := map[string]any{
		"error": apiError{Code: code, Message: message, Status: status},
	}
	if hint != "" {
		resp["hint"] = hint
	}
	writeJSON(w, status, resp)
}

// --- Branch handlers ---

type createRequest struct {
	Name         string `json:"name"`
	FromSnapshot string `json:"from_snapshot"`
	TTL          string `json:"ttl"`
	AllowStale   bool   `json:"allow_stale"`
}

func createBranch(mgr *branch.Manager, proxy ProxyStatus, syncHandler SyncHandler, diffCfg DiffConfig) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req createRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErrorWithHint(w, http.StatusBadRequest, "invalid_request", "invalid request body", "send a JSON object with at least a branch name")
			return
		}
		if syncHandler != nil {
			state := syncHandler.Status()
			if state.Phase != branch.SyncPhaseReady {
				writeErrorWithHint(w, http.StatusConflict, "connector_not_ready", fmt.Sprintf("sync phase is %q", state.Phase), "wait for initial sync to complete and retry")
				return
			}
			if state.ReplicationCheckedAt.IsZero() || !state.ReplicationRunning {
				writeErrorWithHint(w, http.StatusConflict, "replication_unhealthy", "source replication is not running", "run `mitosis admin sync repair`, then wait for replication health to recover")
				return
			}
			if state.ReplicationLagSeconds == nil {
				writeErrorWithHint(w, http.StatusConflict, "replication_unhealthy", "source replication lag is unknown", "wait for a successful replication health poll and retry")
				return
			}
			if *state.ReplicationLagSeconds > 120 {
				writeErrorWithHint(w, http.StatusConflict, "replication_unhealthy", fmt.Sprintf("source replication lag is %ds", *state.ReplicationLagSeconds), "wait for replication lag to fall below 120s and retry")
				return
			}
			if diffCfg.SnapshotIntervalMinutes > 0 && !req.AllowStale {
				snapshots, err := mgr.ListSnapshots()
				if err != nil || len(snapshots) == 0 {
					writeErrorWithHint(w, http.StatusConflict, "connector_not_ready", "no eligible snapshot is available", "take a healthy snapshot and retry")
					return
				}
				latest := snapshots[len(snapshots)-1]
				maxAge := time.Duration(diffCfg.SnapshotIntervalMinutes*2) * time.Minute
				if latest.CreatedAt.IsZero() || time.Since(latest.CreatedAt) > maxAge {
					writeErrorWithHint(w, http.StatusConflict, "snapshot_too_stale", fmt.Sprintf("latest snapshot is older than %s", maxAge), "repair snapshot scheduling or retry with allow_stale=true after reviewing the risk")
					return
				}
			}
		}

		var opts branch.CreateOptions
		if req.TTL != "" {
			ttl, err := time.ParseDuration(req.TTL)
			if err != nil {
				writeErrorWithHint(w, http.StatusBadRequest, "invalid_request", "invalid ttl duration", "use a duration like 30m, 4h, or 24h")
				return
			}
			opts.TTL = &ttl
		}

		b, err := mgr.Create(req.Name, req.FromSnapshot, opts)
		if err != nil {
			writeErrorWithHint(w, http.StatusBadRequest, "create_failed", err.Error(), hintForCreateError(err.Error(), mgr.RequiredPrefix()))
			return
		}

		writeJSON(w, http.StatusCreated, branchResponseWithCredentials(b, mgr.AdvertiseAddress(), proxy))
	}
}

func listBranches(mgr *branch.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		list, err := mgr.List()
		if err != nil {
			writeErrorWithHint(w, http.StatusInternalServerError, "list_failed", err.Error(), "inspect the daemon logs and retry the request")
			return
		}

		resp := make([]map[string]any, len(list))
		for i, b := range list {
			resp[i] = branchResponse(b, mgr.AdvertiseAddress(), ProxyStatus{})
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

func getBranch(mgr *branch.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := chi.URLParam(r, "name")
		b, err := mgr.Get(name)
		if err != nil {
			writeErrorWithHint(w, http.StatusNotFound, "branch_not_found", err.Error(), "list branches first with GET /api/v1/branches")
			return
		}
		writeJSON(w, http.StatusOK, branchResponse(b, mgr.AdvertiseAddress(), ProxyStatus{}))
	}
}

func deleteBranch(mgr *branch.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := chi.URLParam(r, "name")
		_, err := mgr.Get(name)
		existed := err == nil
		if err := mgr.Delete(name); err != nil {
			writeErrorWithHint(w, http.StatusInternalServerError, "delete_failed", err.Error(), "inspect the daemon logs and retry the request")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": existed, "name": name})
	}
}

func suspendBranch(mgr *branch.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := chi.URLParam(r, "name")
		if err := mgr.Suspend(name); err != nil {
			writeErrorWithHint(w, http.StatusNotFound, "branch_not_found", err.Error(), "list branches first with GET /api/v1/branches")
			return
		}
		b, _ := mgr.Get(name)
		writeJSON(w, http.StatusOK, branchResponse(b, mgr.AdvertiseAddress(), ProxyStatus{}))
	}
}

func resumeBranch(mgr *branch.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := chi.URLParam(r, "name")
		if err := mgr.Resume(name); err != nil {
			writeErrorWithHint(w, http.StatusNotFound, "branch_not_found", err.Error(), "list branches first with GET /api/v1/branches")
			return
		}
		b, _ := mgr.Get(name)
		writeJSON(w, http.StatusOK, branchResponse(b, mgr.AdvertiseAddress(), ProxyStatus{}))
	}
}

func connectBranch(mgr *branch.Manager, proxy ProxyStatus) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := chi.URLParam(r, "name")
		b, err := mgr.Get(name)
		if err != nil {
			writeErrorWithHint(w, http.StatusNotFound, "branch_not_found", err.Error(), "list branches first with GET /api/v1/branches")
			return
		}
		resumed := false
		if b.DesiredStatus == "suspended" {
			if err := mgr.Resume(name); err != nil {
				writeErrorWithHint(w, http.StatusInternalServerError, "resume_failed", err.Error(), "retry the request or inspect the daemon logs")
				return
			}
			if err := waitForBranchReady(r.Context(), mgr, name, 30*time.Second); err != nil {
				writeErrorWithHint(w, http.StatusGatewayTimeout, "resume_timeout", err.Error(), "retry the request once the branch is ready")
				return
			}
			resumed = true
			b, err = mgr.Get(name)
			if err != nil {
				writeErrorWithHint(w, http.StatusNotFound, "branch_not_found", err.Error(), "list branches first with GET /api/v1/branches")
				return
			}
		}

		creds := b.Credentials
		username := creds.Username
		if username == "" {
			username = b.User
		}
		password := creds.Password
		connectHost, connectPort, routedUsername := branchConnectEndpoint(b, mgr.AdvertiseAddress(), proxy, username)
		dsn := fmt.Sprintf("mysql://%s:%s@%s:%d", routedUsername, password, connectHost, connectPort)
		writeJSON(w, http.StatusOK, map[string]any{
			"name":              b.Name,
			"host":              connectHost,
			"port":              connectPort,
			"username":          routedUsername,
			"password":          password,
			"dsn":               dsn,
			"connection_string": dsn,
			"resumed":           resumed,
		})
	}
}

func diffBranch(mgr *branch.Manager, cfg DiffConfig) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := chi.URLParam(r, "name")
		b, err := mgr.Get(name)
		if err != nil {
			writeErrorWithHint(w, http.StatusNotFound, "branch_not_found", err.Error(), "list branches first with GET /api/v1/branches")
			return
		}

		branchTarget := localBranchTarget(b)
		baseTarget := cfg.BaseAddr
		if baseTarget == "" {
			baseTarget = "127.0.0.1:3307"
		}

		schemaChanges, err := cfg.Engine.SchemaDiff(r.Context(), branchTarget, baseTarget)
		if err != nil {
			writeErrorWithHint(w, http.StatusInternalServerError, "diff_failed", err.Error(), "inspect the daemon logs and retry the diff")
			return
		}

		rowDeltas := []diff.TableRowDelta{}
		if !truthyQueryParam(r, "schema_only") {
			rowDeltas, err = cfg.Engine.RowDeltas(r.Context(), branchTarget, baseTarget)
			if err != nil {
				writeErrorWithHint(w, http.StatusInternalServerError, "diff_failed", err.Error(), "inspect the daemon logs and retry the diff")
				return
			}
		}

		tablesFilter := parseTablesFilter(r.URL.Query().Get("tables"))
		if len(tablesFilter) > 0 {
			schemaChanges = filterSchemaChanges(schemaChanges, tablesFilter)
			rowDeltas = filterRowDeltas(rowDeltas, tablesFilter)
		}

		writeJSON(w, http.StatusOK, diff.Result{
			Branch:             b.Name,
			BaseSnapshot:       b.Snapshot,
			SnapshotAgeSeconds: branchSnapshotAgeSeconds(b.Snapshot, time.Now()),
			SchemaChanges:      schemaChanges,
			RowDeltas:          rowDeltas,
		})
	}
}

func verifyMigration(runner VerifyMigrationRunner) http.HandlerFunc {
	type request struct {
		SQL  string `json:"sql"`
		Tool string `json:"tool"`
		Keep bool   `json:"keep"`
		File string `json:"file,omitempty"`
		TTL  string `json:"ttl,omitempty"`
	}

	return func(w http.ResponseWriter, r *http.Request) {
		var req request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErrorWithHint(w, http.StatusBadRequest, "invalid_request", "invalid request body", "send a JSON object with sql, tool, and keep fields")
			return
		}
		if strings.TrimSpace(req.SQL) == "" {
			writeErrorWithHint(w, http.StatusBadRequest, "invalid_request", "sql is required", "provide the migration SQL in the request body")
			return
		}

		var ttl time.Duration
		if strings.TrimSpace(req.TTL) != "" {
			parsedTTL, err := time.ParseDuration(req.TTL)
			if err != nil {
				writeErrorWithHint(w, http.StatusBadRequest, "invalid_request", "invalid ttl duration", "use a duration like 5m or 30m")
				return
			}
			ttl = parsedTTL
		}

		result, err := runner.RunMigration(r.Context(), verify.MigrationRequest{
			SQL:  req.SQL,
			Tool: req.Tool,
			Keep: req.Keep,
			TTL:  ttl,
			File: req.File,
		})
		if err != nil {
			writeErrorWithHint(w, http.StatusInternalServerError, "verify_failed", err.Error(), "inspect the daemon logs and retry the verification")
			return
		}

		writeJSON(w, http.StatusOK, result)
	}
}

// --- Sync handlers ---

func syncInit(sh SyncHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Force      bool `json:"force"`
			Background bool `json:"background"`
		}
		// Body is optional; ignore decode errors for empty bodies.
		json.NewDecoder(r.Body).Decode(&req)

		if err := sh.Init(req.Force, req.Background); err != nil {
			code := "sync_failed"
			status := http.StatusBadRequest
			if strings.Contains(err.Error(), "another sync operation") {
				code = "sync_conflict"
				status = http.StatusConflict
			}
			writeErrorWithHint(w, status, code, err.Error(), hintForSyncError(code, err.Error()))
			return
		}

		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func syncStatus(sh SyncHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		state := sh.Status()
		writeJSON(w, http.StatusOK, state)
	}
}

func syncSnapshot(sh SyncHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := sh.Snapshot(); err != nil {
			code := "snapshot_failed"
			status := http.StatusBadRequest
			if strings.Contains(err.Error(), "another sync operation") {
				code = "sync_conflict"
				status = http.StatusConflict
			}
			writeErrorWithHint(w, status, code, err.Error(), hintForSyncError(code, err.Error()))
			return
		}

		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func syncRepair(sh SyncHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := sh.Repair(); err != nil {
			code := "repair_failed"
			status := http.StatusBadRequest
			if strings.Contains(err.Error(), "another sync operation") {
				code = "sync_conflict"
				status = http.StatusConflict
			}
			writeErrorWithHint(w, status, code, err.Error(), hintForSyncError(code, err.Error()))
			return
		}

		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func listSnapshots(mgr *branch.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		snaps, err := mgr.ListSnapshots()
		if err != nil {
			writeErrorWithHint(w, http.StatusInternalServerError, "snapshot_list_failed", err.Error(), "verify that the ZFS dataset exists and the daemon can access it")
			return
		}
		writeJSON(w, http.StatusOK, snaps)
	}
}

// --- Status handler ---

func getStatus(mgr *branch.Manager, sh SyncHandler, proxy ProxyStatus, diffCfg DiffConfig) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		list, _ := mgr.List()
		active := 0
		suspended := 0
		for _, b := range list {
			if b.DesiredStatus == "running" {
				active++
			} else {
				suspended++
			}
		}
		defaultTTL := ""
		if mgr.DefaultTTL() > 0 {
			defaultTTL = mgr.DefaultTTL().String()
		}
		resp := map[string]any{
			"connector_type":       "mysql",
			"branches_active":      active,
			"branches_suspended":   suspended,
			"branches_total":       len(list),
			"max_branches":         mgr.MaxBranches(),
			"idle_timeout_minutes": mgr.IdleTimeoutMinutes(),
			"default_ttl":          defaultTTL,
			"required_prefix":      mgr.RequiredPrefix(),
			"advertise_address":    mgr.AdvertiseAddress(),
			"disk_usage_bytes":     totalBranchDiskUsage(list),
		}
		if diffCfg.SnapshotIntervalMinutes > 0 {
			resp["snapshot_interval_minutes"] = diffCfg.SnapshotIntervalMinutes
		}

		if sh != nil {
			state := sh.Status()
			addSyncStatus(resp, state)
		} else {
			// Fallback: read sync state from the branch manager
			state := mgr.SyncState()
			addSyncStatus(resp, state)
			resp["last_snapshot_name"] = state.LastSnapshotName
			resp["snapshot_age_seconds"] = statusSnapshotAgeSeconds(mgr, state.LastSnapshotName, time.Now())
		}

		if sh != nil {
			state := sh.Status()
			resp["last_snapshot_name"] = state.LastSnapshotName
			resp["snapshot_age_seconds"] = statusSnapshotAgeSeconds(mgr, state.LastSnapshotName, time.Now())
		}
		if snapshots, err := mgr.ListSnapshots(); err == nil && len(snapshots) > 0 {
			latest := snapshots[len(snapshots)-1]
			if !latest.CreatedAt.IsZero() {
				resp["last_snapshot_name"] = latest.Name
				age := time.Since(latest.CreatedAt)
				if age < 0 {
					age = 0
				}
				resp["snapshot_age_seconds"] = int64(age.Seconds())
			}
		}
		if diffCfg.SnapshotIntervalMinutes > 0 {
			maxAgeSeconds := int64(diffCfg.SnapshotIntervalMinutes * 2 * 60)
			ageSeconds, _ := resp["snapshot_age_seconds"].(int64)
			resp["max_snapshot_age_seconds"] = maxAgeSeconds
			resp["snapshot_stale"] = ageSeconds > maxAgeSeconds
		}

		if proxy.Enabled {
			activeConnections := int64(0)
			if proxy.ActiveConnections != nil {
				activeConnections = proxy.ActiveConnections()
			}
			resp["proxy"] = map[string]any{
				"enabled":            true,
				"listen":             proxy.Listen,
				"routing_mode":       proxy.RoutingMode,
				"active_connections": activeConnections,
			}
		}

		writeJSON(w, http.StatusOK, resp)
	}
}

func addSyncStatus(resp map[string]any, state branch.SyncState) {
	resp["sync_phase"] = state.Phase
	resp["sync_error_class"] = state.ErrorClass
	resp["sync_error_detail"] = state.ErrorDetail
	resp["replication_running"] = state.ReplicationRunning
	resp["replication_lag_seconds"] = state.ReplicationLagSeconds
	resp["replication_checked_at"] = state.ReplicationCheckedAt
	resp["replication_error"] = state.ReplicationError
}

// --- Response helpers ---

func branchResponse(b *branch.Branch, host string, proxy ProxyStatus) map[string]any {
	if host == "" {
		host = b.Host
	}
	expiresAt := ""
	var ttlRemainingSeconds int64
	if !b.ExpiresAt.IsZero() {
		expiresAt = b.ExpiresAt.Format(time.RFC3339)
		ttlRemainingSeconds = int64(time.Until(b.ExpiresAt).Seconds())
	}
	connectHost, connectPort, routedUsername := branchConnectEndpoint(b, host, proxy, b.User)
	return map[string]any{
		"name":                  b.Name,
		"host":                  host,
		"port":                  b.Port,
		"user":                  b.User,
		"status":                b.DesiredStatus,
		"dsn":                   fmt.Sprintf("mysql://%s@%s:%d", routedUsername, connectHost, connectPort),
		"connection_string":     fmt.Sprintf("mysql://%s@%s:%d", routedUsername, connectHost, connectPort),
		"snapshot":              b.Snapshot,
		"snapshot_age_seconds":  branchSnapshotAgeSeconds(b.Snapshot, time.Now()),
		"data_dir":              b.DataDir,
		"disk_usage_bytes":      b.DiskUsage,
		"created_at":            b.CreatedAt,
		"expires_at":            expiresAt,
		"ttl_remaining_seconds": ttlRemainingSeconds,
	}
}

func branchResponseWithCredentials(b *branch.Branch, host string, proxy ProxyStatus) map[string]any {
	resp := branchResponse(b, host, proxy)
	if host == "" {
		host = b.Host
	}
	creds := b.Credentials
	username := creds.Username
	if username == "" {
		username = b.User
	}
	password := creds.Password
	connectHost, connectPort, routedUsername := branchConnectEndpoint(b, host, proxy, username)
	resp["username"] = routedUsername
	resp["password"] = password
	resp["dsn"] = fmt.Sprintf("mysql://%s:%s@%s:%d", routedUsername, password, connectHost, connectPort)
	resp["connection_string"] = fmt.Sprintf("mysql://%s:%s@%s:%d", routedUsername, password, connectHost, connectPort)
	return resp
}

func branchConnectEndpoint(b *branch.Branch, advertiseHost string, proxy ProxyStatus, username string) (host string, port int, routedUsername string) {
	if proxy.Enabled {
		host, port = proxyEndpoint(proxy, advertiseHost)
		if host != "" && port != 0 {
			return host, port, fmt.Sprintf("%s__%s", username, b.Name)
		}
	}

	if advertiseHost != "" {
		host = advertiseHost
	} else {
		host = b.Host
	}
	return host, b.Port, username
}

func localBranchTarget(b *branch.Branch) string {
	username := b.User
	if b.Credentials.Username != "" {
		username = b.Credentials.Username
	}
	return fmt.Sprintf("mysql://%s:%s@127.0.0.1:%d", username, b.Credentials.Password, b.Port)
}

func proxyEndpoint(proxy ProxyStatus, advertiseHost string) (host string, port int) {
	_, portString, err := net.SplitHostPort(proxy.Listen)
	if err != nil {
		return "", 0
	}
	if advertiseHost != "" {
		host = advertiseHost
	} else {
		listenHost, _, splitErr := net.SplitHostPort(proxy.Listen)
		if splitErr != nil {
			return "", 0
		}
		host = listenHost
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		return "", 0
	}
	parsedPort, err := net.LookupPort("tcp", portString)
	if err != nil {
		return "", 0
	}
	return host, parsedPort
}

func branchSnapshotAgeSeconds(snapshot string, now time.Time) int64 {
	parsed, ok := parseSnapshotTime(snapshot)
	if !ok {
		return 0
	}
	return int64(now.Sub(parsed).Seconds())
}

func statusSnapshotAgeSeconds(mgr *branch.Manager, snapshot string, now time.Time) int64 {
	if snapshots, err := mgr.ListSnapshots(); err == nil {
		for _, candidate := range snapshots {
			if candidate.Name == snapshot && !candidate.CreatedAt.IsZero() {
				age := now.Sub(candidate.CreatedAt)
				if age < 0 {
					return 0
				}
				return int64(age.Seconds())
			}
		}
	}
	return branchSnapshotAgeSeconds(snapshot, now)
}

func parseSnapshotTime(snapshot string) (time.Time, bool) {
	if snapshot == "" {
		return time.Time{}, false
	}
	if at := strings.LastIndex(snapshot, "@"); at >= 0 {
		snapshot = snapshot[at+1:]
	}
	if !strings.HasPrefix(snapshot, "snap-") {
		return time.Time{}, false
	}
	parsed, err := time.Parse("snap-20060102-150405", snapshot)
	if err != nil {
		return time.Time{}, false
	}
	return parsed, true
}

func waitForBranchReady(ctx context.Context, mgr *branch.Manager, name string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	backoff := 25 * time.Millisecond

	for {
		if mgr.IsBranchReady(ctx, name) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("branch %q resume timed out", name)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		if backoff < 500*time.Millisecond {
			backoff *= 2
		}
	}
}

func truthyQueryParam(r *http.Request, key string) bool {
	value := strings.ToLower(strings.TrimSpace(r.URL.Query().Get(key)))
	return value == "1" || value == "true" || value == "yes"
}

func parseTablesFilter(raw string) map[string]bool {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	filter := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		name := strings.TrimSpace(part)
		if name != "" {
			filter[name] = true
		}
	}
	return filter
}

func filterSchemaChanges(changes []diff.TableDiff, filter map[string]bool) []diff.TableDiff {
	if len(filter) == 0 {
		return changes
	}
	result := make([]diff.TableDiff, 0, len(changes))
	for _, change := range changes {
		if tableMatchesFilter(change.Table, filter) {
			result = append(result, change)
		}
	}
	return result
}

func filterRowDeltas(deltas []diff.TableRowDelta, filter map[string]bool) []diff.TableRowDelta {
	if len(filter) == 0 {
		return deltas
	}
	result := make([]diff.TableRowDelta, 0, len(deltas))
	for _, delta := range deltas {
		if tableMatchesFilter(delta.Table, filter) {
			result = append(result, delta)
		}
	}
	return result
}

func tableMatchesFilter(table string, filter map[string]bool) bool {
	if filter[table] {
		return true
	}
	if dot := strings.LastIndex(table, "."); dot >= 0 && dot+1 < len(table) {
		return filter[table[dot+1:]]
	}
	return false
}

func hintForCreateError(message, requiredPrefix string) string {
	switch {
	case strings.Contains(message, "required prefix") && requiredPrefix != "":
		return fmt.Sprintf("create the branch with the required prefix %q", requiredPrefix)
	case strings.Contains(message, "already exists"):
		return "choose a different branch name or delete the existing branch first"
	case strings.Contains(message, "max branches"):
		return "delete an old branch or raise the server's max_branches setting"
	case strings.Contains(message, "invalid branch name"):
		return "use lowercase letters, numbers, and hyphens only"
	case strings.Contains(message, "get latest snapshot"):
		return "run the initial sync first, or create the branch from a specific snapshot"
	default:
		return "inspect the request parameters and server logs, then retry"
	}
}

func hintForSyncError(code, message string) string {
	switch {
	case code == "sync_conflict":
		return "wait for the current sync operation to finish, or poll GET /api/v1/sync/status"
	case strings.Contains(message, "force"):
		return "retry with force=true if you intend to rebuild sync state from scratch"
	case strings.Contains(message, "replication"):
		return "repair replication first, or re-run the initial sync if the replica cannot recover"
	default:
		return "check the sync status endpoint for the failed phase, then retry the suggested recovery command"
	}
}

func totalBranchDiskUsage(branches []*branch.Branch) uint64 {
	var total uint64
	for _, b := range branches {
		total += b.DiskUsage
	}
	return total
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
