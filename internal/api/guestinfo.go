package api

import (
	"errors"
	"net/http"

	"ogpve/internal/db"
)

// handleGuestInfo: GET /api/v1/vms/{vmid}/guest-info
// Mengembalikan cache guest-agent terakhir (available=false bila belum pernah terisi).
func (s *Server) handleGuestInfo(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	if _, ok := s.vmOr404(w, r, vmid); !ok {
		return
	}
	info, err := s.db.GetGuestInfo(r.Context(), vmid)
	if errors.Is(err, db.ErrNotFound) {
		writeJSON(w, http.StatusOK, map[string]any{
			"vmid": vmid, "available": false, "hostname": "", "os_name": "",
			"interfaces": []db.GuestInterface{}, "updated_at": nil,
		})
		return
	}
	if err != nil {
		s.logger.Error("ambil guest info gagal", "vmid", vmid, "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca info guest")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"vmid": info.VMID, "available": true, "hostname": info.Hostname,
		"os_name": info.OSName, "interfaces": info.Interfaces, "updated_at": info.UpdatedAt,
	})
}
