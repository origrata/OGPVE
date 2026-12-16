package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"ogpve/internal/db"
)

func (s *Server) enqueueWithResource(w http.ResponseWriter, r *http.Request, taskType string, params map[string]any, resourceKey string) {
	rawParams, _ := json.Marshal(params)
	t, aerr := s.enqueueTask(r.Context(), userIDFrom(r), taskType, rawParams, resourceKey)
	if aerr != nil {
		writeError(w, aerr.status, aerr.code, aerr.message)
		return
	}
	writeJSON(w, http.StatusAccepted, t)
}

// handleCreateBackup: POST /api/v1/vms/{vmid}/backup {storage_id}
func (s *Server) handleCreateBackup(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	if _, ok := s.vmOr404(w, r, vmid); !ok {
		return
	}
	var body struct {
		StorageID int64 `json:"storage_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil || body.StorageID <= 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "storage_id wajib diisi")
		return
	}
	if _, err := s.db.GetStorage(r.Context(), body.StorageID); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "storage_id tidak ditemukan")
		return
	}
	s.enqueueWithResource(w, r, "vm.backup", map[string]any{
		"vmid": vmid, "storage_id": body.StorageID,
	}, "vm:"+strconv.Itoa(vmid))
}

// handleListBackups: GET /api/v1/vms/{vmid}/backups
func (s *Server) handleListBackups(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	if _, ok := s.vmOr404(w, r, vmid); !ok {
		return
	}
	list, err := s.db.ListBackupsByVM(r.Context(), vmid)
	if err != nil {
		s.logger.Error("list backup gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca daftar backup")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"backups": list})
}

func (s *Server) loadBackup(w http.ResponseWriter, r *http.Request) (db.Backup, bool) {
	b, err := s.db.GetBackup(r.Context(), r.PathValue("backupId"))
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "backup tidak ada")
		return db.Backup{}, false
	}
	if err != nil {
		s.logger.Error("ambil backup gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca backup")
		return db.Backup{}, false
	}
	return b, true
}

// handleRestoreBackup: POST /api/v1/vms/{vmid}/backups/{backupId}/restore {name, target_storage_id?}
func (s *Server) handleRestoreBackup(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	backup, ok := s.loadBackup(w, r)
	if !ok {
		return
	}
	if backup.VMID != vmid {
		writeError(w, http.StatusNotFound, "not_found", "backup tidak milik VM ini")
		return
	}
	var body struct {
		Name            string `json:"name"`
		TargetStorageID int64  `json:"target_storage_id,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if !vmNameRe.MatchString(body.Name) {
		writeError(w, http.StatusBadRequest, "bad_request", "nama VM hasil restore tidak valid")
		return
	}
	if body.TargetStorageID > 0 {
		if _, err := s.db.GetStorage(r.Context(), body.TargetStorageID); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "target_storage_id tidak ditemukan")
			return
		}
	}
	s.enqueueWithResource(w, r, "vm.restore", map[string]any{
		"vmid": vmid, "backup_id": backup.ID, "name": body.Name,
		"target_storage_id": body.TargetStorageID,
	}, "backup:"+backup.ID)
}

// handleDeleteBackup: DELETE /api/v1/backups/{backupId} (langsung; arsip bukan sumber VM)
func (s *Server) handleDeleteBackup(w http.ResponseWriter, r *http.Request) {
	backup, ok := s.loadBackup(w, r)
	if !ok {
		return
	}
	if backup.Status == "running" {
		writeError(w, http.StatusConflict, "backup_running", "backup masih berjalan")
		return
	}
	// Kunci yang sama dengan restore: jangan hapus saat restore memakai arsip ini.
	if tasks, err := s.db.ListTasks(r.Context(), db.TaskRunning, 50, 0); err == nil {
		for _, t := range tasks {
			if t.ResourceKey != nil && *t.ResourceKey == "backup:"+backup.ID {
				writeError(w, http.StatusConflict, "backup_in_use", "backup sedang dipakai task yang berjalan")
				return
			}
		}
	}
	storage, err := s.db.GetStorage(r.Context(), backup.StorageID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "storage asal backup hilang")
		return
	}
	dir := filepath.Join(storage.Path, "backups", strconv.Itoa(backup.VMID), filepath.Base(backup.ID))
	// Pengaman: direktori yang dihapus harus persis di bawah <storage>/backups/<vmid>/
	allowedRoot := filepath.Join(storage.Path, "backups", strconv.Itoa(backup.VMID))
	if dir != filepath.Join(allowedRoot, filepath.Base(backup.ID)) || !strings.HasPrefix(dir, allowedRoot+string(os.PathSeparator)) {
		writeError(w, http.StatusInternalServerError, "internal", "path backup tidak aman")
		return
	}
	if err := s.db.DeleteBackupRow(r.Context(), backup.ID); err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "gagal menghapus backup")
		return
	}
	if err := os.RemoveAll(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.logger.Warn("hapus direktori backup gagal", "path", dir, "error", err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted", "backup_id": backup.ID})
}
