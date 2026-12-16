package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	cronlib "github.com/robfig/cron/v3"

	"ogpve/internal/db"
)

var cronParser = cronlib.NewParser(cronlib.Minute | cronlib.Hour | cronlib.Dom | cronlib.Month | cronlib.Dow | cronlib.Descriptor)

// nextCronTime menghitung waktu jalan berikutnya untuk ekspresi cron dari titik from.
func nextCronTime(expr string, from time.Time) (time.Time, error) {
	sched, err := cronParser.Parse(strings.TrimSpace(expr))
	if err != nil {
		return time.Time{}, err
	}
	return sched.Next(from), nil
}

const scheduleTimeLayout = time.RFC3339

type scheduleRequest struct {
	StorageID int64  `json:"storage_id"`
	Cron      string `json:"cron"`
	Keep      *int   `json:"keep,omitempty"`
	Enabled   *bool  `json:"enabled,omitempty"`
}

func (s *Server) validateSchedule(storageID int64, cronExpr string) error {
	if storageID <= 0 {
		return errors.New("storage_id wajib diisi")
	}
	if _, err := cronParser.Parse(strings.TrimSpace(cronExpr)); err != nil {
		return fmt.Errorf("ekspresi cron tidak valid: %v", err)
	}
	return nil
}

// handleCreateSchedule: POST /api/v1/vms/{vmid}/schedules
func (s *Server) handleCreateSchedule(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	if _, ok := s.vmOr404(w, r, vmid); !ok {
		return
	}
	var body scheduleRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	if err := s.validateSchedule(body.StorageID, body.Cron); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if _, err := s.db.GetStorage(r.Context(), body.StorageID); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "storage_id tidak ditemukan")
		return
	}
	keep := 7
	if body.Keep != nil {
		keep = *body.Keep
	}
	if keep < 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "keep tidak boleh negatif (0 = pertahankan semua)")
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	next := ""
	if enabled {
		n, err := nextCronTime(body.Cron, time.Now())
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		next = n.UTC().Format(scheduleTimeLayout)
	}
	created, err := s.db.CreateBackupSchedule(r.Context(), db.NewSchedule{
		VMID: vmid, StorageID: body.StorageID, CronExpr: strings.TrimSpace(body.Cron),
		Keep: keep, Enabled: enabled, NextRunAt: next, UserID: userIDFrom(r),
	})
	if err != nil {
		s.logger.Error("buat jadwal backup gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membuat jadwal")
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

// handleListSchedules: GET /api/v1/vms/{vmid}/schedules
func (s *Server) handleListSchedules(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	if _, ok := s.vmOr404(w, r, vmid); !ok {
		return
	}
	list, err := s.db.ListSchedulesByVM(r.Context(), vmid)
	if err != nil {
		s.logger.Error("list jadwal gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca jadwal")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"schedules": list})
}

func (s *Server) loadSchedule(w http.ResponseWriter, r *http.Request, vmid int) (db.BackupSchedule, bool) {
	id, ok := parsePathInt64(w, r, "scheduleId")
	if !ok {
		return db.BackupSchedule{}, false
	}
	sched, err := s.db.GetBackupSchedule(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) || sched.VMID != vmid {
		writeError(w, http.StatusNotFound, "not_found", "jadwal tidak ada pada VM ini")
		return db.BackupSchedule{}, false
	}
	if err != nil {
		s.logger.Error("ambil jadwal gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca jadwal")
		return db.BackupSchedule{}, false
	}
	return sched, true
}

// handleUpdateSchedule: PUT /api/v1/vms/{vmid}/schedules/{scheduleId}
func (s *Server) handleUpdateSchedule(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	if _, ok := s.vmOr404(w, r, vmid); !ok {
		return
	}
	current, ok := s.loadSchedule(w, r, vmid)
	if !ok {
		return
	}
	var body scheduleRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	if err := s.validateSchedule(body.StorageID, body.Cron); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if _, err := s.db.GetStorage(r.Context(), body.StorageID); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "storage_id tidak ditemukan")
		return
	}
	keep := current.Keep
	if body.Keep != nil {
		keep = *body.Keep
	}
	if keep < 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "keep tidak boleh negatif (0 = pertahankan semua)")
		return
	}
	enabled := current.Enabled
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	next := ""
	if enabled {
		n, err := nextCronTime(body.Cron, time.Now())
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		next = n.UTC().Format(scheduleTimeLayout)
	}
	updated, err := s.db.UpdateBackupSchedule(r.Context(), current.ID, db.NewSchedule{
		VMID: vmid, StorageID: body.StorageID, CronExpr: strings.TrimSpace(body.Cron),
		Keep: keep, Enabled: enabled, NextRunAt: next,
	})
	if err != nil {
		s.logger.Error("update jadwal gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal mengubah jadwal")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// handleDeleteSchedule: DELETE /api/v1/vms/{vmid}/schedules/{scheduleId}
func (s *Server) handleDeleteSchedule(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	sched, ok := s.loadSchedule(w, r, vmid)
	if !ok {
		return
	}
	if err := s.db.DeleteBackupSchedule(r.Context(), sched.ID); err != nil {
		s.logger.Error("hapus jadwal gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal menghapus jadwal")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted"})
}

// RunBackupScheduler adalah loop scheduler di proses API (M9):
// setiap 15 detik memeriksa jadwal yang jatuh tempo dan mengantrekan vm.backup.
func (s *Server) RunBackupScheduler(ctx context.Context) {
	s.logger.Info("backup scheduler mulai")
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	s.tickSchedules(ctx)
	for {
		select {
		case <-ctx.Done():
			s.logger.Info("backup scheduler berhenti")
			return
		case <-ticker.C:
			s.tickSchedules(ctx)
		}
	}
}

func (s *Server) tickSchedules(ctx context.Context) {
	if s.db == nil {
		return
	}
	now := time.Now()
	due, err := s.db.ListDueSchedules(ctx, now.UTC().Format(scheduleTimeLayout))
	if err != nil {
		s.logger.Warn("scheduler: ambil jadwal jatuh tempo gagal", "error", err)
		return
	}
	for _, sched := range due {
		params, _ := json.Marshal(map[string]any{
			"vmid": sched.VMID, "storage_id": sched.StorageID,
			"schedule_id": sched.ID, "keep": sched.Keep,
		})
		t, aerr := s.enqueueTask(ctx, sched.UserID, "vm.backup", params, "vm:"+strconv.Itoa(sched.VMID))
		if aerr != nil {
			s.logger.Warn("scheduler: antrean backup dilewati", "schedule_id", sched.ID, "vmid", sched.VMID, "code", aerr.code)
		} else {
			s.logger.Info("scheduler: backup terjadwal diantrekan", "schedule_id", sched.ID, "vmid", sched.VMID, "task", t.ID)
		}
		next, err := nextCronTime(sched.Cron, now)
		nextStr := ""
		if err == nil {
			nextStr = next.UTC().Format(scheduleTimeLayout)
		} else {
			s.logger.Error("scheduler: cron jadwal rusak, dinonaktifkan sementara (next kosong)", "schedule_id", sched.ID, "error", err)
		}
		if err := s.db.UpdateBackupScheduleRun(ctx, sched.ID, now.UTC().Format(scheduleTimeLayout), nextStr); err != nil {
			s.logger.Warn("scheduler: update jadwal gagal", "schedule_id", sched.ID, "error", err)
		}
	}
}
