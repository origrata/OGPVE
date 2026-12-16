package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"ogpve/internal/agent"
	"ogpve/internal/db"
)

var nodeHostnameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// nodeResponse adalah representasi node + status online turunan.
type nodeResponse struct {
	db.Node
	Online bool `json:"online"`
}

const nodeOnlineWindow = 90 * time.Second

func toNodeResponse(n db.Node) nodeResponse {
	online := false
	if t, err := time.Parse("2006-01-02 15:04:05", n.LastSeenAt); err == nil {
		online = time.Since(t.UTC()) <= nodeOnlineWindow
	}
	return nodeResponse{Node: n, Online: online}
}

// agentURLForNode menyelesaikan URL agent pemilik satu workload.
// nodeID kosong / node tak ditemukan -> agent lokal API (kompatibilitas single-node).
func (s *Server) agentURLForNode(ctx context.Context, nodeID string) string {
	if nodeID != "" && s.db != nil {
		if n, err := s.db.GetNode(ctx, nodeID); err == nil && n.AgentURL != "" {
			return n.AgentURL
		}
	}
	return s.agentURL
}

// vmNodeIDFor mengambil node_id satu VM ("" bila tak ditemukan).
func (s *Server) vmNodeIDFor(ctx context.Context, vmid int) string {
	if s.db == nil {
		return ""
	}
	if d, err := s.db.GetVM(ctx, vmid); err == nil {
		return d.VM.NodeID
	}
	return ""
}

// ctNodeIDFor mengambil node_id satu container ("" bila tak ditemukan).
func (s *Server) ctNodeIDFor(ctx context.Context, ctid int) string {
	if s.db == nil {
		return ""
	}
	if c, err := s.db.GetContainer(ctx, ctid); err == nil {
		return c.NodeID
	}
	return ""
}

// validateNodeRef memastikan nodeID kosong atau node terdaftar & aktif.
// Menulis respons error dan mengembalikan false bila tidak valid.
func (s *Server) validateNodeRef(w http.ResponseWriter, r *http.Request, nodeID string) bool {
	if nodeID == "" {
		return true
	}
	n, err := s.db.GetNode(r.Context(), nodeID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "bad_request", "node_id tidak ditemukan: "+nodeID)
		return false
	}
	if err != nil {
		s.logger.Error("ambil node gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca node")
		return false
	}
	if !n.Enabled {
		writeError(w, http.StatusBadRequest, "bad_request", "node '"+nodeID+"' sedang nonaktif")
		return false
	}
	return true
}

// storageNodeMismatch melaporkan apakah pool terikat node lain dari node tujuan.
func storageNodeMismatch(st db.Storage, nodeID string) bool {
	return st.NodeID != "" && st.NodeID != nodeID
}

func (s *Server) nodeOr404(w http.ResponseWriter, r *http.Request) (db.Node, bool) {
	hostname := r.PathValue("hostname")
	n, err := s.db.GetNode(r.Context(), hostname)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "node tidak ada")
		return db.Node{}, false
	}
	if err != nil {
		s.logger.Error("ambil node gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca node")
		return db.Node{}, false
	}
	return n, true
}

// handleListNodes: GET /api/v1/nodes
func (s *Server) handleListNodes(w http.ResponseWriter, r *http.Request) {
	nodes, err := s.db.ListNodes(r.Context())
	if err != nil {
		s.logger.Error("list node gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca daftar node")
		return
	}
	out := make([]nodeResponse, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, toNodeResponse(n))
	}
	writeJSON(w, http.StatusOK, map[string]any{"nodes": out})
}

// handleGetNode: GET /api/v1/nodes/{hostname}
func (s *Server) handleGetNode(w http.ResponseWriter, r *http.Request) {
	if n, ok := s.nodeOr404(w, r); ok {
		writeJSON(w, http.StatusOK, toNodeResponse(n))
	}
}

// handleCreateNode: POST /api/v1/nodes {hostname, agent_url} — daftarkan node
// (upsert: hostname yang sudah ada memperbarui URL-nya, flag enabled utuh).
func (s *Server) handleCreateNode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Hostname string `json:"hostname"`
		AgentURL string `json:"agent_url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	body.Hostname = strings.TrimSpace(body.Hostname)
	body.AgentURL = strings.TrimSpace(body.AgentURL)
	if !nodeHostnameRe.MatchString(body.Hostname) || len(body.Hostname) > 64 {
		writeError(w, http.StatusBadRequest, "bad_request", "hostname harus [A-Za-z0-9._-] diawali alfanumerik, maks 64 karakter")
		return
	}
	u, perr := url.Parse(body.AgentURL)
	if perr != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "agent_url harus http(s)://host yang valid")
		return
	}
	if err := s.db.UpsertNode(r.Context(), body.Hostname, body.AgentURL, ""); err != nil {
		s.logger.Error("daftar node gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal mendaftarkan node")
		return
	}
	n, err := s.db.GetNode(r.Context(), body.Hostname)
	if err != nil {
		s.logger.Error("ambil node gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca node")
		return
	}
	writeJSON(w, http.StatusCreated, toNodeResponse(n))
}

// handleUpdateNode: PUT /api/v1/nodes/{hostname} {enabled?, agent_url?}
func (s *Server) handleUpdateNode(w http.ResponseWriter, r *http.Request) {
	n, ok := s.nodeOr404(w, r)
	if !ok {
		return
	}
	var body struct {
		Enabled  *bool   `json:"enabled"`
		AgentURL *string `json:"agent_url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	if body.AgentURL != nil && strings.TrimSpace(*body.AgentURL) != "" {
		newURL := strings.TrimSpace(*body.AgentURL)
		u, perr := url.Parse(newURL)
		if perr != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			writeError(w, http.StatusBadRequest, "bad_request", "agent_url harus http(s)://host yang valid")
			return
		}
		if err := s.db.UpsertNode(r.Context(), n.Hostname, newURL, ""); err != nil {
			s.logger.Error("ubah URL node gagal", "error", err)
			writeError(w, http.StatusInternalServerError, "internal", "gagal mengubah node")
			return
		}
		updated, err := s.db.GetNode(r.Context(), n.Hostname)
		if err != nil {
			s.logger.Error("ambil node gagal", "error", err)
			writeError(w, http.StatusInternalServerError, "internal", "gagal mengubah node")
			return
		}
		n = updated
	}
	if body.Enabled != nil {
		updated, err := s.db.SetNodeEnabled(r.Context(), n.Hostname, *body.Enabled)
		if err != nil {
			s.logger.Error("ubah status node gagal", "error", err)
			writeError(w, http.StatusInternalServerError, "internal", "gagal mengubah node")
			return
		}
		n = updated
	}
	writeJSON(w, http.StatusOK, toNodeResponse(n))
}

// handleDeleteNode: DELETE /api/v1/nodes/{hostname} (409 bila masih ada workload)
func (s *Server) handleDeleteNode(w http.ResponseWriter, r *http.Request) {
	n, ok := s.nodeOr404(w, r)
	if !ok {
		return
	}
	count, err := s.db.CountWorkloadsOnNode(r.Context(), n.Hostname)
	if err == nil && count > 0 {
		writeError(w, http.StatusConflict, "node_in_use", "masih ada workload yang ditempatkan pada node ini")
		return
	}
	if err := s.db.DeleteNode(r.Context(), n.Hostname); err != nil {
		s.logger.Error("hapus node gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal menghapus node")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted"})
}

// handleRefreshNode: POST /api/v1/nodes/{hostname}/refresh — probe agent node
// tujuan, perbarui info + last_seen bila terjangkau.
func (s *Server) handleRefreshNode(w http.ResponseWriter, r *http.Request) {
	n, ok := s.nodeOr404(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	info, err := agent.NewClient(n.AgentURL).FetchNodeInfo(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, "agent_unavailable", "agent node '"+n.Hostname+"' tidak menjawab: "+err.Error())
		return
	}
	raw, _ := json.Marshal(info)
	_ = s.db.TouchNode(r.Context(), n.Hostname, string(raw))
	updated, err := s.db.GetNode(r.Context(), n.Hostname)
	if err != nil {
		updated = n
	}
	writeJSON(w, http.StatusOK, map[string]any{"node": toNodeResponse(updated), "info": info})
}

// handleNodeInventoryRefresh: POST /api/v1/nodes/{hostname}/tasks/inventory-refresh
func (s *Server) handleNodeInventoryRefresh(w http.ResponseWriter, r *http.Request) {
	n, ok := s.nodeOr404(w, r)
	if !ok {
		return
	}
	t, aerr := s.enqueueTaskNode(r.Context(), userIDFrom(r), "node.inventory.refresh", nil, "node:"+n.Hostname+":inventory", n.Hostname)
	if aerr != nil {
		writeError(w, aerr.status, aerr.code, aerr.message)
		return
	}
	writeJSON(w, http.StatusAccepted, t)
}
