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
	ID           int64  `json:"id"`
	Username     string `json:"username"`
	PasswordHash string `json:"-"`
	Role         string `json:"role"`
}

// PublicUser adalah bentuk user yang aman untuk respons API.
type PublicUser struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
}

// ToPublic membuang password hash dari record internal.
func (u UserRecord) ToPublic() PublicUser {
	return PublicUser{ID: u.ID, Username: u.Username, Role: u.Role}
}

func scanUser(row interface{ Scan(dest ...any) error }) (UserRecord, error) {
	var u UserRecord
	err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return UserRecord{}, ErrNotFound
	}
	return u, err
}

const userColumns = `id, username, password_hash, role`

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
		SELECT u.id, u.username, u.password_hash, u.role
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.expires_at > ?`,
		tokenHash, time.Now().UTC().Format(time.RFC3339)))
}

// DeleteSession menghapus satu sesi (logout).
func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}
