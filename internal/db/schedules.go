package db

import (
	"context"
	"database/sql"
	"errors"
)

// BackupSchedule adalah satu aturan backup terjadwal milik VM.
type BackupSchedule struct {
	ID        int64   `json:"id"`
	VMID      int     `json:"vmid"`
	StorageID int64   `json:"storage_id"`
	Cron      string  `json:"cron"`
	Keep      int     `json:"keep"` // jumlah arsip sukses per jadwal yang dipertahankan; 0 = semua
	Enabled   bool    `json:"enabled"`
	LastRunAt *string `json:"last_run_at,omitempty"`
	NextRunAt *string `json:"next_run_at,omitempty"`
	UserID    *int64  `json:"user_id,omitempty"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt string  `json:"updated_at"`
}

// NewSchedule adalah input pembuatan jadwal (NextRunAt dihitung pemanggil dari ekspresi cron).
type NewSchedule struct {
	VMID      int
	StorageID int64
	CronExpr  string
	Keep      int
	Enabled   bool
	NextRunAt string
	UserID    *int64
}

const scheduleColumns = `id, vm_id, storage_id, cron, keep, enabled, last_run_at, next_run_at, user_id, created_at, updated_at`

func scanSchedule(row interface{ Scan(dest ...any) error }) (BackupSchedule, error) {
	var s BackupSchedule
	var vmInternalID int64
	var enabled int
	err := row.Scan(&s.ID, &vmInternalID, &s.StorageID, &s.Cron, &s.Keep, &enabled, &s.LastRunAt, &s.NextRunAt, &s.UserID, &s.CreatedAt, &s.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return BackupSchedule{}, ErrNotFound
	}
	s.Enabled = enabled != 0
	// vm_id internal diterjemahkan balik ke VMID publik oleh fillVMID di pemanggil.
	s.VMID = int(vmInternalID)
	return s, err
}

func (s *Store) resolveVMID(ctx context.Context, vmInternalID int64) (int, error) {
	var vmid int
	err := s.DB.QueryRowContext(ctx, `SELECT vmid FROM vms WHERE id = ?`, vmInternalID).Scan(&vmid)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return vmid, err
}

func (s *Store) fillVMID(ctx context.Context, sched *BackupSchedule) error {
	vmid, err := s.resolveVMID(ctx, int64(sched.VMID))
	if err != nil {
		return err
	}
	sched.VMID = vmid
	return nil
}

// CreateBackupSchedule membuat jadwal baru untuk VM (berdasarkan VMID publik).
func (s *Store) CreateBackupSchedule(ctx context.Context, in NewSchedule) (BackupSchedule, error) {
	detail, err := s.GetVM(ctx, in.VMID)
	if err != nil {
		return BackupSchedule{}, err
	}
	var nextRun any
	if in.NextRunAt != "" {
		nextRun = in.NextRunAt
	}
	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO backup_schedules(vm_id, storage_id, cron, keep, enabled, next_run_at, user_id)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		detail.VM.ID, in.StorageID, in.CronExpr, in.Keep, boolToInt(in.Enabled), nextRun, in.UserID)
	if err != nil {
		return BackupSchedule{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return BackupSchedule{}, err
	}
	return s.GetBackupSchedule(ctx, id)
}

// GetBackupSchedule mengambil satu jadwal berdasarkan id internalnya.
func (s *Store) GetBackupSchedule(ctx context.Context, id int64) (BackupSchedule, error) {
	sched, err := scanSchedule(s.DB.QueryRowContext(ctx, `SELECT `+scheduleColumns+` FROM backup_schedules WHERE id = ?`, id))
	if err != nil {
		return BackupSchedule{}, err
	}
	if err := s.fillVMID(ctx, &sched); err != nil {
		return BackupSchedule{}, err
	}
	return sched, nil
}

// ListSchedulesByVM memuat jadwal satu VM (VMID publik).
func (s *Store) ListSchedulesByVM(ctx context.Context, vmid int) ([]BackupSchedule, error) {
	detail, err := s.GetVM(ctx, vmid)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx,
		`SELECT `+scheduleColumns+` FROM backup_schedules WHERE vm_id = ? ORDER BY id`, detail.VM.ID)
	if err != nil {
		return nil, err
	}
	out := []BackupSchedule{}
	for rows.Next() {
		sched, err := scanSchedule(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, sched)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close() // tutup dulu: koneksi tunggal DB dipakai fillVMID berikutnya
	for i := range out {
		if err := s.fillVMID(ctx, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ListDueSchedules memuat jadwal aktif yang sudah jatuh tempo pada nowStr (RFC3339 UTC).
func (s *Store) ListDueSchedules(ctx context.Context, nowStr string) ([]BackupSchedule, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT `+scheduleColumns+` FROM backup_schedules
		 WHERE enabled = 1 AND next_run_at IS NOT NULL AND next_run_at <> '' AND next_run_at <= ?
		 ORDER BY next_run_at`, nowStr)
	if err != nil {
		return nil, err
	}
	out := []BackupSchedule{}
	for rows.Next() {
		sched, err := scanSchedule(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, sched)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close() // tutup dulu: koneksi tunggal DB dipakai fillVMID berikutnya
	for i := range out {
		if err := s.fillVMID(ctx, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// UpdateBackupScheduleRun mencatat pelaksanaan jadwal: last_run & next_run baru.
func (s *Store) UpdateBackupScheduleRun(ctx context.Context, id int64, lastRunAt, nextRunAt string) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE backup_schedules SET last_run_at = ?, next_run_at = ?, updated_at = datetime('now') WHERE id = ?`,
		lastRunAt, nextRunAt, id)
	return err
}

// UpdateBackupSchedule mengubah storage/cron/keep/enabled dan next_run_at.
func (s *Store) UpdateBackupSchedule(ctx context.Context, id int64, in NewSchedule) (BackupSchedule, error) {
	if _, err := s.GetBackupSchedule(ctx, id); err != nil {
		return BackupSchedule{}, err
	}
	var nextRun any
	if in.NextRunAt != "" {
		nextRun = in.NextRunAt
	}
	if _, err := s.DB.ExecContext(ctx, `
		UPDATE backup_schedules SET storage_id = ?, cron = ?, keep = ?, enabled = ?, next_run_at = ?, updated_at = datetime('now')
		WHERE id = ?`, in.StorageID, in.CronExpr, in.Keep, boolToInt(in.Enabled), nextRun, id); err != nil {
		return BackupSchedule{}, err
	}
	return s.GetBackupSchedule(ctx, id)
}

// DeleteBackupSchedule menghapus satu jadwal; arsip backup miliknya tetap ada
// dengan schedule_id dilepas (NULL) dalam transaksi yang sama.
func (s *Store) DeleteBackupSchedule(ctx context.Context, id int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE backups SET schedule_id = NULL WHERE schedule_id = ?`, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM backup_schedules WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}
