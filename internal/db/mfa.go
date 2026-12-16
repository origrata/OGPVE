package db

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// --- MFA enrollment & challenges (opt-in; lihat internal/auth/mfa.go) ---

// SetMFAPending menyimpan secret yang menunggu konfirmasi TOTP.
func (s *Store) SetMFAPending(ctx context.Context, userID int64, pendingEnc string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET mfa_pending_enc = ? WHERE id = ?`, pendingEnc, userID)
	return err
}

// ActivateMFA memindahkan pending -> secret aktif (dipanggil sesudah kode TOTP terbukti).
func (s *Store) ActivateMFA(ctx context.Context, userID int64) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE users SET mfa_secret_enc = mfa_pending_enc, mfa_pending_enc = '', mfa_enabled = 1, updated_at = datetime('now')
		WHERE id = ? AND mfa_pending_enc <> ''`, userID)
	return err
}

// ClearMFA menghapus semua material MFA user (nonaktif total).
func (s *Store) ClearMFA(ctx context.Context, userID int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		UPDATE users SET mfa_secret_enc = '', mfa_pending_enc = '', mfa_enabled = 0, updated_at = datetime('now')
		WHERE id = ?`, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM mfa_recovery_codes WHERE user_id = ?`, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM mfa_challenges WHERE user_id = ?`, userID); err != nil {
		return err
	}
	return tx.Commit()
}

// ReplaceRecoveryCodes mengganti seluruh recovery code user dengan hash baru.
func (s *Store) ReplaceRecoveryCodes(ctx context.Context, userID int64, hashes []string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM mfa_recovery_codes WHERE user_id = ?`, userID); err != nil {
		return err
	}
	for _, h := range hashes {
		if _, err := tx.ExecContext(ctx, `INSERT INTO mfa_recovery_codes(user_id, code_hash) VALUES (?, ?)`, userID, h); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ConsumeRecoveryCode menandai satu recovery code terpakai; false bila tidak ada/tidak valid.
func (s *Store) ConsumeRecoveryCode(ctx context.Context, userID int64, codeHash string) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `
		UPDATE mfa_recovery_codes SET used_at = datetime('now')
		WHERE user_id = ? AND code_hash = ? AND used_at IS NULL`, userID, codeHash)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// --- Challenge login MFA ---

// MFAChallenge adalah satu tantangan login langkah-kedua yang belum selesai.
type MFAChallenge struct {
	ChallengeHash string
	UserID        int64
	ExpiresAt     string
	Attempts      int
}

// CreateMFAChallenge menyimpan tantangan baru (hash saja, bukan token mentah).
func (s *Store) CreateMFAChallenge(ctx context.Context, challengeHash string, userID int64, expiresAt time.Time) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO mfa_challenges(challenge_hash, user_id, expires_at) VALUES (?, ?, ?)`,
		challengeHash, userID, expiresAt.UTC().Format(time.RFC3339))
	return err
}

// GetMFAChallenge mengambil tantangan berdasarkan hash-nya.
func (s *Store) GetMFAChallenge(ctx context.Context, challengeHash string) (MFAChallenge, error) {
	var c MFAChallenge
	err := s.DB.QueryRowContext(ctx,
		`SELECT challenge_hash, user_id, expires_at, attempts FROM mfa_challenges WHERE challenge_hash = ?`, challengeHash).
		Scan(&c.ChallengeHash, &c.UserID, &c.ExpiresAt, &c.Attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return MFAChallenge{}, ErrNotFound
	}
	return c, err
}

// DeleteMFAChallenge menghapus tantangan (sukses / kedaluwarsa / terlalu banyak percobaan).
func (s *Store) DeleteMFAChallenge(ctx context.Context, challengeHash string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM mfa_challenges WHERE challenge_hash = ?`, challengeHash)
	return err
}

// IncrementMFAChallengeAttempts menambah penghitung percobaan; mengembalikan nilai baru.
func (s *Store) IncrementMFAChallengeAttempts(ctx context.Context, challengeHash string) (int, error) {
	if _, err := s.DB.ExecContext(ctx, `UPDATE mfa_challenges SET attempts = attempts + 1 WHERE challenge_hash = ?`, challengeHash); err != nil {
		return 0, err
	}
	c, err := s.GetMFAChallenge(ctx, challengeHash)
	if err != nil {
		return 0, err
	}
	return c.Attempts, nil
}
