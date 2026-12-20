package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"ogpve/internal/db"
	"ogpve/internal/dockdrv"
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
	runtime := in.Runtime
	if runtime == "" {
		runtime = "lxc"
	}
	switch runtime {
	case "lxc", "docker":
	default:
		writeError(w, http.StatusBadRequest, "bad_request", "runtime harus lxc|docker")
		return
	}
	in.Runtime = runtime
	if runtime == "docker" {
		if err := validateDockerCreate(&in); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
	} else {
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
	}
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
	if !s.validateNodeRef(w, r, in.NodeID) {
		return
	}
	if in.StorageID != nil && *in.StorageID > 0 {
		st, err := s.db.GetStorage(r.Context(), *in.StorageID)
		if err == nil && storageNodeMismatch(st, in.NodeID) {
			writeError(w, http.StatusBadRequest, "storage_node_mismatch",
				"storage terikat node '"+st.NodeID+"' tetapi container memilih node '"+in.NodeID+"'")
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
	t, aerr := s.enqueueTaskNode(r.Context(), userIDFrom(r), "ct.create", params, "ctname:"+in.Name, in.NodeID)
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

func (s *Server) enqueueCTTask(w http.ResponseWriter, r *http.Request, ctid int, taskType string, params map[string]any) {
	rawParams, _ := json.Marshal(params)
	t, aerr := s.enqueueTask(r.Context(), userIDFrom(r), taskType, rawParams, "ct:"+strconv.Itoa(ctid))
	if aerr != nil {
		writeError(w, aerr.status, aerr.code, aerr.message)
		return
	}
	writeJSON(w, http.StatusAccepted, t)
}

// handleCreateCTSnapshot: POST /api/v1/containers/{ctid}/snapshots {name, description?}
func (s *Server) handleCreateCTSnapshot(w http.ResponseWriter, r *http.Request) {
	ctid, ok := parseCTID(w, r)
	if !ok {
		return
	}
	ct, ok := s.containerOr404(w, r, ctid)
	if !ok {
		return
	}
	if ct.Runtime == "docker" {
		writeError(w, http.StatusBadRequest, "bad_request", "snapshot tidak didukung untuk runtime docker")
		return
	}
	var body struct {
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	if !storageNameRe.MatchString(body.Name) {
		writeError(w, http.StatusBadRequest, "bad_request", "nama snapshot harus [A-Za-z0-9_-] dan diawali alfanumerik")
		return
	}
	if _, err := s.db.GetCTSnapshot(r.Context(), ctid, body.Name); err == nil {
		writeError(w, http.StatusConflict, "already_exists", "nama snapshot sudah dipakai pada container ini")
		return
	}
	s.enqueueCTTask(w, r, ctid, "ct.snapshot.create", map[string]any{
		"ctid": ctid, "name": body.Name, "description": body.Description,
	})
}

// handleListCTSnapshots: GET /api/v1/containers/{ctid}/snapshots
func (s *Server) handleListCTSnapshots(w http.ResponseWriter, r *http.Request) {
	ctid, ok := parseCTID(w, r)
	if !ok {
		return
	}
	if _, ok := s.containerOr404(w, r, ctid); !ok {
		return
	}
	snaps, err := s.db.ListCTSnapshots(r.Context(), ctid)
	if err != nil {
		s.logger.Error("list snapshot container gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca snapshot container")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"snapshots": snaps})
}

func (s *Server) loadCTSnapshot(w http.ResponseWriter, r *http.Request, ctid int) (db.CTSnapshot, bool) {
	snap, err := s.db.GetCTSnapshot(r.Context(), ctid, r.PathValue("snapName"))
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "snapshot tidak ada")
		return db.CTSnapshot{}, false
	}
	if err != nil {
		s.logger.Error("ambil snapshot container gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca snapshot container")
		return db.CTSnapshot{}, false
	}
	return snap, true
}

// handleRollbackCTSnapshot: POST /api/v1/containers/{ctid}/snapshots/{snapName}/rollback
func (s *Server) handleRollbackCTSnapshot(w http.ResponseWriter, r *http.Request) {
	ctid, ok := parseCTID(w, r)
	if !ok {
		return
	}
	if _, ok := s.containerOr404(w, r, ctid); !ok {
		return
	}
	snap, ok := s.loadCTSnapshot(w, r, ctid)
	if !ok {
		return
	}
	s.enqueueCTTask(w, r, ctid, "ct.snapshot.rollback", map[string]any{"ctid": ctid, "name": snap.Name})
}

// handleDeleteCTSnapshot: DELETE /api/v1/containers/{ctid}/snapshots/{snapName} (asinkron via task)
func (s *Server) handleDeleteCTSnapshot(w http.ResponseWriter, r *http.Request) {
	ctid, ok := parseCTID(w, r)
	if !ok {
		return
	}
	if _, ok := s.containerOr404(w, r, ctid); !ok {
		return
	}
	snap, ok := s.loadCTSnapshot(w, r, ctid)
	if !ok {
		return
	}
	s.enqueueCTTask(w, r, ctid, "ct.snapshot.delete", map[string]any{"ctid": ctid, "name": snap.Name})
}

// handleCloneContainer: POST /api/v1/containers/{ctid}/clone {name, target_storage_id?, node_id?}
func (s *Server) handleCloneContainer(w http.ResponseWriter, r *http.Request) {
	ctid, ok := parseCTID(w, r)
	if !ok {
		return
	}
	ct, ok := s.containerOr404(w, r, ctid)
	if !ok {
		return
	}
	if ct.Runtime == "docker" {
		writeError(w, http.StatusBadRequest, "bad_request", "clone tidak didukung untuk runtime docker")
		return
	}
	var body struct {
		Name            string `json:"name"`
		TargetStorageID int64  `json:"target_storage_id,omitempty"`
		NodeID          string `json:"node_id,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if !ctNameRe.MatchString(body.Name) || len(body.Name) > 32 {
		writeError(w, http.StatusBadRequest, "bad_request", "nama container clone harus [A-Za-z0-9-] diawali alfanumerik, maks 32 karakter")
		return
	}
	if !s.validateNodeRef(w, r, body.NodeID) {
		return
	}
	if body.TargetStorageID > 0 {
		st, err := s.db.GetStorage(r.Context(), body.TargetStorageID)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "target_storage_id tidak ditemukan")
			return
		}
		if storageNodeMismatch(st, body.NodeID) {
			writeError(w, http.StatusBadRequest, "storage_node_mismatch",
				"target storage '"+st.Name+"' tidak sesuai dengan node "+body.NodeID)
			return
		}
	}
	existing, err := s.db.ListContainers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca container")
		return
	}
	for _, c := range existing {
		if c.Name == body.Name {
			writeError(w, http.StatusConflict, "already_exists", "nama container sudah dipakai")
			return
		}
	}
	nodeID := body.NodeID
	if nodeID == "" {
		nodeID = s.ctNodeIDFor(r.Context(), ctid)
	}
	rawParams, _ := json.Marshal(map[string]any{
		"ctid": ctid, "name": body.Name, "target_storage_id": body.TargetStorageID,
		"node_id": body.NodeID,
	})
	t, aerr := s.enqueueTaskNode(r.Context(), userIDFrom(r), "ct.clone", rawParams, "ct:"+strconv.Itoa(ctid), nodeID)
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
	s.proxyWS(w, r, "/v1/containers/"+strconv.Itoa(ctid)+"/console", ctid, s.ctNodeIDFor(r.Context(), ctid))
}

// validateDockerCreate memvalidasi field docker pada input buat container.
func validateDockerCreate(in *db.NewContainer) error {
	image := strings.TrimSpace(in.DockerImage)
	if image == "" || len(image) > 255 || !dockerImageRe.MatchString(image) {
		return errors.New("docker_image wajib dan hanya boleh huruf/angka dan karakter ._-/:@")
	}
	for _, line := range strings.Split(in.DockerEnv, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		eq := strings.Index(line, "=")
		if eq <= 0 || !dockerEnvKeyRe.MatchString(line[:eq]) {
			return errors.New("docker_env harus baris KEY=VALUE dengan KEY valid")
		}
	}
	if strings.TrimSpace(in.DockerCommand) != "" {
		var cmd []string
		if err := json.Unmarshal([]byte(in.DockerCommand), &cmd); err != nil {
			return errors.New("docker_command harus array JSON string")
		}
	}
	if _, err := dockdrv.ParsePorts(in.DockerPorts); err != nil {
		return err
	}
	if _, err := dockdrv.ParseVolumes(in.DockerVolumes); err != nil {
		return err
	}
	switch in.DockerRestart {
	case "", "no", "always", "unless-stopped", "on-failure":
	default:
		return errors.New("docker_restart harus no|always|unless-stopped|on-failure")
	}
	return nil
}

var dockerImageRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._\-/:@]*$`)
var dockerEnvKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// handleContainerLogs: GET /api/v1/containers/{ctid}/logs?tail=N (docker saja)
func (s *Server) handleContainerLogs(w http.ResponseWriter, r *http.Request) {
	ctid, ok := parseCTID(w, r)
	if !ok {
		return
	}
	c, ok := s.containerOr404(w, r, ctid)
	if !ok {
		return
	}
	if c.Runtime != "docker" {
		writeError(w, http.StatusBadRequest, "bad_request", "logs hanya tersedia untuk runtime docker")
		return
	}
	tail := 200
	if v := r.URL.Query().Get("tail"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			tail = n
		}
	}
	if tail > 5000 {
		tail = 5000
	}
	base := s.agentURL
	if c.NodeID != "" {
		base = s.agentURLForNode(r.Context(), c.NodeID)
	}
	u := fmt.Sprintf("%s/v1/containers/%d/logs?tail=%d", base, ctid, tail)
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Get(u)
	if err != nil {
		writeError(w, http.StatusBadGateway, "agent_unavailable", "gagal menghubungi agent: "+err.Error())
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		writeError(w, http.StatusBadGateway, "agent_error", "agent gagal membaca logs: "+strings.TrimSpace(string(body)))
		return
	}
	var out struct {
		Logs string `json:"logs"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		writeError(w, http.StatusBadGateway, "agent_error", "respons logs agent tidak valid")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": out.Logs})
}
