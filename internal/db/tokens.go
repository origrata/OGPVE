package db

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// APIToken adalah satu token otomasi milik user (hash saja yang tersimpan).
type APIToken struct {
	ID         int64   `json:"id"`
	UserID     int64   `json:"user_id"`
	Name       string  `json:"name"`
	TokenHash  string  `json:"-"`
	LastUsedAt *string `json:"last_used_at,omitempty"`
	ExpiresAt  *string `json:"expires_at,omitempty"`
	CreatedAt  string  `json:"created_at"`
}

const apiTokenColumns = `id, user_id, name, token_hash, last_used_at, expires_at, created_at`

func scanAPIToken(row interface{ Scan(dest ...any) error }) (APIToken, error) {
	var t APIToken
	err := row.Scan(&t.ID, &t.UserID, &t.Name, &t.TokenHash, &t.LastUsedAt, &t.ExpiresAt, &t.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return APIToken{}, ErrNotFound
	}
	return t, err
}

// CreateAPIToken menyimpan hash token baru untuk user.
func (s *Store) CreateAPIToken(ctx context.Context, userID int64, name, tokenHash string, expiresAt *time.Time) (APIToken, error) {
	var expires any
	if expiresAt != nil {
		expires = expiresAt.UTC().Format(time.RFC3339)
	}
	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO api_tokens(user_id, name, token_hash, expires_at) VALUES (?, ?, ?, ?)`,
		userID, name, tokenHash, expires)
	if err != nil {
		return APIToken{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return APIToken{}, err
	}
	return scanAPIToken(s.DB.QueryRowContext(ctx, `SELECT `+apiTokenColumns+` FROM api_tokens WHERE id = ?`, id))
}

// ListAPITokensByUser memuat token milik satu user (terbaru dulu).
func (s *Store) ListAPITokensByUser(ctx context.Context, userID int64) ([]APIToken, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT `+apiTokenColumns+` FROM api_tokens WHERE user_id = ? ORDER BY id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIToken{}
	for rows.Next() {
		tok, err := scanAPIToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, tok)
	}
	return out, rows.Err()
}

// GetAPITokenByHash mencari token berdasarkan hash-nya (jalur autentikasi Bearer).
func (s *Store) GetAPITokenByHash(ctx context.Context, tokenHash string) (APIToken, error) {
	return scanAPIToken(s.DB.QueryRowContext(ctx,
		`SELECT `+apiTokenColumns+` FROM api_tokens WHERE token_hash = ?`, tokenHash))
}

// TouchAPIToken memperbarui last_used_at token.
func (s *Store) TouchAPIToken(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = datetime('now') WHERE id = ?`, id)
	return err
}

// DeleteAPITokenForUser menghapus token milik user tertentu (scope kepemilikan).
func (s *Store) DeleteAPITokenForUser(ctx context.Context, id, userID int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM api_tokens WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
