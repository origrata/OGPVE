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
	"sync"
	"time"

	"ogpve/internal/agent"
	"ogpve/internal/authz"
	"ogpve/internal/db"
	"ogpve/internal/nodeinfo"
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
	mfaKey   []byte
	// resizeMus: mutex per-VM untuk serialisasi resize disk dalam satu proses.
	resizeMus sync.Map // int vmid -> *sync.Mutex
	// updateDiskSizeFn adalah seam injeksi kegagalan DB pada handler resize
	// (diisi NewServer dari store; test boleh menggantinya).
	updateDiskSizeFn func(ctx context.Context, vmid int, diskID int64, expectedOldGB, newGB int) (db.VMDisk, error)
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
		updateDiskSizeFn: store.UpdateDiskSize,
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
	mux.HandleFunc("POST /api/v1/auth/mfa/verify", s.handleMFAVerify)
	mux.HandleFunc("POST /api/v1/users/{id}/mfa/enroll", s.requirePrivilege(authz.PrivUserModify, s.handleMFAEnroll))
	mux.HandleFunc("POST /api/v1/users/{id}/mfa/confirm", s.requireAuth(s.handleMFAConfirm))
	mux.HandleFunc("DELETE /api/v1/users/{id}/mfa", s.requirePrivilege(authz.PrivUserModify, s.handleMFADisable))
	mux.HandleFunc("POST /api/v1/auth/logout", s.requireAuth(s.handleLogout))
	mux.HandleFunc("GET /api/v1/auth/me", s.requireAuth(s.handleMe))
	// Manajemen user (khusus administrator pada praktiknya: hanya role itu yang punya User.Modify)
	mux.HandleFunc("GET /api/v1/users", s.requirePrivilege(authz.PrivUserModify, s.handleListUsers))
	mux.HandleFunc("POST /api/v1/users", s.requirePrivilege(authz.PrivUserModify, s.handleCreateUser))
	mux.HandleFunc("PUT /api/v1/users/{id}", s.requirePrivilege(authz.PrivUserModify, s.handleUpdateUser))
	mux.HandleFunc("DELETE /api/v1/users/{id}", s.requirePrivilege(authz.PrivUserModify, s.handleDeleteUser))
	// Token API milik user: pemilik akun atau administrator (diperiksa di handler).
	mux.HandleFunc("GET /api/v1/users/{id}/tokens", s.requireAuth(s.handleListAPITokens))
	mux.HandleFunc("POST /api/v1/users/{id}/tokens", s.requireAuth(s.handleCreateAPIToken))
	mux.HandleFunc("DELETE /api/v1/users/{id}/tokens/{tokenId}", s.requireAuth(s.handleDeleteAPIToken))
	mux.HandleFunc("GET /api/v1/audit", s.requirePrivilege(authz.PrivSysAudit, s.handleListAudit))
	mux.HandleFunc("GET /api/v1/acl", s.requirePrivilege(authz.PrivUserModify, s.handleListACL))
	mux.HandleFunc("POST /api/v1/acl", s.requirePrivilege(authz.PrivUserModify, s.handleCreateACL))
	mux.HandleFunc("DELETE /api/v1/acl/{id}", s.requirePrivilege(authz.PrivUserModify, s.handleDeleteACL))
	mux.HandleFunc("GET /api/v1/groups", s.requirePrivilege(authz.PrivUserModify, s.handleListGroups))
	mux.HandleFunc("POST /api/v1/groups", s.requirePrivilege(authz.PrivUserModify, s.handleCreateGroup))
	mux.HandleFunc("DELETE /api/v1/groups/{id}", s.requirePrivilege(authz.PrivUserModify, s.handleDeleteGroup))
	mux.HandleFunc("POST /api/v1/groups/{id}/members", s.requirePrivilege(authz.PrivUserModify, s.handleAddGroupMember))
	mux.HandleFunc("DELETE /api/v1/groups/{id}/members/{userId}", s.requirePrivilege(authz.PrivUserModify, s.handleRemoveGroupMember))
	// Node & task
	mux.HandleFunc("GET /api/v1/nodes/local/info", s.requirePrivilege(authz.PrivSysAudit, s.handleLocalNodeInfo))
	// Node CRUD & manajemen node (Fase 3).
	mux.HandleFunc("GET /api/v1/nodes", s.requirePrivilege(authz.PrivSysAudit, s.handleListNodes))
	mux.HandleFunc("GET /api/v1/nodes/{hostname}", s.requirePrivilege(authz.PrivSysAudit, s.handleGetNode))
	mux.HandleFunc("GET /api/v1/networks", s.requirePrivilege(authz.PrivSysAudit, s.handleNetworks))
	mux.HandleFunc("POST /api/v1/networks/bridges", s.requirePrivilege(authz.PrivNetworkModify, s.handleCreateNetworkBridge))
	mux.HandleFunc("DELETE /api/v1/networks/bridges/{name}", s.requirePrivilege(authz.PrivNetworkModify, s.handleDeleteNetworkBridge))
	mux.HandleFunc("POST /api/v1/nodes", s.requirePrivilege(authz.PrivUserModify, s.handleCreateNode))
	mux.HandleFunc("PUT /api/v1/nodes/{hostname}", s.requirePrivilege(authz.PrivUserModify, s.handleUpdateNode))
	mux.HandleFunc("DELETE /api/v1/nodes/{hostname}", s.requirePrivilege(authz.PrivUserModify, s.handleDeleteNode))
	mux.HandleFunc("POST /api/v1/nodes/{hostname}/refresh", s.requirePrivilege(authz.PrivSysAudit, s.handleRefreshNode))
	mux.HandleFunc("POST /api/v1/nodes/{hostname}/tasks/inventory-refresh", s.requirePrivilege(authz.PrivVMPowerMgmt, s.handleNodeInventoryRefresh))
	mux.HandleFunc("POST /api/v1/tasks", s.requireAuth(s.handleCreateTask)) // privilege per tipe di handler
	mux.HandleFunc("POST /api/v1/nodes/local/tasks/inventory-refresh", s.requirePrivilege(authz.PrivVMPowerMgmt, s.handleEnqueueInventory))
	mux.HandleFunc("GET /api/v1/tasks", s.requirePrivilege(authz.PrivSysAudit, s.handleListTasks))
	mux.HandleFunc("GET /api/v1/tasks/{id}", s.requirePrivilege(authz.PrivSysAudit, s.handleGetTask))
	mux.HandleFunc("GET /api/v1/tasks/{id}/log", s.requirePrivilege(authz.PrivSysAudit, s.handleTaskLog))
	mux.HandleFunc("POST /api/v1/tasks/{id}/cancel", s.requirePrivilege(authz.PrivVMPowerMgmt, s.handleCancelTask))
	mux.HandleFunc("GET /api/v1/tasks/{id}/stream", s.requirePrivilege(authz.PrivSysAudit, s.handleTaskStream))
	// Storage
	mux.HandleFunc("POST /api/v1/storages", s.requirePrivilege(authz.PrivDatastoreAllocate, s.handleCreateStorage))
	mux.HandleFunc("GET /api/v1/storages", s.requirePrivilege(authz.PrivDatastoreAudit, s.handleListStorages))
	mux.HandleFunc("GET /api/v1/storages/{id}", s.requirePrivilege(authz.PrivDatastoreAudit, s.handleGetStorage))
	mux.HandleFunc("DELETE /api/v1/storages/{id}", s.requirePrivilege(authz.PrivDatastoreAllocate, s.handleDeleteStorage))
	mux.HandleFunc("POST /api/v1/storages/{id}/upload", s.requirePrivilege(authz.PrivDatastoreAllocate, s.handleUploadContent))
	mux.HandleFunc("POST /api/v1/storages/{id}/import-url", s.requirePrivilege(authz.PrivDatastoreAllocate, s.handleImportURL))
	mux.HandleFunc("PUT /api/v1/storages/{id}/upload", s.requirePrivilege(authz.PrivDatastoreAllocate, s.handleUploadContent))
	mux.HandleFunc("GET /api/v1/storages/{id}/content", s.requirePrivilege(authz.PrivDatastoreAudit, s.handleListContent))
	mux.HandleFunc("DELETE /api/v1/storages/{id}/content/{fileId}", s.requirePrivilege(authz.PrivDatastoreAllocate, s.handleDeleteContent))
	// VM
	mux.HandleFunc("POST /api/v1/vms", s.requirePrivilege(authz.PrivVMAllocate, s.handleCreateVM))
	mux.HandleFunc("GET /api/v1/vms", s.requirePrivilege(authz.PrivVMAudit, s.handleListVMs))
	mux.HandleFunc("GET /api/v1/vms/{vmid}", s.requirePrivilege(authz.PrivVMAudit, s.handleGetVM))
	mux.HandleFunc("PUT /api/v1/vms/{vmid}", s.requirePrivilege(authz.PrivVMConfigOptions, s.handleUpdateVM))
	mux.HandleFunc("DELETE /api/v1/vms/{vmid}", s.requirePrivilege(authz.PrivVMDelete, s.handleDeleteVM))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/disks", s.requirePrivilege(authz.PrivVMConfigDisk, s.handleAddDisk))
	mux.HandleFunc("PUT /api/v1/vms/{vmid}/disks/{diskId}", s.requirePrivilege(authz.PrivVMConfigDiskResize, s.handleResizeDisk))
	mux.HandleFunc("DELETE /api/v1/vms/{vmid}/disks/{diskId}", s.requirePrivilege(authz.PrivVMConfigDisk, s.handleDeleteDisk))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/nics", s.requirePrivilege(authz.PrivVMConfigNetwork, s.handleAddNIC))
	mux.HandleFunc("DELETE /api/v1/vms/{vmid}/nics/{nicId}", s.requirePrivilege(authz.PrivVMConfigNetwork, s.handleDeleteNIC))
	mux.HandleFunc("GET /api/v1/vms/{vmid}/qemu-args", s.requirePrivilege(authz.PrivVMAudit, s.handleQemuArgs))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/actions/{action}", s.requirePrivilege(authz.PrivVMPowerMgmt, s.handleVMAction))
	mux.HandleFunc("GET /api/v1/vms/{vmid}/console", s.requirePrivilege(authz.PrivVMConsole, s.handleConsoleProxy))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/snapshots", s.requirePrivilege(authz.PrivVMSnapshot, s.handleCreateSnapshot))
	mux.HandleFunc("GET /api/v1/vms/{vmid}/snapshots", s.requirePrivilege(authz.PrivVMAudit, s.handleListSnapshots))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/snapshots/{snapName}/rollback", s.requirePrivilege(authz.PrivVMSnapshotRollback, s.handleRollbackSnapshot))
	mux.HandleFunc("DELETE /api/v1/vms/{vmid}/snapshots/{snapName}", s.requirePrivilege(authz.PrivVMSnapshot, s.handleDeleteSnapshot))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/clone", s.requirePrivilege(authz.PrivVMClone, s.handleCloneVM))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/actions/make-template", s.requirePrivilege(authz.PrivVMConfigOptions, s.handleMakeTemplate))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/actions/convert-to-vm", s.requirePrivilege(authz.PrivVMConfigOptions, s.handleConvertToVM))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/backup", s.requirePrivilege(authz.PrivVMBackup, s.handleCreateBackup))
	mux.HandleFunc("GET /api/v1/vms/{vmid}/backups", s.requirePrivilege(authz.PrivVMAudit, s.handleListBackups))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/backups/{backupId}/restore", s.requirePrivilege(authz.PrivVMBackup, s.handleRestoreBackup))
	mux.HandleFunc("DELETE /api/v1/backups/{backupId}", s.requirePrivilege(authz.PrivVMBackup, s.handleDeleteBackup))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/schedules", s.requirePrivilege(authz.PrivVMBackup, s.handleCreateSchedule))
	mux.HandleFunc("GET /api/v1/vms/{vmid}/schedules", s.requirePrivilege(authz.PrivVMAudit, s.handleListSchedules))
	mux.HandleFunc("PUT /api/v1/vms/{vmid}/schedules/{scheduleId}", s.requirePrivilege(authz.PrivVMBackup, s.handleUpdateSchedule))
	mux.HandleFunc("DELETE /api/v1/vms/{vmid}/schedules/{scheduleId}", s.requirePrivilege(authz.PrivVMBackup, s.handleDeleteSchedule))
	mux.HandleFunc("GET /api/v1/vms/{vmid}/metrics", s.requirePrivilege(authz.PrivVMAudit, s.handleVMMetrics))
	mux.HandleFunc("GET /api/v1/vms/{vmid}/guest-info", s.requirePrivilege(authz.PrivVMAudit, s.handleGuestInfo))
	mux.HandleFunc("GET /api/v1/vms/{vmid}/firewall/rules", s.requirePrivilege(authz.PrivVMAudit, s.handleListFirewallRules))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/firewall/rules", s.requirePrivilege(authz.PrivVMConfigNetwork, s.handleCreateFirewallRule))
	mux.HandleFunc("PUT /api/v1/vms/{vmid}/firewall/rules/{ruleId}", s.requirePrivilege(authz.PrivVMConfigNetwork, s.handleUpdateFirewallRule))
	mux.HandleFunc("DELETE /api/v1/vms/{vmid}/firewall/rules/{ruleId}", s.requirePrivilege(authz.PrivVMConfigNetwork, s.handleDeleteFirewallRule))
	mux.HandleFunc("POST /api/v1/vms/{vmid}/firewall", s.requirePrivilege(authz.PrivVMConfigNetwork, s.handleSetFirewall))
	// Container (privilege VM yang sama, per ADR-0001)
	mux.HandleFunc("POST /api/v1/containers", s.requirePrivilege(authz.PrivVMAllocate, s.handleCreateContainer))
	mux.HandleFunc("GET /api/v1/containers", s.requirePrivilege(authz.PrivVMAudit, s.handleListContainers))
	mux.HandleFunc("GET /api/v1/containers/{ctid}", s.requirePrivilege(authz.PrivVMAudit, s.handleGetContainer))
	mux.HandleFunc("GET /api/v1/containers/{ctid}/logs", s.requirePrivilege(authz.PrivVMAudit, s.handleContainerLogs))
	mux.HandleFunc("DELETE /api/v1/containers/{ctid}", s.requirePrivilege(authz.PrivVMDelete, s.handleDestroyContainer))
	mux.HandleFunc("POST /api/v1/containers/{ctid}/actions/{action}", s.requirePrivilege(authz.PrivVMPowerMgmt, s.handleContainerAction))
	mux.HandleFunc("GET /api/v1/containers/{ctid}/console", s.requirePrivilege(authz.PrivVMConsole, s.handleContainerConsole))
	mux.HandleFunc("POST /api/v1/containers/{ctid}/snapshots", s.requirePrivilege(authz.PrivVMSnapshot, s.handleCreateCTSnapshot))
	mux.HandleFunc("GET /api/v1/containers/{ctid}/snapshots", s.requirePrivilege(authz.PrivVMAudit, s.handleListCTSnapshots))
	mux.HandleFunc("POST /api/v1/containers/{ctid}/snapshots/{snapName}/rollback", s.requirePrivilege(authz.PrivVMSnapshotRollback, s.handleRollbackCTSnapshot))
	mux.HandleFunc("DELETE /api/v1/containers/{ctid}/snapshots/{snapName}", s.requirePrivilege(authz.PrivVMSnapshot, s.handleDeleteCTSnapshot))
	mux.HandleFunc("POST /api/v1/containers/{ctid}/clone", s.requirePrivilege(authz.PrivVMClone, s.handleCloneContainer))
	// Notifikasi webhook
	mux.HandleFunc("GET /api/v1/notifications/hooks", s.requirePrivilege(authz.PrivSysAudit, s.handleListHooks))
	mux.HandleFunc("POST /api/v1/notifications/hooks", s.requirePrivilege(authz.PrivVMPowerMgmt, s.handleCreateHook))
	mux.HandleFunc("PUT /api/v1/notifications/hooks/{hookId}", s.requirePrivilege(authz.PrivVMPowerMgmt, s.handleUpdateHook))
	mux.HandleFunc("DELETE /api/v1/notifications/hooks/{hookId}", s.requirePrivilege(authz.PrivVMPowerMgmt, s.handleDeleteHook))
	mux.HandleFunc("GET /api/v1/notifications/deliveries", s.requirePrivilege(authz.PrivSysAudit, s.handleListDeliveries))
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

// handleNetworks adalah kebenaran jaringan host READ-ONLY: proxy agent /v1/networks
// + merge pemakaian bridge oleh VM dari DB (best-effort — spec networks-page: error DB
// bukan 500, halaman tetap berguna dengan list VM kosong).
func (s *Server) handleNetworks(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	info, err := s.agent.FetchNetworks(ctx)
	if err != nil {
		s.logger.Warn("ambil networks agent gagal", "agent_url", s.agentURL, "error", err)
		writeError(w, http.StatusBadGateway, "agent_unavailable", "agent node lokal tidak menjawab: "+err.Error())
		return
	}

	var usage []db.VMNICUsage
	if s.db != nil {
		u, uErr := s.db.ListVMNICUsage(ctx)
		if uErr != nil {
			s.logger.Warn("merge VM-usage networks gagal", "error", uErr)
		} else {
			usage = u
		}
	}
	byBridge := map[string][]nodeinfo.VMUsage{}
	for _, u := range usage {
		byBridge[u.Bridge] = append(byBridge[u.Bridge], nodeinfo.VMUsage{VMID: u.VMID, Name: u.Name})
	}
	for i := range info.Bridges {
		if vms, ok := byBridge[info.Bridges[i].Name]; ok {
			info.Bridges[i].VMs = vms
		}
	}
	writeJSON(w, http.StatusOK, info)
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
			if tErr := s.db.TouchNode(ctx, info.Hostname, string(raw)); tErr != nil {
				s.logger.Warn("perbarui last_seen node lokal gagal", "hostname", info.Hostname, "error", tErr)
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
