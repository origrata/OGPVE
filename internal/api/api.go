// Package api menyediakan HTTP handler ogpve-api memakai net/http stdlib (Go ServeMux).
package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"time"

	"ogpve/internal/agent"
	"ogpve/internal/db"
)

// Version aplikasi (diisi manual; rilis nanti dari ldflags).
const Version = "0.1.0-dev"

// Server adalah state handler API.
type Server struct {
	db       *db.Store
	agent    *agent.Client
	agentURL string
	logger   *slog.Logger
	limiter  *loginLimiter
	webFS    fs.FS // filesystem hasil build Vue (internal/webui/dist); boleh nil -> root JSON
}

// NewServer membuat Server; db boleh nil hanya untuk test handler non-DB,
// webFS boleh nil (root menyajikan JSON info, bukan SPA).
func NewServer(store *db.Store, agentURL string, logger *slog.Logger, webFS fs.FS) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{
		db: store, agent: agent.NewClient(agentURL), agentURL: agentURL,
		logger: logger, limiter: newLoginLimiter(), webFS: webFS,
	}
}

// Handler merakit routing. Pola "GET /path" adalah sintaks ServeMux modern Go.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", s.handleRoot)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "component": "ogpve-api", "version": Version})
	})
	mux.HandleFunc("GET /ready", s.handleReady)
	mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", s.requireAuth(s.handleLogout))
	mux.HandleFunc("GET /api/v1/auth/me", s.requireAuth(s.handleMe))
	mux.HandleFunc("GET /api/v1/nodes/local/info", s.requireAuth(s.handleLocalNodeInfo))
	mux.HandleFunc("POST /api/v1/tasks", s.requireAuth(s.handleCreateTask))
	mux.HandleFunc("POST /api/v1/nodes/local/tasks/inventory-refresh", s.requireAuth(s.handleEnqueueInventory))
	mux.HandleFunc("GET /api/v1/tasks", s.requireAuth(s.handleListTasks))
	mux.HandleFunc("GET /api/v1/tasks/{id}", s.requireAuth(s.handleGetTask))
	mux.HandleFunc("GET /api/v1/tasks/{id}/log", s.requireAuth(s.handleTaskLog))
	mux.HandleFunc("POST /api/v1/tasks/{id}/cancel", s.requireAuth(s.handleCancelTask))
	mux.HandleFunc("GET /api/v1/tasks/{id}/stream", s.requireAuth(s.handleTaskStream))
	mux.HandleFunc("POST /api/v1/storages", s.requireAuth(s.handleCreateStorage))
	mux.HandleFunc("GET /api/v1/storages", s.requireAuth(s.handleListStorages))
	mux.HandleFunc("GET /api/v1/storages/{id}", s.requireAuth(s.handleGetStorage))
	mux.HandleFunc("DELETE /api/v1/storages/{id}", s.requireAuth(s.handleDeleteStorage))
	mux.HandleFunc("POST /api/v1/storages/{id}/upload", s.requireAuth(s.handleUploadContent))
	mux.HandleFunc("PUT /api/v1/storages/{id}/upload", s.requireAuth(s.handleUploadContent))
	mux.HandleFunc("GET /api/v1/storages/{id}/content", s.requireAuth(s.handleListContent))
	mux.HandleFunc("DELETE /api/v1/storages/{id}/content/{fileId}", s.requireAuth(s.handleDeleteContent))
	mux.HandleFunc("POST /api/v1/vms", s.requireAuth(s.handleCreateVM))
	mux.HandleFunc("GET /api/v1/vms", s.requireAuth(s.handleListVMs))
	mux.HandleFunc("GET /api/v1/vms/{vmid}", s.requireAuth(s.handleGetVM))
	mux.HandleFunc("PUT /api/v1/vms/{vmid}", s.requireAuth(s.handleUpdateVM))
	mux.HandleFunc("DELETE /api/v1/vms/{vmid}", s.requireAuth(s.handleDeleteVM))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/disks", s.requireAuth(s.handleAddDisk))
	mux.HandleFunc("DELETE /api/v1/vms/{vmid}/disks/{diskId}", s.requireAuth(s.handleDeleteDisk))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/nics", s.requireAuth(s.handleAddNIC))
	mux.HandleFunc("DELETE /api/v1/vms/{vmid}/nics/{nicId}", s.requireAuth(s.handleDeleteNIC))
	mux.HandleFunc("GET /api/v1/vms/{vmid}/qemu-args", s.requireAuth(s.handleQemuArgs))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/actions/{action}", s.requireAuth(s.handleVMAction))
	mux.HandleFunc("GET /api/v1/vms/{vmid}/console", s.requireAuth(s.handleConsoleProxy))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/snapshots", s.requireAuth(s.handleCreateSnapshot))
	mux.HandleFunc("GET /api/v1/vms/{vmid}/snapshots", s.requireAuth(s.handleListSnapshots))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/snapshots/{snapName}/rollback", s.requireAuth(s.handleRollbackSnapshot))
	mux.HandleFunc("DELETE /api/v1/vms/{vmid}/snapshots/{snapName}", s.requireAuth(s.handleDeleteSnapshot))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/clone", s.requireAuth(s.handleCloneVM))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/actions/make-template", s.requireAuth(s.handleMakeTemplate))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/actions/convert-to-vm", s.requireAuth(s.handleConvertToVM))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/backup", s.requireAuth(s.handleCreateBackup))
	mux.HandleFunc("GET /api/v1/vms/{vmid}/backups", s.requireAuth(s.handleListBackups))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/backups/{backupId}/restore", s.requireAuth(s.handleRestoreBackup))
	mux.HandleFunc("DELETE /api/v1/backups/{backupId}", s.requireAuth(s.handleDeleteBackup))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/schedules", s.requireAuth(s.handleCreateSchedule))
	mux.HandleFunc("GET /api/v1/vms/{vmid}/schedules", s.requireAuth(s.handleListSchedules))
	mux.HandleFunc("PUT /api/v1/vms/{vmid}/schedules/{scheduleId}", s.requireAuth(s.handleUpdateSchedule))
	mux.HandleFunc("DELETE /api/v1/vms/{vmid}/schedules/{scheduleId}", s.requireAuth(s.handleDeleteSchedule))
	mux.HandleFunc("GET /api/v1/vms/{vmid}/metrics", s.requireAuth(s.handleVMMetrics))
	mux.HandleFunc("GET /api/v1/vms/{vmid}/guest-info", s.requireAuth(s.handleGuestInfo))
	mux.HandleFunc("POST /api/v1/containers", s.requireAuth(s.handleCreateContainer))
	mux.HandleFunc("GET /api/v1/containers", s.requireAuth(s.handleListContainers))
	mux.HandleFunc("GET /api/v1/containers/{ctid}", s.requireAuth(s.handleGetContainer))
	mux.HandleFunc("DELETE /api/v1/containers/{ctid}", s.requireAuth(s.handleDestroyContainer))
	mux.HandleFunc("POST /api/v1/containers/{ctid}/actions/{action}", s.requireAuth(s.handleContainerAction))
	mux.HandleFunc("GET /api/v1/containers/{ctid}/console", s.requireAuth(s.handleContainerConsole))
	return s.withLogging(mux)
}

func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	// Bila frontend Vue ter-embed, sajikan SPA untuk semua rute non-API.
	if s.webFS != nil && s.serveStatic(w, r) {
		return
	}
	if r.URL.Path != "/" {
		writeError(w, http.StatusNotFound, "not_found", "rute tidak ada")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name":    "OGPVE",
		"version": Version,
		"links":   []string{"/health", "/ready", "/api/v1/nodes/local/info"},
	})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	if s.db != nil {
		if err := s.db.Ping(r.Context()); err != nil {
			writeError(w, http.StatusServiceUnavailable, "db_unavailable", "database tidak siap: "+err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ready", "component": "ogpve-api"})
}

// handleLocalNodeInfo mengambil info node dari agent lokal, mencatatnya ke DB (best-effort).
func (s *Server) handleLocalNodeInfo(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	info, err := s.agent.FetchNodeInfo(ctx)
	if err != nil {
		s.logger.Warn("ambil info agent gagal", "agent_url", s.agentURL, "error", err)
		writeError(w, http.StatusBadGateway, "agent_unavailable", "agent node lokal tidak menjawab: "+err.Error())
		return
	}

	if s.db != nil {
		raw, mErr := json.Marshal(info)
		if mErr == nil {
			if uErr := s.db.UpsertNode(ctx, info.Hostname, s.agentURL, string(raw)); uErr != nil {
				s.logger.Warn("simpan info node ke DB gagal", "hostname", info.Hostname, "error", uErr)
			}
		}
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		s.logger.Info("http", "method", r.Method, "path", r.URL.Path, "status", rec.status, "durasi_ms", time.Since(start).Milliseconds())
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// Hijack meneruskan upgrade WebSocket (RFC6455) ke koneksi asli; tanpa ini
// websocket.Accept gagal di server nyata maupun httptest.
func (r *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hj, ok := r.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("ResponseWriter tidak mendukung Hijack")
	}
	return hj.Hijack()
}

// Flush meneruskan streaming bila writer asli mendukungnya.
func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap memungkinkan http.ResponseController menemukan fitur writer asli.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError memakai format error tunggal pondasi: {"error":{"code","message"}}.
func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{"code": code, "message": message},
	})
}
