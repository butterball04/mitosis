package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/butterball04/mitosis/internal/branch"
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
		r.Post("/branches", createBranch(mgr))
		r.Get("/branches", listBranches(mgr))
		r.Get("/branches/{name}", getBranch(mgr))
		r.Delete("/branches/{name}", deleteBranch(mgr))
		r.Post("/branches/{name}/suspend", suspendBranch(mgr))
		r.Post("/branches/{name}/resume", resumeBranch(mgr))
		r.Post("/branches/{name}/connect", connectBranch(mgr))
		r.Get("/status", getStatus(mgr, cfg.sync))

		// Sync endpoints — only registered when a SyncHandler is provided.
		if cfg.sync != nil {
			r.Post("/sync/init", syncInit(cfg.sync))
			r.Get("/sync/status", syncStatus(cfg.sync))
			r.Post("/sync/snapshot", syncSnapshot(cfg.sync))
			r.Post("/sync/repair", syncRepair(cfg.sync))
		}

		r.Get("/snapshots", listSnapshots(mgr))
	})

	return r
}

// RouterOption configures optional behaviour on the API router.
type RouterOption func(*routerConfig)

type routerConfig struct {
	sync SyncHandler
}

// WithSyncHandler registers a SyncHandler for the sync API endpoints.
func WithSyncHandler(sh SyncHandler) RouterOption {
	return func(c *routerConfig) { c.sync = sh }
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
}

func createBranch(mgr *branch.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req createRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErrorWithHint(w, http.StatusBadRequest, "invalid_request", "invalid request body", "send a JSON object with at least a branch name")
			return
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

		writeJSON(w, http.StatusCreated, branchResponseWithCredentials(b, mgr.AdvertiseAddress()))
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
			resp[i] = branchResponse(b, mgr.AdvertiseAddress())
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
		writeJSON(w, http.StatusOK, branchResponse(b, mgr.AdvertiseAddress()))
	}
}

func deleteBranch(mgr *branch.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := chi.URLParam(r, "name")
		if err := mgr.Delete(name); err != nil {
			writeErrorWithHint(w, http.StatusNotFound, "branch_not_found", err.Error(), "list branches first with GET /api/v1/branches")
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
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
		writeJSON(w, http.StatusOK, branchResponse(b, mgr.AdvertiseAddress()))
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
		writeJSON(w, http.StatusOK, branchResponse(b, mgr.AdvertiseAddress()))
	}
}

func connectBranch(mgr *branch.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := chi.URLParam(r, "name")
		b, err := mgr.Get(name)
		if err != nil {
			writeErrorWithHint(w, http.StatusNotFound, "branch_not_found", err.Error(), "list branches first with GET /api/v1/branches")
			return
		}
		if b.DesiredStatus == "suspended" {
			writeErrorWithHint(w, http.StatusConflict, "branch_suspended", fmt.Sprintf("branch %q is suspended", name), "resume the branch first with POST /api/v1/branches/"+name+"/resume")
			return
		}
		host := mgr.AdvertiseAddress()
		if host == "" {
			host = b.Host
		}
		creds := b.Credentials
		username := creds.Username
		if username == "" {
			username = b.User
		}
		password := creds.Password
		writeJSON(w, http.StatusOK, map[string]any{
			"name":              b.Name,
			"host":              host,
			"port":              b.Port,
			"username":          username,
			"password":          password,
			"connection_string": fmt.Sprintf("mysql://%s:%s@%s:%d", username, password, host, b.Port),
		})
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

func getStatus(mgr *branch.Manager, sh SyncHandler) http.HandlerFunc {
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

		if sh != nil {
			state := sh.Status()
			resp["sync_phase"] = state.Phase
			resp["sync_error_class"] = state.ErrorClass
			resp["sync_error_detail"] = state.ErrorDetail
		} else {
			// Fallback: read sync state from the branch manager
			state := mgr.SyncState()
			resp["sync_phase"] = state.Phase
			resp["sync_error_class"] = state.ErrorClass
			resp["sync_error_detail"] = state.ErrorDetail
		}

		writeJSON(w, http.StatusOK, resp)
	}
}

// --- Response helpers ---

func branchResponse(b *branch.Branch, host string) map[string]any {
	if host == "" {
		host = b.Host
	}
	expiresAt := ""
	var ttlRemainingSeconds int64
	if !b.ExpiresAt.IsZero() {
		expiresAt = b.ExpiresAt.Format(time.RFC3339)
		ttlRemainingSeconds = int64(time.Until(b.ExpiresAt).Seconds())
	}
	return map[string]any{
		"name":                  b.Name,
		"host":                  host,
		"port":                  b.Port,
		"user":                  b.User,
		"status":                b.DesiredStatus,
		"connection_string":     fmt.Sprintf("mysql://%s@%s:%d", b.User, host, b.Port),
		"snapshot":              b.Snapshot,
		"data_dir":              b.DataDir,
		"disk_usage_bytes":      b.DiskUsage,
		"created_at":            b.CreatedAt,
		"expires_at":            expiresAt,
		"ttl_remaining_seconds": ttlRemainingSeconds,
	}
}

func branchResponseWithCredentials(b *branch.Branch, host string) map[string]any {
	resp := branchResponse(b, host)
	if host == "" {
		host = b.Host
	}
	creds := b.Credentials
	username := creds.Username
	if username == "" {
		username = b.User
	}
	password := creds.Password
	resp["username"] = username
	resp["password"] = password
	resp["connection_string"] = fmt.Sprintf("mysql://%s:%s@%s:%d", username, password, host, b.Port)
	return resp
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
