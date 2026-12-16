package db

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ErrNotFound menandai lookup yang tidak menemukan baris.
var ErrNotFound = errors.New("tidak ditemukan")

// UserRecord adalah baris user internal (termasuk hash; JANGAN diekspos apa adanya ke API).
type UserRecord struct {
	ID            int64  `json:"id"`
	Username      string `json:"username"`
	PasswordHash  string `json:"-"`
	Role          string `json:"role"`
	MFAEnabled    bool   `json:"-"`
	MFASecretEnc  string `json:"-"`
	MFAPendingEnc string `json:"-"`
}

// PublicUser adalah bentuk user yang aman untuk respons API.
type PublicUser struct {
	ID         int64  `json:"id"`
	Username   string `json:"username"`
	Role       string `json:"role"`
	MFAEnabled bool   `json:"mfa_enabled"`
}

// ToPublic membuang password hash & rahasia MFA dari record internal.
func (u UserRecord) ToPublic() PublicUser {
	return PublicUser{ID: u.ID, Username: u.Username, Role: u.Role, MFAEnabled: u.MFAEnabled}
}

func scanUser(row interface{ Scan(dest ...any) error }) (UserRecord, error) {
	var u UserRecord
	var mfaEnabled int
	err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &mfaEnabled, &u.MFASecretEnc, &u.MFAPendingEnc)
	if errors.Is(err, sql.ErrNoRows) {
		return UserRecord{}, ErrNotFound
	}
	u.MFAEnabled = mfaEnabled != 0
	return u, err
}

const userColumns = `id, username, password_hash, role, mfa_enabled, mfa_secret_enc, mfa_pending_enc`

// CountUsers menghitung user (untuk keputusan seed admin pertama).
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

// CreateUser membuat user baru; role kosong diisi 'administrator'.
func (s *Store) CreateUser(ctx context.Context, username, passwordHash, role string) (int64, error) {
	if role == "" {
		role = "administrator"
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES (?, ?, ?)`,
		username, passwordHash, role)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UserByUsername mencari user berdasarkan username.
func (s *Store) UserByUsername(ctx context.Context, username string) (UserRecord, error) {
	return scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE username = ?`, username))
}

// UserByID mencari user berdasarkan id.
func (s *Store) UserByID(ctx context.Context, id int64) (UserRecord, error) {
	return scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id))
}

// CreateSession menyimpan hash token sesi (token mentah tidak pernah disimpan).
func (s *Store) CreateSession(ctx context.Context, tokenHash string, userID int64, expiresAt time.Time) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO sessions(token_hash, user_id, expires_at) VALUES (?, ?, ?)`,
		tokenHash, userID, expiresAt.UTC().Format(time.RFC3339))
	return err
}

// SessionUser mengembalikan user pemilik sesi bila token ada dan belum kedaluwarsa.
func (s *Store) SessionUser(ctx context.Context, tokenHash string) (UserRecord, error) {
	return scanUser(s.DB.QueryRowContext(ctx, `
		SELECT u.id, u.username, u.password_hash, u.role, u.mfa_enabled, u.mfa_secret_enc, u.mfa_pending_enc
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.expires_at > ?`,
		tokenHash, time.Now().UTC().Format(time.RFC3339)))
}

// DeleteSession menghapus satu sesi (logout).
func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

// ListUsers memuat semua user (termasuk hash internal; API wajib memakai ToPublic).
func (s *Store) ListUsers(ctx context.Context) ([]UserRecord, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+userColumns+` FROM users ORDER BY id`)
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

// CountUsersByRole menghitung user pada satu role (untuk guard admin terakhir).
func (s *Store) CountUsersByRole(ctx context.Context, role string) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role = ?`, role).Scan(&n)
	return n, err
}

// UpdateUserRole mengubah role user.
func (s *Store) UpdateUserRole(ctx context.Context, id int64, role string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE users SET role = ?, updated_at = datetime('now') WHERE id = ?`, role, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateUserPasswordHash mengganti hash kata sandi user.
func (s *Store) UpdateUserPasswordHash(ctx context.Context, id int64, hash string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE users SET password_hash = ?, updated_at = datetime('now') WHERE id = ?`, hash, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteUser menghapus user (sesi ikut terhapus via FK cascade).
func (s *Store) DeleteUser(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
