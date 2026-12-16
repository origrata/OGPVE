package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"ogpve/internal/auth"
	"ogpve/internal/authz"
	"ogpve/internal/db"
)

// MFA bersifat opt-in (keputusan produk): default semua user nonaktif.
// Enroll/confirm/disable hanya melalui aksi administrator (User.Modify),
// baik untuk dirinya sendiri maupun user lain. User biasa tidak bisa
// mengaktifkan atau menonaktifkan MFA-nya sendiri lewat API ini.

// SetMFAKey memasang kunci enkripsi AES untuk rahasia TOTP (dari env saat startup).
func (s *Server) SetMFAKey(key []byte) { s.mfaKey = key }

func (s *Server) mfaKeyOr503(w http.ResponseWriter) bool {
	if len(s.mfaKey) == 0 {
		writeError(w, http.StatusServiceUnavailable, "mfa_key_missing",
			"MFA belum bisa dipakai: OGPVE_ENCRYPTION_KEY belum dikonfigurasi di server")
		return false
	}
	return true
}

// createSessionCookie membuat sesi login dan memasang cookie (dipakai login & verifikasi MFA).
func (s *Server) createSessionCookie(w http.ResponseWriter, r *http.Request, user db.UserRecord) error {
	rawToken, err := auth.GenerateToken()
	if err != nil {
		return err
	}
	if err := s.db.CreateSession(r.Context(), auth.HashToken(rawToken), user.ID, time.Now().Add(sessionTTL)); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookie,
		Value:    rawToken,
		Path:     "/",
		MaxAge:   int(sessionTTL.Seconds()),
		HttpOnly: true,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
		SameSite: http.SameSiteLaxMode,
	})
	return nil
}

// handleMFAEnroll: POST /api/v1/users/{id}/mfa/enroll (User.Modify)
// Membuat secret pending dan mengembalikan URI otpauth untuk dipindai/diketik
// ke aplikasi authenticator. MFA BELUM aktif sampai dikonfirmasi kode TOTP.
func (s *Server) handleMFAEnroll(w http.ResponseWriter, r *http.Request) {
	target, ok := s.userTargetOr404(w, r)
	if !ok {
		return
	}
	if target.MFAEnabled {
		writeError(w, http.StatusConflict, "already_enabled", "MFA user ini sudah aktif")
		return
	}
	if !s.mfaKeyOr503(w) {
		return
	}
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		s.logger.Error("buat secret MFA gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membuat secret MFA")
		return
	}
	enc, err := auth.EncryptSecret(s.mfaKey, secret)
	if err != nil {
		s.logger.Error("enkripsi secret MFA gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membuat secret MFA")
		return
	}
	if err := s.db.SetMFAPending(r.Context(), target.ID, enc); err != nil {
		s.logger.Error("simpan pending MFA gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal memulai enrollment MFA")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user_id":       target.ID,
		"otpauth_uri":   auth.OTPAuthURI(secret, "OGPVE", target.Username),
		"secret_base32": secret,
		"pending":       true,
	})
}

// handleMFAConfirm: POST /api/v1/users/{id}/mfa/confirm {code}
// Hanya pemilik akun atau administrator yang boleh mengkonfirmasi.
func (s *Server) handleMFAConfirm(w http.ResponseWriter, r *http.Request) {
	target, ok := s.userTargetOr404(w, r)
	if !ok {
		return
	}
	me := currentUser(r)
	if me == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "login diperlukan")
		return
	}
	if me.ID != target.ID && me.Role != authz.RoleAdministrator {
		writeError(w, http.StatusForbidden, "forbidden", "hanya pemilik akun atau administrator yang boleh mengonfirmasi MFA")
		return
	}
	if target.MFAEnabled {
		writeError(w, http.StatusConflict, "already_enabled", "MFA user ini sudah aktif")
		return
	}
	if target.MFAPendingEnc == "" {
		writeError(w, http.StatusConflict, "no_enrollment", "belum ada enrollment MFA yang menunggu konfirmasi")
		return
	}
	if !s.mfaKeyOr503(w) {
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	secret, err := auth.DecryptSecret(s.mfaKey, target.MFAPendingEnc)
	if err != nil {
		s.logger.Error("dekripsi secret pending MFA gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "secret MFA rusak atau kunci enkripsi berubah")
		return
	}
	uid := me.ID
	if !auth.ValidateTOTP(secret, body.Code, time.Now()) {
		s.audit(r.Context(), &uid, me.Username, "auth.mfa_enable", target.Username, "failure", remoteIP(r))
		writeError(w, http.StatusUnauthorized, "invalid_code", "kode TOTP tidak valid")
		return
	}
	if err := s.db.ActivateMFA(r.Context(), target.ID); err != nil {
		s.logger.Error("aktivasi MFA gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal mengaktifkan MFA")
		return
	}
	codes, err := auth.GenerateRecoveryCodes(8)
	if err != nil {
		s.logger.Error("buat recovery code gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "MFA aktif tetapi recovery code gagal dibuat")
		return
	}
	hashes := make([]string, len(codes))
	for i, c := range codes {
		hashes[i] = auth.HashRecoveryCode(c)
	}
	if err := s.db.ReplaceRecoveryCodes(r.Context(), target.ID, hashes); err != nil {
		s.logger.Error("simpan recovery code gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "MFA aktif tetapi recovery code gagal disimpan")
		return
	}
	s.audit(r.Context(), &uid, me.Username, "auth.mfa_enable", target.Username, "success", remoteIP(r))
	writeJSON(w, http.StatusOK, map[string]any{
		"mfa_enabled":    true,
		"recovery_codes": codes, // hanya ditampilkan sekali pada respons ini
	})
}

// handleMFADisable: DELETE /api/v1/users/{id}/mfa (User.Modify)
func (s *Server) handleMFADisable(w http.ResponseWriter, r *http.Request) {
	target, ok := s.userTargetOr404(w, r)
	if !ok {
		return
	}
	if err := s.db.ClearMFA(r.Context(), target.ID); err != nil {
		s.logger.Error("nonaktifkan MFA gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal menonaktifkan MFA")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mfa_enabled": false})
}

const mfaChallengeTTL = 5 * time.Minute
const mfaMaxAttempts = 5

// handleMFAVerify: POST /api/v1/auth/mfa/verify {challenge_id, code}
// Langkah kedua login untuk user yang MFA-nya aktif. Code boleh TOTP atau
// satu recovery code sekali pakai.
func (s *Server) handleMFAVerify(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		writeError(w, http.StatusServiceUnavailable, "db_unavailable", "database tidak tersedia")
		return
	}
	var body struct {
		ChallengeID string `json:"challenge_id"`
		Code        string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil || body.ChallengeID == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "challenge_id dan code wajib diisi")
		return
	}
	challengeHash := auth.HashToken(body.ChallengeID)
	ch, err := s.db.GetMFAChallenge(r.Context(), challengeHash)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "invalid_challenge", "tantangan MFA tidak valid atau kedaluwarsa")
		return
	}
	if err != nil {
		s.logger.Error("ambil challenge MFA gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal memverifikasi MFA")
		return
	}
	expires, _ := time.Parse(time.RFC3339, ch.ExpiresAt)
	if time.Now().After(expires) {
		_ = s.db.DeleteMFAChallenge(r.Context(), challengeHash)
		writeError(w, http.StatusUnauthorized, "invalid_challenge", "tantangan MFA tidak valid atau kedaluwarsa")
		return
	}
	user, err := s.db.UserByID(r.Context(), ch.UserID)
	if err != nil {
		_ = s.db.DeleteMFAChallenge(r.Context(), challengeHash)
		writeError(w, http.StatusUnauthorized, "invalid_challenge", "tantangan MFA tidak valid atau kedaluwarsa")
		return
	}
	if !s.mfaKeyOr503(w) {
		return
	}
	valid := false
	if user.MFAEnabled && user.MFASecretEnc != "" {
		if secret, derr := auth.DecryptSecret(s.mfaKey, user.MFASecretEnc); derr == nil {
			valid = auth.ValidateTOTP(secret, body.Code, time.Now())
		}
	}
	if !valid {
		if used, uerr := s.db.ConsumeRecoveryCode(r.Context(), user.ID, auth.HashRecoveryCode(body.Code)); uerr == nil && used {
			valid = true
		}
	}
	if !valid {
		attempts, _ := s.db.IncrementMFAChallengeAttempts(r.Context(), challengeHash)
		if attempts >= mfaMaxAttempts {
			_ = s.db.DeleteMFAChallenge(r.Context(), challengeHash)
		}
		uid := user.ID
		s.audit(r.Context(), &uid, user.Username, "auth.login", user.Username, "failure", remoteIP(r))
		writeError(w, http.StatusUnauthorized, "invalid_code", "kode MFA tidak valid")
		return
	}
	_ = s.db.DeleteMFAChallenge(r.Context(), challengeHash)
	if err := s.createSessionCookie(w, r, user); err != nil {
		s.logger.Error("buat sesi sesudah MFA gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membuat sesi")
		return
	}
	uid := user.ID
	s.audit(r.Context(), &uid, user.Username, "auth.login", user.Username, "success", remoteIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"user": user.ToPublic()})
}
