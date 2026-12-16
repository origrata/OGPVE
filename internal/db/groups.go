package db

import (
	"context"
	"database/sql"
	"errors"
)

// Group adalah satu grup user untuk subject ACL.
type Group struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	CreatedAt string `json:"created_at"`
}

func scanGroup(row interface{ Scan(dest ...any) error }) (Group, error) {
	var g Group
	err := row.Scan(&g.ID, &g.Name, &g.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Group{}, ErrNotFound
	}
	return g, err
}

// CreateGroup membuat group baru.
func (s *Store) CreateGroup(ctx context.Context, name string) (Group, error) {
	res, err := s.DB.ExecContext(ctx, `INSERT INTO groups(name) VALUES (?)`, name)
	if err != nil {
		return Group{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Group{}, err
	}
	return scanGroup(s.DB.QueryRowContext(ctx, `SELECT id, name, created_at FROM groups WHERE id = ?`, id))
}

// ListGroups memuat semua group urut nama.
func (s *Store) ListGroups(ctx context.Context) ([]Group, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, name, created_at FROM groups ORDER BY name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Group{}
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// GetGroup mengambil satu group.
func (s *Store) GetGroup(ctx context.Context, id int64) (Group, error) {
	return scanGroup(s.DB.QueryRowContext(ctx, `SELECT id, name, created_at FROM groups WHERE id = ?`, id))
}

// DeleteGroup menghapus group beserta keanggotaan dan grant ACL group-nya.
func (s *Store) DeleteGroup(ctx context.Context, id int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM acl_entries WHERE subject_type = 'group' AND subject_id = ?`, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM groups WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// AddGroupMember menambahkan user ke group.
func (s *Store) AddGroupMember(ctx context.Context, groupID, userID int64) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO group_members(group_id, user_id) VALUES (?, ?)`, groupID, userID)
	return err
}

// RemoveGroupMember mengeluarkan user dari group.
func (s *Store) RemoveGroupMember(ctx context.Context, groupID, userID int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM group_members WHERE group_id = ? AND user_id = ?`, groupID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListGroupMembers memuat user anggota satu group.
func (s *Store) ListGroupMembers(ctx context.Context, groupID int64) ([]UserRecord, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT u.id, u.username, u.password_hash, u.role, u.mfa_enabled, u.mfa_secret_enc, u.mfa_pending_enc
		FROM group_members gm JOIN users u ON u.id = gm.user_id
		WHERE gm.group_id = ? ORDER BY u.username`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UserRecord{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ListGroupIDsForUser memuat id semua group milik satu user (untuk pemeriksaan ACL).
func (s *Store) ListGroupIDsForUser(ctx context.Context, userID int64) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT group_id FROM group_members WHERE user_id = ? ORDER BY group_id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
