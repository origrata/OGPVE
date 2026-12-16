package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"

	"ogpve/internal/auth"
	"ogpve/internal/authz"
	"ogpve/internal/db"
)

var usernameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func hashPasswordOr400(w http.ResponseWriter, password string) (string, bool) {
	if len(password) < 8 {
		writeError(w, http.StatusBadRequest, "bad_request", "kata sandi minimal 8 karakter")
		return "", false
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "gagal memproses kata sandi")
		return "", false
	}
	return hash, true
}

// handleListUsers: GET /api/v1/users
func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.db.ListUsers(r.Context())
	if err != nil {
		s.logger.Error("list user gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca user")
		return
	}
	out := make([]db.PublicUser, 0, len(users))
	for _, u := range users {
		out = append(out, u.ToPublic())
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": out})
}

// handleCreateUser: POST /api/v1/users {username,password,role?}
func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	if !usernameRe.MatchString(body.Username) {
		writeError(w, http.StatusBadRequest, "bad_request", "username tidak valid")
		return
	}
	role := body.Role
	if role == "" {
		role = authz.RoleViewer
	}
	if !authz.ValidRole(role) {
		writeError(w, http.StatusBadRequest, "bad_request", "role tidak dikenal: "+role)
		return
	}
	if _, err := s.db.UserByUsername(r.Context(), body.Username); err == nil {
		writeError(w, http.StatusConflict, "already_exists", "username sudah dipakai")
		return
	}
	hash, ok := hashPasswordOr400(w, body.Password)
	if !ok {
		return
	}
	id, err := s.db.CreateUser(r.Context(), body.Username, hash, role)
	if err != nil {
		s.logger.Error("buat user gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membuat user")
		return
	}
	user, err := s.db.UserByID(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusCreated, map[string]any{"id": id, "username": body.Username, "role": role})
		return
	}
	writeJSON(w, http.StatusCreated, user.ToPublic())
}

func (s *Server) userTargetOr404(w http.ResponseWriter, r *http.Request) (db.UserRecord, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "id harus bilangan positif")
		return db.UserRecord{}, false
	}
	user, err := s.db.UserByID(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "user tidak ada")
		return db.UserRecord{}, false
	}
	if err != nil {
		s.logger.Error("ambil user gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca user")
		return db.UserRecord{}, false
	}
	return user, true
}

// handleUpdateUser: PUT /api/v1/users/{id} {role?, password?}
func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	target, ok := s.userTargetOr404(w, r)
	if !ok {
		return
	}
	var body struct {
		Role     *string `json:"role,omitempty"`
		Password *string `json:"password,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	me := currentUser(r)
	if body.Role != nil {
		if !authz.ValidRole(*body.Role) {
			writeError(w, http.StatusBadRequest, "bad_request", "role tidak dikenal: "+*body.Role)
			return
		}
		if me != nil && me.ID == target.ID && *body.Role != me.Role {
			writeError(w, http.StatusForbidden, "forbidden", "tidak bisa mengubah role sendiri")
			return
		}
		if target.Role == authz.RoleAdministrator && *body.Role != authz.RoleAdministrator {
			if n, err := s.db.CountUsersByRole(r.Context(), authz.RoleAdministrator); err == nil && n <= 1 {
				writeError(w, http.StatusConflict, "last_admin", "tidak bisa menurunkan satu-satunya administrator")
				return
			}
		}
		if err := s.db.UpdateUserRole(r.Context(), target.ID, *body.Role); err != nil {
			s.logger.Error("update role gagal", "error", err)
			writeError(w, http.StatusInternalServerError, "internal", "gagal mengubah role")
			return
		}
	}
	if body.Password != nil {
		hash, ok := hashPasswordOr400(w, *body.Password)
		if !ok {
			return
		}
		if err := s.db.UpdateUserPasswordHash(r.Context(), target.ID, hash); err != nil {
			s.logger.Error("update password gagal", "error", err)
			writeError(w, http.StatusInternalServerError, "internal", "gagal mengubah kata sandi")
			return
		}
	}
	updated, err := s.db.UserByID(r.Context(), target.ID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "updated"})
		return
	}
	writeJSON(w, http.StatusOK, updated.ToPublic())
}

// handleDeleteUser: DELETE /api/v1/users/{id}
func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	target, ok := s.userTargetOr404(w, r)
	if !ok {
		return
	}
	me := currentUser(r)
	if me != nil && me.ID == target.ID {
		writeError(w, http.StatusForbidden, "forbidden", "tidak bisa menghapus akun sendiri")
		return
	}
	if target.Role == authz.RoleAdministrator {
		if n, err := s.db.CountUsersByRole(r.Context(), authz.RoleAdministrator); err == nil && n <= 1 {
			writeError(w, http.StatusConflict, "last_admin", "tidak bisa menghapus satu-satunya administrator")
			return
		}
	}
	if err := s.db.DeleteUser(r.Context(), target.ID); err != nil {
		s.logger.Error("hapus user gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal menghapus user")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted"})
}

// handleListAudit: GET /api/v1/audit?limit=&offset=
func (s *Server) handleListAudit(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	entries, err := s.db.ListAudit(r.Context(), limit, offset)
	if err != nil {
		s.logger.Error("list audit gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca audit log")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"audit": entries})
}
