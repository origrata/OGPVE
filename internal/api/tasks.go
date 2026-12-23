package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"ogpve/internal/authz"
	"ogpve/internal/db"
	"ogpve/internal/task"
)

// Tipe task yang boleh diantrekan lewat API.
// Tipe baru (backup, ...) ditambahkan di sini bersama handler agent-nya.
var allowedTaskTypes = map[string]bool{
	"node.inventory.refresh": true,
	"network.bridge.create":  true,
	"network.bridge.delete":  true,
	"vm.start":               true,
	"vm.stop":                true,
	"vm.shutdown":            true,
	"vm.reset":               true,
	"vm.suspend":             true,
	"vm.resume":              true,
	"vm.clone":               true,
	"vm.snapshot.create":     true,
	"vm.snapshot.rollback":   true,
	"vm.snapshot.delete":     true,
	"vm.backup":              true,
	"vm.restore":             true,
	"vm.firewall":            true,
	"ct.create":              true,
	"ct.start":               true,
	"ct.stop":                true,
	"ct.shutdown":            true,
	"ct.freeze":              true,
	"ct.unfreeze":            true,
	"ct.destroy":             true,
	"ct.snapshot.create":     true,
	"ct.snapshot.rollback":   true,
	"ct.snapshot.delete":     true,
	"ct.clone":               true,
	// storage.import-url sengaja TIDAK ada di sini: hanya endpoint khusus
	// /storages/{id}/import-url yang boleh mengantrekan (validasi penuh +
	// resource key); handler tetap memvalidasi ulang params dari DB.
}

const inventoryResourceKey = "node:local:inventory"

type createTaskRequest struct {
	Type       string          `json:"type"`
	NodeID     string          `json:"node_id,omitempty"`
	ParamsJSON json.RawMessage `json:"params,omitempty"`
}

// enqueueTask membuat task dari konteks terverifikasi; dipakai endpoint HTTP & scheduler.
func (s *Server) enqueueTask(ctx context.Context, userID *int64, taskType string, params json.RawMessage, resourceKey string) (db.Task, *apiError) {
	return s.enqueueTaskNode(ctx, userID, taskType, params, resourceKey, "")
}

// enqueueTaskNode seperti enqueueTask tetapi menargetkan task ke satu node
// (nodeID kosong = worker mana pun boleh meng-claim, perilaku lama).
func (s *Server) enqueueTaskNode(ctx context.Context, userID *int64, taskType string, params json.RawMessage, resourceKey, nodeID string) (db.Task, *apiError) {
	if s.db == nil {
		return db.Task{}, &apiError{http.StatusServiceUnavailable, "db_unavailable", "database tidak tersedia"}
	}
	if params == nil {
		params = json.RawMessage("{}")
	}
	if !json.Valid(params) {
		return db.Task{}, &apiError{http.StatusBadRequest, "bad_request", "params harus JSON valid"}
	}
	hostname, _ := os.Hostname()
	t := db.Task{
		ID:         task.NewID(hostname, taskType),
		Type:       taskType,
		ParamsJSON: string(params),
		UserID:     userID,
	}
	if resourceKey != "" {
		t.ResourceKey = &resourceKey
	}
	if nodeID != "" {
		t.NodeID = &nodeID
	}
	if err := s.db.CreateTask(ctx, t); err != nil {
		if errors.Is(err, db.ErrTaskLocked) {
			return db.Task{}, &apiError{http.StatusConflict, "resource_locked", "resource yang sama sedang memiliki task aktif"}
		}
		s.logger.Error("buat task gagal", "error", err)
		return db.Task{}, &apiError{http.StatusInternalServerError, "internal", "gagal membuat task"}
	}
	created, err := s.db.GetTask(ctx, t.ID)
	if err != nil {
		return t, nil
	}
	return created, nil
}

// userIDFrom mengambil id user login dari context request (nil bila tak ada).
func userIDFrom(r *http.Request) *int64 {
	if u := currentUser(r); u != nil {
		id := u.ID
		return &id
	}
	return nil
}

type apiError struct {
	status  int
	code    string
	message string
}

// privilegeForTaskType memetakan tipe task generik ke privilege yang dibutuhkan
// (endpoint khusus per-VM/container sudah diproteksi di routing; ini untuk POST /tasks).
func privilegeForTaskType(taskType string) authz.Privilege {
	switch taskType {
	case "network.bridge.create", "network.bridge.delete":
		return authz.PrivNetworkModify
	case "node.inventory.refresh":
		return authz.PrivVMPowerMgmt
	case "vm.clone":
		return authz.PrivVMClone
	case "vm.snapshot.create", "vm.snapshot.delete":
		return authz.PrivVMSnapshot
	case "vm.snapshot.rollback":
		return authz.PrivVMSnapshotRollback
	case "vm.backup", "vm.restore":
		return authz.PrivVMBackup
	case "vm.firewall":
		return authz.PrivVMConfigNetwork
	case "ct.create":
		return authz.PrivVMAllocate
	case "ct.destroy":
		return authz.PrivVMDelete
	case "ct.clone":
		return authz.PrivVMClone
	case "ct.snapshot.create", "ct.snapshot.delete":
		return authz.PrivVMSnapshot
	case "ct.snapshot.rollback":
		return authz.PrivVMSnapshotRollback
	default: // vm.start/stop/shutdown/reset/suspend/resume, ct.start/stop/...
		return authz.PrivVMPowerMgmt
	}
}

// handleCreateTask: POST /api/v1/tasks {type, params?} -> 202 task.
func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	var req createTaskRequest
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
			return
		}
	}
	if !allowedTaskTypes[req.Type] {
		writeError(w, http.StatusBadRequest, "unknown_task_type", "tipe task tidak dikenal atau tidak diizinkan")
		return
	}
	if priv := privilegeForTaskType(req.Type); priv != "" {
		if user := currentUser(r); user == nil || !authz.Has(user.Role, priv) {
			writeError(w, http.StatusForbidden, "forbidden", "role tidak memiliki privilege "+string(priv)+" untuk tipe task "+req.Type)
			return
		}
	}
	if req.NodeID != "" && !s.validateNodeRef(w, r, req.NodeID) {
		return
	}
	resourceKey := ""
	nodeID := req.NodeID
	if req.Type == "node.inventory.refresh" {
		resourceKey = inventoryResourceKey
	}
	if isVMTaskType(req.Type) {
		var p struct {
			VMID int `json:"vmid"`
		}
		if err := json.Unmarshal(req.ParamsJSON, &p); err == nil && p.VMID > 0 {
			resourceKey = "vm:" + strconv.Itoa(p.VMID)
			if nodeID == "" {
				nodeID = s.vmNodeIDFor(r.Context(), p.VMID)
			}
		}
	}
	if strings.HasPrefix(req.Type, "ct.") {
		var p struct {
			CTID int `json:"ctid"`
		}
		if err := json.Unmarshal(req.ParamsJSON, &p); err == nil && p.CTID > 0 {
			resourceKey = "ct:" + strconv.Itoa(p.CTID)
			if nodeID == "" {
				nodeID = s.ctNodeIDFor(r.Context(), p.CTID)
			}
		}
	}
	t, aerr := s.enqueueTaskNode(r.Context(), userIDFrom(r), req.Type, req.ParamsJSON, resourceKey, nodeID)
	if aerr != nil {
		writeError(w, aerr.status, aerr.code, aerr.message)
		return
	}
	writeJSON(w, http.StatusAccepted, t)
}

// handleEnqueueInventory: POST /api/v1/nodes/local/tasks/inventory-refresh -> 202 task.
func (s *Server) handleEnqueueInventory(w http.ResponseWriter, r *http.Request) {
	t, aerr := s.enqueueTask(r.Context(), userIDFrom(r), "node.inventory.refresh", nil, inventoryResourceKey)
	if aerr != nil {
		writeError(w, aerr.status, aerr.code, aerr.message)
		return
	}
	writeJSON(w, http.StatusAccepted, t)
}

// handleListTasks: GET /api/v1/tasks?status=&limit=&offset=
func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		writeError(w, http.StatusServiceUnavailable, "db_unavailable", "database tidak tersedia")
		return
	}
	status := r.URL.Query().Get("status")
	switch status {
	case "", db.TaskQueued, db.TaskRunning, db.TaskSuccess, db.TaskError, db.TaskCancelled:
	default:
		writeError(w, http.StatusBadRequest, "bad_request", "status tidak dikenal")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	tasks, err := s.db.ListTasks(r.Context(), status, limit, offset)
	if err != nil {
		s.logger.Error("list task gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca daftar task")
		return
	}
	if tasks == nil {
		tasks = []db.Task{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks})
}

func (s *Server) loadTask(w http.ResponseWriter, r *http.Request) (db.Task, bool) {
	if s.db == nil {
		writeError(w, http.StatusServiceUnavailable, "db_unavailable", "database tidak tersedia")
		return db.Task{}, false
	}
	t, err := s.db.GetTask(r.Context(), r.PathValue("id"))
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "task tidak ada")
		return db.Task{}, false
	}
	if err != nil {
		s.logger.Error("ambil task gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca task")
		return db.Task{}, false
	}
	return t, true
}

// handleGetTask: GET /api/v1/tasks/{id}
func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	if t, ok := s.loadTask(w, r); ok {
		writeJSON(w, http.StatusOK, t)
	}
}

// handleTaskLog: GET /api/v1/tasks/{id}/log
func (s *Server) handleTaskLog(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTask(w, r)
	if !ok {
		return
	}
	logs, err := s.db.TaskLogs(r.Context(), t.ID, 0)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca log task")
		return
	}
	if logs == nil {
		logs = []db.TaskLog{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"task_id": t.ID, "logs": logs})
}

// handleCancelTask: POST /api/v1/tasks/{id}/cancel
func (s *Server) handleCancelTask(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTask(w, r)
	if !ok {
		return
	}
	updated, err := s.db.RequestCancel(r.Context(), t.ID)
	if errors.Is(err, db.ErrTaskTerminal) {
		writeError(w, http.StatusConflict, "task_terminal", "task sudah selesai")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "gagal membatalkan task")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// handleTaskStream: WS /api/v1/tasks/{id}/stream — snapshot + log baru sampai terminal.
// Mekanisme: polling DB 250ms dari sisi server (cukup untuk M3 single-node).
func (s *Server) handleTaskStream(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTask(w, r)
	if !ok {
		return
	}
	// Origin-check default dipertahankan: UI dilayani same-origin dari binary
	// yang sama, sehingga host request selalu terotorisasi.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{})
	if err != nil {
		s.logger.Warn("ws accept gagal", "error", err)
		return
	}
	defer conn.CloseNow()

	ctx := r.Context()
	var afterID int64
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		current, err := s.db.GetTask(ctx, t.ID)
		if err != nil {
			return
		}
		logs, _ := s.db.TaskLogs(ctx, t.ID, afterID)
		for _, l := range logs {
			afterID = l.ID
		}
		payload := map[string]any{"type": "snapshot", "task": current, "logs": logs}
		if err := conn.Write(ctx, websocket.MessageText, mustJSON(payload)); err != nil {
			return
		}
		if current.IsTerminal() {
			_ = conn.Close(websocket.StatusNormalClosure, "selesai")
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
