package db

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// NotificationHook adalah satu tujuan webhook.
type NotificationHook struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	Events    string `json:"events"` // daftar event dipisah koma, atau "*"
	Secret    string `json:"-"`      // tidak pernah diekspos lewat API list/get
	HasSecret bool   `json:"has_secret"`
	Enabled   bool   `json:"enabled"`
	CreatedBy *int64 `json:"created_by,omitempty"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// NotificationDelivery adalah satu catatan percobaan kirim webhook.
type NotificationDelivery struct {
	ID         int64  `json:"id"`
	HookID     int64  `json:"hook_id"`
	HookName   string `json:"hook_name"`
	TaskID     string `json:"task_id"`
	Event      string `json:"event"`
	StatusCode int    `json:"status_code"`
	Error      string `json:"error,omitempty"`
	CreatedAt  string `json:"created_at"`
}

const hookColumns = `id, name, url, events, secret, enabled, created_by, created_at, updated_at`

func scanHook(row interface{ Scan(dest ...any) error }) (NotificationHook, error) {
	var h NotificationHook
	var enabled int
	err := row.Scan(&h.ID, &h.Name, &h.URL, &h.Events, &h.Secret, &enabled, &h.CreatedBy, &h.CreatedAt, &h.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return NotificationHook{}, ErrNotFound
	}
	h.Enabled = enabled != 0
	h.HasSecret = h.Secret != ""
	return h, err
}

// CreateNotificationHook membuat hook baru.
func (s *Store) CreateNotificationHook(ctx context.Context, h NotificationHook) (NotificationHook, error) {
	enabled := 1
	if !h.Enabled {
		enabled = 0
	}
	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO notification_hooks(name, url, events, secret, enabled, created_by) VALUES (?, ?, ?, ?, ?, ?)`,
		h.Name, h.URL, h.Events, h.Secret, enabled, h.CreatedBy)
	if err != nil {
		return NotificationHook{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return NotificationHook{}, err
	}
	return s.GetNotificationHook(ctx, id)
}

// ListNotificationHooks memuat semua hook urut nama.
func (s *Store) ListNotificationHooks(ctx context.Context) ([]NotificationHook, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+hookColumns+` FROM notification_hooks ORDER BY name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NotificationHook{}
	for rows.Next() {
		h, err := scanHook(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// ListEnabledNotificationHooks memuat hook aktif saja (untuk dispatcher).
func (s *Store) ListEnabledNotificationHooks(ctx context.Context) ([]NotificationHook, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+hookColumns+` FROM notification_hooks WHERE enabled = 1 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NotificationHook{}
	for rows.Next() {
		h, err := scanHook(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// GetNotificationHook mengambil satu hook.
func (s *Store) GetNotificationHook(ctx context.Context, id int64) (NotificationHook, error) {
	return scanHook(s.DB.QueryRowContext(ctx, `SELECT `+hookColumns+` FROM notification_hooks WHERE id = ?`, id))
}

// UpdateNotificationHook mengubah hook secara penuh.
func (s *Store) UpdateNotificationHook(ctx context.Context, h NotificationHook) (NotificationHook, error) {
	enabled := 1
	if !h.Enabled {
		enabled = 0
	}
	res, err := s.DB.ExecContext(ctx, `
		UPDATE notification_hooks SET name = ?, url = ?, events = ?, secret = ?, enabled = ?, updated_at = datetime('now')
		WHERE id = ?`, h.Name, h.URL, h.Events, h.Secret, enabled, h.ID)
	if err != nil {
		return NotificationHook{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return NotificationHook{}, ErrNotFound
	}
	return s.GetNotificationHook(ctx, h.ID)
}

// DeleteNotificationHook menghapus hook (deliveries ikut cascade).
func (s *Store) DeleteNotificationHook(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM notification_hooks WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RecordDelivery mencatat satu percobaan pengiriman.
func (s *Store) RecordDelivery(ctx context.Context, d NotificationDelivery) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO notification_deliveries(hook_id, task_id, event, status_code, error_msg) VALUES (?, ?, ?, ?, ?)`,
		d.HookID, d.TaskID, d.Event, d.StatusCode, d.Error)
	return err
}

// ListDeliveries memuat pengiriman terbaru (dengan nama hook).
func (s *Store) ListDeliveries(ctx context.Context, limit int) ([]NotificationDelivery, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT d.id, d.hook_id, h.name, d.task_id, d.event, d.status_code, d.error_msg, d.created_at
		FROM notification_deliveries d JOIN notification_hooks h ON h.id = d.hook_id
		ORDER BY d.id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NotificationDelivery{}
	for rows.Next() {
		var d NotificationDelivery
		if err := rows.Scan(&d.ID, &d.HookID, &d.HookName, &d.TaskID, &d.Event, &d.StatusCode, &d.Error, &d.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ClaimFinishedTasks menandai sekumpulan task selesai yang belum dinotifikasi
// sebagai sedang diproses dispatcher ini (notified_at terisi) dan mengembalikannya.
// Baris yang sudah ter-claim instans lain tidak ikut (UPDATE ... WHERE notified_at IS NULL).
func (s *Store) ClaimFinishedTasks(ctx context.Context, limit int) ([]Task, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	nowStr := time.Now().UTC().Format("2006-01-02 15:04:05")
	rows, err := s.DB.QueryContext(ctx, `
		UPDATE tasks SET notified_at = ?
		WHERE id IN (
			SELECT id FROM tasks
			WHERE finished_at IS NOT NULL AND notified_at IS NULL
				AND finished_at >= datetime('now', '-1 day')
			ORDER BY finished_at, id LIMIT ?
		)
		RETURNING `+taskColumns, nowStr, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
