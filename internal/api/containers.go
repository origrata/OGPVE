package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"ogpve/internal/db"
)

var ctNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)

func parseCTID(w http.ResponseWriter, r *http.Request) (int, bool) {
	v, err := strconv.Atoi(r.PathValue("ctid"))
	if err != nil || v <= 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "ctid harus bilangan positif")
		return 0, false
	}
	return v, true
}

func (s *Server) containerOr404(w http.ResponseWriter, r *http.Request, ctid int) (db.Container, bool) {
	c, err := s.db.GetContainer(r.Context(), ctid)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "container tidak ada")
		return db.Container{}, false
	}
	if err != nil {
		s.logger.Error("ambil container gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca container")
		return db.Container{}, false
	}
	return c, true
}

// handleCreateContainer: POST /api/v1/containers -> 202 task ct.create
func (s *Server) handleCreateContainer(w http.ResponseWriter, r *http.Request) {
	var in db.NewContainer
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if !ctNameRe.MatchString(in.Name) || len(in.Name) > 32 {
		writeError(w, http.StatusBadRequest, "bad_request", "nama container harus [A-Za-z0-9-] diawali alfanumerik, maks 32 karakter")
		return
	}
	distro := in.Distro
	if distro == "" {
		distro = "ubuntu"
	}
	switch distro {
	case "ubuntu", "debian", "alpine":
	default:
		writeError(w, http.StatusBadRequest, "bad_request", "distro harus ubuntu|debian|alpine")
		return
	}
	in.Distro = distro
	if in.Cores < 0 || in.Cores > 128 {
		writeError(w, http.StatusBadRequest, "bad_request", "cores harus 0..128 (0 = tanpa batas eksplisit)")
		return
	}
	if in.MemoryMB < 0 || in.MemoryMB > 2097152 {
		writeError(w, http.StatusBadRequest, "bad_request", "memory_mb harus 0..2097152 (0 = tanpa batas)")
		return
	}
	if in.StorageID != nil && *in.StorageID > 0 {
		if _, err := s.db.GetStorage(r.Context(), *in.StorageID); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "storage_id tidak ditemukan")
			return
		}
	}
	existing, _ := s.db.ListContainers(r.Context())
	for _, c := range existing {
		if c.Name == in.Name {
			writeError(w, http.StatusConflict, "already_exists", "nama container sudah dipakai")
			return
		}
	}
	if user := currentUser(r); user != nil {
		uid := user.ID
		in.UserID = &uid
	}
	params, _ := json.Marshal(in)
	t, aerr := s.enqueueTask(r.Context(), userIDFrom(r), "ct.create", params, "ctname:"+in.Name)
	if aerr != nil {
		writeError(w, aerr.status, aerr.code, aerr.message)
		return
	}
	writeJSON(w, http.StatusAccepted, t)
}

// handleListContainers: GET /api/v1/containers
func (s *Server) handleListContainers(w http.ResponseWriter, r *http.Request) {
	list, err := s.db.ListContainers(r.Context())
	if err != nil {
		s.logger.Error("list container gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca container")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"containers": list})
}

// handleGetContainer: GET /api/v1/containers/{ctid}
func (s *Server) handleGetContainer(w http.ResponseWriter, r *http.Request) {
	ctid, ok := parseCTID(w, r)
	if !ok {
		return
	}
	if c, ok := s.containerOr404(w, r, ctid); ok {
		writeJSON(w, http.StatusOK, c)
	}
}

var ctActionMap = map[string]string{
	"start":    "ct.start",
	"stop":     "ct.stop",
	"shutdown": "ct.shutdown",
	"freeze":   "ct.freeze",
	"unfreeze": "ct.unfreeze",
}

// handleContainerAction: POST /api/v1/containers/{ctid}/actions/{action}
func (s *Server) handleContainerAction(w http.ResponseWriter, r *http.Request) {
	ctid, ok := parseCTID(w, r)
	if !ok {
		return
	}
	taskType, known := ctActionMap[r.PathValue("action")]
	if !known {
		writeError(w, http.StatusBadRequest, "bad_request", "aksi tidak dikenal: "+r.PathValue("action"))
		return
	}
	if _, ok := s.containerOr404(w, r, ctid); !ok {
		return
	}
	params, _ := json.Marshal(map[string]any{"ctid": ctid})
	t, aerr := s.enqueueTask(r.Context(), userIDFrom(r), taskType, params, "ct:"+strconv.Itoa(ctid))
	if aerr != nil {
		writeError(w, aerr.status, aerr.code, aerr.message)
		return
	}
	writeJSON(w, http.StatusAccepted, t)
}

// handleDestroyContainer: DELETE /api/v1/containers/{ctid} -> task ct.destroy (202)
func (s *Server) handleDestroyContainer(w http.ResponseWriter, r *http.Request) {
	ctid, ok := parseCTID(w, r)
	if !ok {
		return
	}
	if _, ok := s.containerOr404(w, r, ctid); !ok {
		return
	}
	params, _ := json.Marshal(map[string]any{"ctid": ctid})
	t, aerr := s.enqueueTask(r.Context(), userIDFrom(r), "ct.destroy", params, "ct:"+strconv.Itoa(ctid))
	if aerr != nil {
		writeError(w, aerr.status, aerr.code, aerr.message)
		return
	}
	writeJSON(w, http.StatusAccepted, t)
}

// handleContainerConsole: WS /api/v1/containers/{ctid}/console
func (s *Server) handleContainerConsole(w http.ResponseWriter, r *http.Request) {
	ctid, ok := parseCTID(w, r)
	if !ok {
		return
	}
	c, ok := s.containerOr404(w, r, ctid)
	if !ok {
		return
	}
	if c.Status != "running" {
		writeError(w, http.StatusConflict, "ct_not_running", "container tidak sedang berjalan")
		return
	}
	s.proxyWS(w, r, "/v1/containers/"+strconv.Itoa(ctid)+"/console", ctid)
}
