package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"

	"ogpve/internal/hostnet"
)

// Handler konfigurasi bridge host dari UI (spec network-bridge-ui).
// Mutasi selalu lewat task agent (202), dijaga privilege Network.Modify
// di routing. Endpoint khusus (bukan POST /tasks generik) agar validasi
// nama bridge dan guard pemakaian VM berjalan sebelum antrean.

type createNetworkBridgeRequest struct {
	Name      string `json:"name"`
	Port      string `json:"port"`
	VLANAware bool   `json:"vlan_aware"`
}

type networkBridgeParams struct {
	Name      string `json:"name"`
	Port      string `json:"port,omitempty"`
	VLANAware bool   `json:"vlan_aware,omitempty"`
}

var safeIfaceRe = regexp.MustCompile(`^[A-Za-z0-9_.\-]+$`)

func validPortName(port string) bool {
	return len(port) >= 1 && len(port) <= 15 && port != "." && port != ".." && safeIfaceRe.MatchString(port)
}

// handleCreateNetworkBridge: POST /api/v1/networks/bridges -> 202 task.
func (s *Server) handleCreateNetworkBridge(w http.ResponseWriter, r *http.Request) {
	var req createNetworkBridgeRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	if !hostnet.ValidBridgeName(req.Name) {
		writeError(w, http.StatusBadRequest, "bad_request", "name harus berbentuk vmbr<angka> (mis. vmbr1)")
		return
	}
	if !validPortName(req.Port) {
		writeError(w, http.StatusBadRequest, "bad_request", "port tidak valid")
		return
	}
	params, _ := json.Marshal(networkBridgeParams{Name: req.Name, Port: req.Port, VLANAware: req.VLANAware})
	hostname, _ := os.Hostname()
	t, aerr := s.enqueueTaskNode(r.Context(), userIDFrom(r), "network.bridge.create", params, "network:"+req.Name, hostname)
	if aerr != nil {
		writeError(w, aerr.status, aerr.code, aerr.message)
		return
	}
	writeJSON(w, http.StatusAccepted, t)
}

// handleDeleteNetworkBridge: DELETE /api/v1/networks/bridges/{name} -> 202 task.
// Menolak 409 bila VM masih memakai bridge itu (dicek di API dari DB);
// agent memeriksa ulang kondisi host saat task berjalan.
func (s *Server) handleDeleteNetworkBridge(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !hostnet.ValidBridgeName(name) {
		writeError(w, http.StatusBadRequest, "bad_request", "name harus berbentuk vmbr<angka> (mis. vmbr1)")
		return
	}
	if s.db != nil {
		usage, err := s.db.ListVMNICUsage(r.Context())
		if err == nil {
			var inUse []string
			for _, u := range usage {
				if u.Bridge == name {
					inUse = append(inUse, fmt.Sprintf("%d (%s)", u.VMID, u.Name))
				}
			}
			if len(inUse) > 0 {
				writeError(w, http.StatusConflict, "bridge_in_use",
					fmt.Sprintf("bridge %s masih dipakai VM: %s", name, strings.Join(inUse, ", ")))
				return
			}
		} else {
			s.logger.Warn("cek pemakaian bridge untuk delete gagal", "bridge", name, "error", err)
		}
	}
	params, _ := json.Marshal(networkBridgeParams{Name: name})
	hostname, _ := os.Hostname()
	t, aerr := s.enqueueTaskNode(r.Context(), userIDFrom(r), "network.bridge.delete", params, "network:"+name, hostname)
	if aerr != nil {
		writeError(w, aerr.status, aerr.code, aerr.message)
		return
	}
	writeJSON(w, http.StatusAccepted, t)
}
