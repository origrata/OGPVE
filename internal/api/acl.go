package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"ogpve/internal/authz"
	"ogpve/internal/db"
)

type aclEntryResponse struct {
	db.ACLGrant
	Username string `json:"username"`
}

// handleListACL: GET /api/v1/acl
func (s *Server) handleListACL(w http.ResponseWriter, r *http.Request) {
	entries, err := s.db.ListACLGrants(r.Context())
	if err != nil {
		s.logger.Error("list ACL gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca ACL")
		return
	}
	names := map[int64]string{}
	if users, err := s.db.ListUsers(r.Context()); err == nil {
		for _, u := range users {
			names[u.ID] = u.Username
		}
	}
	groupNames := map[int64]string{}
	if groups, err := s.db.ListGroups(r.Context()); err == nil {
		for _, g := range groups {
			groupNames[g.ID] = "group:" + g.Name
		}
	}
	out := make([]aclEntryResponse, 0, len(entries))
	for _, e := range entries {
		label := names[e.SubjectID]
		if e.SubjectType == "group" {
			label = groupNames[e.SubjectID]
		}
		out = append(out, aclEntryResponse{ACLGrant: e, Username: label})
	}
	writeJSON(w, http.StatusOK, map[string]any{"acl": out})
}

// handleCreateACL: POST /api/v1/acl {subject_type?, subject_id, path, role}
func (s *Server) handleCreateACL(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SubjectType string `json:"subject_type,omitempty"`
		SubjectID   int64  `json:"subject_id"`
		Path        string `json:"path"`
		Role        string `json:"role"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	if body.SubjectType == "" {
		body.SubjectType = "user"
	}
	if body.SubjectType != "user" && body.SubjectType != "group" {
		writeError(w, http.StatusBadRequest, "bad_request", "subject_type harus 'user' atau 'group'")
		return
	}
	if !authz.ValidACLPath(body.Path) {
		writeError(w, http.StatusBadRequest, "bad_request", "path ACL tidak valid (harus diawali /, tanpa // atau trailing slash)")
		return
	}
	if !authz.ValidRole(body.Role) {
		writeError(w, http.StatusBadRequest, "bad_request", "role tidak dikenal: "+body.Role)
		return
	}
	if body.SubjectType == "group" {
		if _, err := s.db.GetGroup(r.Context(), body.SubjectID); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "subject_id (group) tidak ditemukan")
			return
		}
	} else if _, err := s.db.UserByID(r.Context(), body.SubjectID); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "subject_id tidak ditemukan")
		return
	}
	createdBy := userIDFrom(r)
	created, err := s.db.CreateACLGrant(r.Context(), db.ACLGrant{
		SubjectType: body.SubjectType, SubjectID: body.SubjectID,
		Path: body.Path, Role: body.Role, CreatedBy: createdBy,
	})
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			writeError(w, http.StatusConflict, "already_exists", "grant yang sama sudah ada")
			return
		}
		s.logger.Error("buat ACL gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membuat grant ACL")
		return
	}
	username := ""
	if created.SubjectType == "group" {
		if g, err := s.db.GetGroup(r.Context(), created.SubjectID); err == nil {
			username = "group:" + g.Name
		}
	} else if u, err := s.db.UserByID(r.Context(), created.SubjectID); err == nil {
		username = u.Username
	}
	writeJSON(w, http.StatusCreated, aclEntryResponse{ACLGrant: created, Username: username})
}

// handleDeleteACL: DELETE /api/v1/acl/{id}
func (s *Server) handleDeleteACL(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "id harus bilangan positif")
		return
	}
	if err := s.db.DeleteACLGrant(r.Context(), id); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "grant ACL tidak ada")
			return
		}
		s.logger.Error("hapus ACL gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal menghapus grant ACL")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted"})
}
