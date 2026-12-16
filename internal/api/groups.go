package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"ogpve/internal/db"
)

type groupResponse struct {
	ID        int64           `json:"id"`
	Name      string          `json:"name"`
	Members   []db.PublicUser `json:"members"`
	CreatedAt string          `json:"created_at"`
}

func (s *Server) groupOr404(w http.ResponseWriter, r *http.Request) (db.Group, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "id harus bilangan positif")
		return db.Group{}, false
	}
	g, err := s.db.GetGroup(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "group tidak ada")
		return db.Group{}, false
	}
	if err != nil {
		s.logger.Error("ambil group gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca group")
		return db.Group{}, false
	}
	return g, true
}

func (s *Server) groupResponse(ctx context.Context, g db.Group) groupResponse {
	members, err := s.db.ListGroupMembers(ctx, g.ID)
	out := groupResponse{ID: g.ID, Name: g.Name, CreatedAt: g.CreatedAt, Members: []db.PublicUser{}}
	if err == nil {
		for _, m := range members {
			out.Members = append(out.Members, m.ToPublic())
		}
	}
	return out
}

// handleListGroups: GET /api/v1/groups
func (s *Server) handleListGroups(w http.ResponseWriter, r *http.Request) {
	groups, err := s.db.ListGroups(r.Context())
	if err != nil {
		s.logger.Error("list group gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca group")
		return
	}
	out := make([]groupResponse, 0, len(groups))
	for _, g := range groups {
		out = append(out, s.groupResponse(r.Context(), g))
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": out})
}

// handleCreateGroup: POST /api/v1/groups {name}
func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if !usernameRe.MatchString(body.Name) {
		writeError(w, http.StatusBadRequest, "bad_request", "nama group harus [A-Za-z0-9._-] diawali alfanumerik")
		return
	}
	created, err := s.db.CreateGroup(r.Context(), body.Name)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			writeError(w, http.StatusConflict, "already_exists", "nama group sudah dipakai")
			return
		}
		s.logger.Error("buat group gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membuat group")
		return
	}
	writeJSON(w, http.StatusCreated, s.groupResponse(r.Context(), created))
}

// handleDeleteGroup: DELETE /api/v1/groups/{id}
func (s *Server) handleDeleteGroup(w http.ResponseWriter, r *http.Request) {
	g, ok := s.groupOr404(w, r)
	if !ok {
		return
	}
	if err := s.db.DeleteGroup(r.Context(), g.ID); err != nil {
		s.logger.Error("hapus group gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal menghapus group")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted"})
}

// handleAddGroupMember: POST /api/v1/groups/{id}/members {user_id}
func (s *Server) handleAddGroupMember(w http.ResponseWriter, r *http.Request) {
	g, ok := s.groupOr404(w, r)
	if !ok {
		return
	}
	var body struct {
		UserID int64 `json:"user_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil || body.UserID <= 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "user_id wajib diisi")
		return
	}
	if _, err := s.db.UserByID(r.Context(), body.UserID); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "user_id tidak ditemukan")
		return
	}
	if err := s.db.AddGroupMember(r.Context(), g.ID, body.UserID); err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			writeError(w, http.StatusConflict, "already_member", "user sudah menjadi anggota group ini")
			return
		}
		s.logger.Error("tambah anggota group gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal menambah anggota")
		return
	}
	writeJSON(w, http.StatusCreated, s.groupResponse(r.Context(), g))
}

// handleRemoveGroupMember: DELETE /api/v1/groups/{id}/members/{userId}
func (s *Server) handleRemoveGroupMember(w http.ResponseWriter, r *http.Request) {
	g, ok := s.groupOr404(w, r)
	if !ok {
		return
	}
	userID, err := strconv.ParseInt(r.PathValue("userId"), 10, 64)
	if err != nil || userID <= 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "userId harus bilangan positif")
		return
	}
	if err := s.db.RemoveGroupMember(r.Context(), g.ID, userID); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "user bukan anggota group ini")
			return
		}
		s.logger.Error("keluarkan anggota group gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal mengeluarkan anggota")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "removed"})
}
