package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/butterball04/mitosis/internal/branch"
	"github.com/go-chi/chi/v5"
)

func NewRouter(mgr *branch.Manager, token string) http.Handler {
	r := chi.NewRouter()

	r.Use(authMiddleware(token))

	r.Route("/api/v1", func(r chi.Router) {
		r.Post("/branches", createBranch(mgr))
		r.Get("/branches", listBranches(mgr))
		r.Get("/branches/{name}", getBranch(mgr))
		r.Delete("/branches/{name}", deleteBranch(mgr))
		r.Post("/branches/{name}/suspend", suspendBranch(mgr))
		r.Post("/branches/{name}/resume", resumeBranch(mgr))
		r.Get("/status", getStatus(mgr))
	})

	return r
}

func authMiddleware(token string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			auth := r.Header.Get("Authorization")
			if !strings.HasPrefix(auth, "Bearer ") || strings.TrimPrefix(auth, "Bearer ") != token {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

type createRequest struct {
	Name         string `json:"name"`
	FromSnapshot string `json:"from_snapshot"`
}

func createBranch(mgr *branch.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req createRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
			return
		}

		b, err := mgr.Create(req.Name, req.FromSnapshot)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}

		writeJSON(w, http.StatusCreated, branchResponse(b, mgr.AdvertiseAddress()))
	}
}

func listBranches(mgr *branch.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		list, err := mgr.List()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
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
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, branchResponse(b, mgr.AdvertiseAddress()))
	}
}

func deleteBranch(mgr *branch.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := chi.URLParam(r, "name")
		if err := mgr.Delete(name); err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
	}
}

func suspendBranch(mgr *branch.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := chi.URLParam(r, "name")
		if err := mgr.Suspend(name); err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		b, _ := mgr.Get(name)
		writeJSON(w, http.StatusOK, map[string]any{"name": b.Name, "status": b.DesiredStatus})
	}
}

func resumeBranch(mgr *branch.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := chi.URLParam(r, "name")
		if err := mgr.Resume(name); err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		b, _ := mgr.Get(name)
		writeJSON(w, http.StatusOK, map[string]any{
			"name":   b.Name,
			"status": b.DesiredStatus,
			"host":   b.Host,
			"port":   b.Port,
		})
	}
}

func branchResponse(b *branch.Branch, host string) map[string]any {
	if host == "" {
		host = b.Host
	}
	return map[string]any{
		"name":              b.Name,
		"host":              host,
		"port":              b.Port,
		"user":              b.User,
		"status":            b.DesiredStatus,
		"connection_string": fmt.Sprintf("mysql://%s@%s:%d", b.User, host, b.Port),
		"snapshot":          b.Snapshot,
		"data_dir":          b.DataDir,
		"disk_usage_bytes":  b.DiskUsage,
		"created_at":        b.CreatedAt,
	}
}

func getStatus(mgr *branch.Manager) http.HandlerFunc {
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
		writeJSON(w, http.StatusOK, map[string]any{
			"branches_active":    active,
			"branches_suspended": suspended,
			"max_branches":       mgr.MaxBranches(),
			"advertise_address":  mgr.AdvertiseAddress(),
		})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
