package api

import (
	"net/http"
	"strconv"

	"ogpve/internal/db"
)

// handleVMMetrics: GET /api/v1/vms/{vmid}/metrics?limit=120
// Mengembalikan {vmid, latest, points:[...]} urut waktu naik.
func (s *Server) handleVMMetrics(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	if _, ok := s.vmOr404(w, r, vmid); !ok {
		return
	}
	limit := 120
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	points, err := s.db.ListMetrics(r.Context(), vmid, limit)
	if err != nil {
		s.logger.Error("ambil metrics gagal", "vmid", vmid, "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca metrik")
		return
	}
	var latest *db.Metric
	if len(points) > 0 {
		latest = &points[len(points)-1]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"vmid":   vmid,
		"latest": latest,
		"points": points,
	})
}
