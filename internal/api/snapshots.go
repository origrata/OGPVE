package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"ogpve/internal/db"
)

func (s *Server) enqueueVMTask(w http.ResponseWriter, r *http.Request, vmid int, taskType string, params map[string]any) {
	rawParams, _ := json.Marshal(params)
	t, aerr := s.enqueueTask(r.Context(), userIDFrom(r), taskType, rawParams, "vm:"+strconv.Itoa(vmid))
	if aerr != nil {
		writeError(w, aerr.status, aerr.code, aerr.message)
		return
	}
	writeJSON(w, http.StatusAccepted, t)
}

// handleCreateSnapshot: POST /api/v1/vms/{vmid}/snapshots {name, description?}
func (s *Server) handleCreateSnapshot(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	if _, ok := s.vmOr404(w, r, vmid); !ok {
		return
	}
	var body struct {
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	if !storageNameRe.MatchString(body.Name) {
		writeError(w, http.StatusBadRequest, "bad_request", "nama snapshot harus [A-Za-z0-9_-] dan diawali alfanumerik")
		return
	}
	if _, err := s.db.GetSnapshot(r.Context(), vmid, body.Name); err == nil {
		writeError(w, http.StatusConflict, "already_exists", "nama snapshot sudah dipakai pada VM ini")
		return
	}
	s.enqueueVMTask(w, r, vmid, "vm.snapshot.create", map[string]any{
		"vmid": vmid, "name": body.Name, "description": body.Description,
	})
}

// handleListSnapshots: GET /api/v1/vms/{vmid}/snapshots
func (s *Server) handleListSnapshots(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	if _, ok := s.vmOr404(w, r, vmid); !ok {
		return
	}
	snaps, err := s.db.ListSnapshots(r.Context(), vmid)
	if err != nil {
		s.logger.Error("list snapshot gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca snapshot")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"snapshots": snaps})
}

func (s *Server) loadSnapshot(w http.ResponseWriter, r *http.Request, vmid int) (db.VMSnapshot, bool) {
	snap, err := s.db.GetSnapshot(r.Context(), vmid, r.PathValue("snapName"))
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "snapshot tidak ada")
		return db.VMSnapshot{}, false
	}
	if err != nil {
		s.logger.Error("ambil snapshot gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca snapshot")
		return db.VMSnapshot{}, false
	}
	return snap, true
}

// handleRollbackSnapshot: POST /api/v1/vms/{vmid}/snapshots/{snapName}/rollback
func (s *Server) handleRollbackSnapshot(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	if _, ok := s.vmOr404(w, r, vmid); !ok {
		return
	}
	snap, ok := s.loadSnapshot(w, r, vmid)
	if !ok {
		return
	}
	s.enqueueVMTask(w, r, vmid, "vm.snapshot.rollback", map[string]any{"vmid": vmid, "name": snap.Name})
}

// handleDeleteSnapshot: DELETE /api/v1/vms/{vmid}/snapshots/{snapName} (asinkron via task)
func (s *Server) handleDeleteSnapshot(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	if _, ok := s.vmOr404(w, r, vmid); !ok {
		return
	}
	snap, ok := s.loadSnapshot(w, r, vmid)
	if !ok {
		return
	}
	s.enqueueVMTask(w, r, vmid, "vm.snapshot.delete", map[string]any{"vmid": vmid, "name": snap.Name})
}

// handleCloneVM: POST /api/v1/vms/{vmid}/clone {name, target_storage_id?}
func (s *Server) handleCloneVM(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	if _, ok := s.vmOr404(w, r, vmid); !ok {
		return
	}
	var body struct {
		Name            string `json:"name"`
		TargetStorageID int64  `json:"target_storage_id,omitempty"`
		NodeID          string `json:"node_id,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if !vmNameRe.MatchString(body.Name) {
		writeError(w, http.StatusBadRequest, "bad_request", "nama VM clone tidak valid")
		return
	}
	if !s.validateNodeRef(w, r, body.NodeID) {
		return
	}
	if body.TargetStorageID > 0 {
		st, err := s.db.GetStorage(r.Context(), body.TargetStorageID)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "target_storage_id tidak ditemukan")
			return
		}
		if storageNodeMismatch(st, body.NodeID) {
			writeError(w, http.StatusBadRequest, "storage_node_mismatch",
				"target storage '"+st.Name+"' tidak sesuai dengan node "+body.NodeID)
			return
		}
	}
	existing, err := s.db.ListVMs(r.Context())
	if err == nil {
		for _, v := range existing {
			if v.Name == body.Name {
				writeError(w, http.StatusConflict, "already_exists", "nama VM sudah dipakai")
				return
			}
		}
	}
	nodeID := body.NodeID
	if nodeID == "" {
		nodeID = s.vmNodeIDFor(r.Context(), vmid)
	}
	rawParams, _ := json.Marshal(map[string]any{
		"vmid": vmid, "name": body.Name, "target_storage_id": body.TargetStorageID,
		"node_id": body.NodeID,
	})
	t, aerr := s.enqueueTaskNode(r.Context(), userIDFrom(r), "vm.clone", rawParams, "vm:"+strconv.Itoa(vmid), nodeID)
	if aerr != nil {
		writeError(w, aerr.status, aerr.code, aerr.message)
		return
	}
	writeJSON(w, http.StatusAccepted, t)
}

// handleMakeTemplate: POST /api/v1/vms/{vmid}/actions/make-template (langsung, bukan task)
func (s *Server) handleMakeTemplate(w http.ResponseWriter, r *http.Request) {
	s.setTemplate(w, r, true)
}

// handleConvertToVM: POST /api/v1/vms/{vmid}/actions/convert-to-vm
func (s *Server) handleConvertToVM(w http.ResponseWriter, r *http.Request) {
	s.setTemplate(w, r, false)
}

func (s *Server) setTemplate(w http.ResponseWriter, r *http.Request, template bool) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	detail, ok := s.vmOr404(w, r, vmid)
	if !ok {
		return
	}
	if detail.VM.Template == template {
		if template {
			writeError(w, http.StatusConflict, "already_template", "VM sudah berupa template")
		} else {
			writeError(w, http.StatusConflict, "not_template", "VM bukan template")
		}
		return
	}
	if detail.VM.Status != "stopped" {
		writeError(w, http.StatusConflict, "vm_running", "hanya VM stopped yang bisa diubah status templatenya")
		return
	}
	updated, err := s.db.SetVMTemplate(r.Context(), vmid, template)
	if err != nil {
		s.logger.Error("set template gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal mengubah template")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}
