package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"ogpve/internal/auth"
	"ogpve/internal/authz"
	"ogpve/internal/db"
)

// Token API: kredensial otomasi per-user. Token mentah ("ogpve_...") hanya
// tampil sekali pada respons pembuatan; DB hanya menyimpan SHA-256 hash-nya.
// Token tunduk pada RBAC yang sama dengan sesi (privilege per endpoint).
// Membuat/mencabut token: hanya pemilik akun atau administrator (User.Modify).

const apiTokenPrefix = "ogpve_"

func (s *Server) authorizeTokenOwner(w http.ResponseWriter, r *http.Request, targetID int64) bool {
	me := currentUser(r)
	if me == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "login diperlukan")
		return false
	}
	if me.ID != targetID && !authz.Has(me.Role, authz.PrivUserModify) {
		writeError(w, http.StatusForbidden, "forbidden", "hanya pemilik akun atau administrator yang boleh mengelola token API")
		return false
	}
	return true
}

// handleCreateAPIToken: POST /api/v1/users/{id}/tokens {name, expires_in_days?}
func (s *Server) handleCreateAPIToken(w http.ResponseWriter, r *http.Request) {
	target, ok := s.userTargetOr404(w, r)
	if !ok {
		return
	}
	if !s.authorizeTokenOwner(w, r, target.ID) {
		return
	}
	var body struct {
		Name          string `json:"name"`
		ExpiresInDays *int   `json:"expires_in_days,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if body.Name == "" || len(body.Name) > 64 {
		writeError(w, http.StatusBadRequest, "bad_request", "nama token wajib diisi (maks 64 karakter)")
		return
	}
	var expiresAt *time.Time
	if body.ExpiresInDays != nil {
		if *body.ExpiresInDays <= 0 || *body.ExpiresInDays > 3650 {
			writeError(w, http.StatusBadRequest, "bad_request", "expires_in_days harus 1..3650")
			return
		}
		t := time.Now().AddDate(0, 0, *body.ExpiresInDays).UTC()
		expiresAt = &t
	}
	rawPart, err := auth.GenerateToken()
	if err != nil {
		s.logger.Error("buat token mentah gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membuat token")
		return
	}
	plaintext := apiTokenPrefix + rawPart
	rec, err := s.db.CreateAPIToken(r.Context(), target.ID, body.Name, auth.HashToken(plaintext), expiresAt)
	if err != nil {
		s.logger.Error("simpan token API gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal menyimpan token")
		return
	}
	if me := currentUser(r); me != nil {
		uid := me.ID
		s.audit(r.Context(), &uid, me.Username, "auth.token_create", target.Username+"/"+body.Name, "success", remoteIP(r))
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"id": rec.ID, "user_id": rec.UserID, "name": rec.Name,
		"token":      plaintext, // satu-satunya tempat token mentah muncul
		"expires_at": rec.ExpiresAt, "created_at": rec.CreatedAt,
	})
}

// handleListAPITokens: GET /api/v1/users/{id}/tokens
func (s *Server) handleListAPITokens(w http.ResponseWriter, r *http.Request) {
	target, ok := s.userTargetOr404(w, r)
	if !ok {
		return
	}
	if !s.authorizeTokenOwner(w, r, target.ID) {
		return
	}
	tokens, err := s.db.ListAPITokensByUser(r.Context(), target.ID)
	if err != nil {
		s.logger.Error("list token API gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca token")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": tokens})
}

// handleDeleteAPIToken: DELETE /api/v1/users/{id}/tokens/{tokenId}
func (s *Server) handleDeleteAPIToken(w http.ResponseWriter, r *http.Request) {
	target, ok := s.userTargetOr404(w, r)
	if !ok {
		return
	}
	if !s.authorizeTokenOwner(w, r, target.ID) {
		return
	}
	tokenID, err := strconv.ParseInt(r.PathValue("tokenId"), 10, 64)
	if err != nil || tokenID <= 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "tokenId harus bilangan positif")
		return
	}
	if err := s.db.DeleteAPITokenForUser(r.Context(), tokenID, target.ID); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "token tidak ada pada user ini")
			return
		}
		s.logger.Error("cabut token API gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal mencabut token")
		return
	}
	if me := currentUser(r); me != nil {
		uid := me.ID
		s.audit(r.Context(), &uid, me.Username, "auth.token_delete", target.Username+"/"+strconv.FormatInt(tokenID, 10), "success", remoteIP(r))
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted"})
}
