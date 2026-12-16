package db

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Backup adalah satu arsip backup penuh milik VM pada satu storage.
type Backup struct {
	ID         string  `json:"id"`
	VMID       int     `json:"vmid"`
	VMName     string  `json:"vm_name"`
	StorageID  int64   `json:"storage_id"`
	ScheduleID *int64  `json:"schedule_id,omitempty"` // jadwal pemilik (null = manual)
	Status     string  `json:"status"`                // running|success|error
	SizeBytes  int64   `json:"size_bytes"`
	Error      string  `json:"error,omitempty"`
	CreatedAt  string  `json:"created_at"`
	FinishedAt *string `json:"finished_at,omitempty"`
}

const backupColumns = `id, vmid, vm_name, storage_id, schedule_id, status, size_bytes, error_msg, created_at, finished_at`

func scanBackup(row interface{ Scan(dest ...any) error }) (Backup, error) {
	var b Backup
	err := row.Scan(&b.ID, &b.VMID, &b.VMName, &b.StorageID, &b.ScheduleID, &b.Status, &b.SizeBytes, &b.Error, &b.CreatedAt, &b.FinishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Backup{}, ErrNotFound
	}
	return b, err
}

// CreateBackupRow mendaftarkan backup baru berstatus running.
func (s *Store) CreateBackupRow(ctx context.Context, b Backup) (Backup, error) {
	if b.Status == "" {
		b.Status = "running"
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO backups(id, vm_id, vmid, vm_name, storage_id, schedule_id, status)
		VALUES (?, (SELECT id FROM vms WHERE vmid = ?), ?, ?, ?, ?, ?)`,
		b.ID, b.VMID, b.VMID, b.VMName, b.StorageID, b.ScheduleID, b.Status)
	if err != nil {
		return Backup{}, err
	}
	return s.GetBackup(ctx, b.ID)
}

// FinishBackup menandai backup selesai/gagal dengan ukuran akhir.
func (s *Store) FinishBackup(ctx context.Context, id, status, errMsg string, sizeBytes int64) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE backups SET status = ?, error_msg = ?, size_bytes = ?, finished_at = ?
		WHERE id = ?`, status, errMsg, sizeBytes, time.Now().UTC().Format("2006-01-02 15:04:05"), id)
	return err
}

// ListBackupsByVM memuat backup satu VM (terbaru dulu).
func (s *Store) ListBackupsByVM(ctx context.Context, vmid int) ([]Backup, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT `+backupColumns+` FROM backups WHERE vmid = ? ORDER BY created_at DESC, id DESC`, vmid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Backup{}
	for rows.Next() {
		b, err := scanBackup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// GetBackup mengambil satu backup berdasarkan id arsipnya.
func (s *Store) GetBackup(ctx context.Context, id string) (Backup, error) {
	return scanBackup(s.DB.QueryRowContext(ctx, `SELECT `+backupColumns+` FROM backups WHERE id = ?`, id))
}

// DeleteBackupRow menghapus baris backup (pemanggil menghapus direktorinya).
func (s *Store) DeleteBackupRow(ctx context.Context, id string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM backups WHERE id = ?`, id)
	return err
}
