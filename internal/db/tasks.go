package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Status task (nilai kolom tasks.status).
const (
	TaskQueued    = "queued"
	TaskRunning   = "running"
	TaskSuccess   = "success"
	TaskError     = "error"
	TaskCancelled = "cancelled"
)

// ErrTaskLocked menandai pelanggaran kunci resource aktif (index unik parsial).
var ErrTaskLocked = errors.New("resource sedang memiliki task aktif")

// ErrTaskTerminal menandai task yang sudah selesai tidak bisa diubah statusnya.
var ErrTaskTerminal = errors.New("task sudah selesai")

// Task adalah satu baris antrian pekerjaan asinkron.
type Task struct {
	ID              string  `json:"id"`
	Type            string  `json:"type"`
	Status          string  `json:"status"`
	UserID          *int64  `json:"user_id,omitempty"`
	NodeID          *string `json:"node_id,omitempty"`
	ResourceKey     *string `json:"resource_key,omitempty"`
	ParamsJSON      string  `json:"params_json,omitempty"`
	ProgressPct     int     `json:"progress_pct"`
	Error           string  `json:"error,omitempty"`
	CancelRequested bool    `json:"cancel_requested"`
	CreatedAt       string  `json:"created_at"`
	StartedAt       *string `json:"started_at,omitempty"`
	FinishedAt      *string `json:"finished_at,omitempty"`
	NotifiedAt      *string `json:"notified_at,omitempty"`
}

// TaskLog satu baris log task.
type TaskLog struct {
	ID      int64  `json:"id"`
	TaskID  string `json:"task_id"`
	TS      string `json:"ts"`
	Level   string `json:"level"`
	Message string `json:"message"`
}

const taskColumns = `id, type, status, user_id, node_id, resource_key, params_json,
	progress_pct, error_msg, cancel_requested, created_at, started_at, finished_at, notified_at`

func scanTask(row interface{ Scan(dest ...any) error }) (Task, error) {
	var t Task
	var cancelReq int
	err := row.Scan(&t.ID, &t.Type, &t.Status, &t.UserID, &t.NodeID, &t.ResourceKey, &t.ParamsJSON,
		&t.ProgressPct, &t.Error, &cancelReq, &t.CreatedAt, &t.StartedAt, &t.FinishedAt, &t.NotifiedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	t.CancelRequested = cancelReq != 0
	return t, err
}

// IsTerminal melaporkan status akhir (tidak bisa lanjut berubah).
func (t Task) IsTerminal() bool {
	switch t.Status {
	case TaskSuccess, TaskError, TaskCancelled:
		return true
	}
	return false
}

// CreateTask mengantrekan task baru. Pelanggaran kunci resource -> ErrTaskLocked.
func (s *Store) CreateTask(ctx context.Context, t Task) error {
	if t.Status == "" {
		t.Status = TaskQueued
	}
	if t.ParamsJSON == "" {
		t.ParamsJSON = "{}"
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO tasks(id, type, status, user_id, node_id, resource_key, params_json)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.Type, t.Status, t.UserID, t.NodeID, t.ResourceKey, t.ParamsJSON)
	if err != nil {
		if strings.Contains(err.Error(), "idx_tasks_resource_active") ||
			strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return fmt.Errorf("%w: %s", ErrTaskLocked, err.Error())
		}
		return err
	}
	return nil
}

// GetTask mengambil satu task berdasarkan id.
func (s *Store) GetTask(ctx context.Context, id string) (Task, error) {
	return scanTask(s.DB.QueryRowContext(ctx, `SELECT `+taskColumns+` FROM tasks WHERE id = ?`, id))
}

// ListTasks mengurutkan terbaru dulu; status="" berarti semua.
func (s *Store) ListTasks(ctx context.Context, status string, limit, offset int) ([]Task, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	query := `SELECT ` + taskColumns + ` FROM tasks`
	args := []any{}
	if status != "" {
		query += ` WHERE status = ?`
		args = append(args, status)
	}
	query += ` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)

	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ClaimNextTask meng-claim satu task queued secara atomik untuk worker node ini
// (node_id kosong = boleh dikerjakan worker mana pun). false bila antrean kosong.
func (s *Store) ClaimNextTask(ctx context.Context, nodeID string) (Task, bool, error) {
	row := s.DB.QueryRowContext(ctx, `
		UPDATE tasks SET status = 'running', started_at = datetime('now'), progress_pct = 0
		WHERE id = (
			SELECT id FROM tasks
			WHERE status = 'queued' AND (node_id IS NULL OR node_id = '' OR node_id = ?)
			ORDER BY created_at, id LIMIT 1
		)
		RETURNING `+taskColumns, nodeID)
	t, err := scanTask(row)
	if errors.Is(err, ErrNotFound) {
		return Task{}, false, nil
	}
	if err != nil {
		return Task{}, false, err
	}
	return t, true, nil
}

// UpdateTaskProgress memperbarui persentase task yang sedang running.
func (s *Store) UpdateTaskProgress(ctx context.Context, id string, pct int) error {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE tasks SET progress_pct = ? WHERE id = ? AND status = 'running'`, pct, id)
	return err
}

// AppendTaskLog menambah satu baris log.
func (s *Store) AppendTaskLog(ctx context.Context, taskID, level, message string) error {
	if level == "" {
		level = "info"
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO task_logs(task_id, level, message) VALUES (?, ?, ?)`,
		taskID, level, message)
	return err
}

// TaskLogs mengambil log sejak afterID (0 = semua), urut kronologis.
func (s *Store) TaskLogs(ctx context.Context, taskID string, afterID int64) ([]TaskLog, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id, task_id, ts, level, message FROM task_logs WHERE task_id = ? AND id > ? ORDER BY id`,
		taskID, afterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TaskLog
	for rows.Next() {
		var l TaskLog
		if err := rows.Scan(&l.ID, &l.TaskID, &l.TS, &l.Level, &l.Message); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// FinishTask menandai task selesai (success/error/cancelled) dengan pesan error opsional.
func (s *Store) FinishTask(ctx context.Context, id, status, errMsg string) error {
	progress := 0
	if status == TaskSuccess {
		progress = 100
	} else {
		// pertahankan progres terakhir untuk error/cancelled
		current, err := s.GetTask(ctx, id)
		if err == nil {
			progress = current.ProgressPct
		}
	}
	_, err := s.DB.ExecContext(ctx, `
		UPDATE tasks SET status = ?, error_msg = ?, progress_pct = ?, finished_at = datetime('now')
		WHERE id = ?`, status, errMsg, progress, id)
	return err
}

// IsCancelRequested memeriksa flag kooperatif dari API.
func (s *Store) IsCancelRequested(ctx context.Context, id string) (bool, error) {
	var v int
	err := s.DB.QueryRowContext(ctx, `SELECT cancel_requested FROM tasks WHERE id = ?`, id).Scan(&v)
	return v != 0, err
}

// FailStaleRunningTasks menandai task running milik worker ini (node_id kosong
// atau sama) sebagai error — dipanggil worker saat start: task yang ditinggalkan
// agent sebelumnya tidak boleh menggantung selamanya memegang kunci resource.
func (s *Store) FailStaleRunningTasks(ctx context.Context, nodeID string) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `
		UPDATE tasks SET status = 'error',
			error_msg = 'task terinterupsi: agent restart sebelum selesai',
			finished_at = datetime('now')
		WHERE status = 'running' AND (node_id IS NULL OR node_id = '' OR node_id = ?)`, nodeID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// RequestCancel: queued langsung cancelled; running memasang flag kooperatif.
// Mengembalikan task sesudah perubahan. Task terminal -> ErrTaskTerminal.
func (s *Store) RequestCancel(ctx context.Context, id string) (Task, error) {
	t, err := s.GetTask(ctx, id)
	if err != nil {
		return Task{}, err
	}
	if t.IsTerminal() {
		return t, ErrTaskTerminal
	}
	if t.Status == TaskQueued {
		if err := s.FinishTask(ctx, id, TaskCancelled, "dibatalkan sebelum mulai"); err != nil {
			return Task{}, err
		}
		return s.GetTask(ctx, id)
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE tasks SET cancel_requested = 1 WHERE id = ?`, id); err != nil {
		return Task{}, err
	}
	return s.GetTask(ctx, id)
}
