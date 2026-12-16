package db

import (
	"context"
	"database/sql"
	"errors"
)

// ACLGrant adalah satu entri grant ACL per-path.
type ACLGrant struct {
	ID          int64  `json:"id"`
	SubjectType string `json:"subject_type"`
	SubjectID   int64  `json:"subject_id"`
	Path        string `json:"path"`
	Role        string `json:"role"`
	CreatedBy   *int64 `json:"created_by,omitempty"`
	CreatedAt   string `json:"created_at"`
}

const aclColumns = `id, subject_type, subject_id, path, role, created_by, created_at`

func scanACL(row interface{ Scan(dest ...any) error }) (ACLGrant, error) {
	var g ACLGrant
	err := row.Scan(&g.ID, &g.SubjectType, &g.SubjectID, &g.Path, &g.Role, &g.CreatedBy, &g.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ACLGrant{}, ErrNotFound
	}
	return g, err
}

// CreateACLGrant membuat satu grant baru.
func (s *Store) CreateACLGrant(ctx context.Context, g ACLGrant) (ACLGrant, error) {
	if g.SubjectType == "" {
		g.SubjectType = "user"
	}
	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO acl_entries(subject_type, subject_id, path, role, created_by) VALUES (?, ?, ?, ?, ?)`,
		g.SubjectType, g.SubjectID, g.Path, g.Role, g.CreatedBy)
	if err != nil {
		return ACLGrant{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return ACLGrant{}, err
	}
	return scanACL(s.DB.QueryRowContext(ctx, `SELECT `+aclColumns+` FROM acl_entries WHERE id = ?`, id))
}

// ListACLGrants memuat semua grant (untuk halaman manajemen admin).
func (s *Store) ListACLGrants(ctx context.Context) ([]ACLGrant, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+aclColumns+` FROM acl_entries ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ACLGrant{}
	for rows.Next() {
		g, err := scanACL(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// ListACLForSubject memuat grant satu subject (dipakai middleware per request).
func (s *Store) ListACLForSubject(ctx context.Context, subjectType string, subjectID int64) ([]ACLGrant, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT `+aclColumns+` FROM acl_entries WHERE subject_type = ? AND subject_id = ?`,
		subjectType, subjectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ACLGrant{}
	for rows.Next() {
		g, err := scanACL(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// DeleteACLGrant menghapus satu grant.
func (s *Store) DeleteACLGrant(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM acl_entries WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
