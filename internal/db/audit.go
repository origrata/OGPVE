package db

import (
	"context"
	"database/sql"
	"errors"
)

// AuditEntry adalah satu baris jejak audit.
type AuditEntry struct {
	ID        int64  `json:"id"`
	UserID    *int64 `json:"user_id,omitempty"`
	Username  string `json:"username"`
	Action    string `json:"action"`
	Target    string `json:"target"`
	Result    string `json:"result"` // success|failure
	IP        string `json:"ip"`
	CreatedAt string `json:"created_at"`
}

// InsertAudit mencatat satu kejadian audit (best-effort dari pemanggil).
func (s *Store) InsertAudit(ctx context.Context, e AuditEntry) error {
	if e.Result == "" {
		e.Result = "success"
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO audit_log(user_id, username, action, target, result, ip) VALUES (?, ?, ?, ?, ?, ?)`,
		e.UserID, e.Username, e.Action, e.Target, e.Result, e.IP)
	return err
}

// ListAudit memuat entri audit terbaru dulu (limit/offset).
func (s *Store) ListAudit(ctx context.Context, limit, offset int) ([]AuditEntry, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, user_id, username, action, target, result, ip, created_at
		FROM audit_log ORDER BY id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.UserID, &e.Username, &e.Action, &e.Target, &e.Result, &e.IP, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	if errors.Is(rows.Err(), sql.ErrNoRows) {
		return out, nil
	}
	return out, rows.Err()
}
