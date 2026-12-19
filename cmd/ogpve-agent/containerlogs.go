package main

import (
	"net/http"
	"strconv"

	"ogpve/internal/db"
	"ogpve/internal/dockdrv"
)

// containerLogsHandler: GET /v1/containers/{ctid}/logs?tail=N (docker saja).
func containerLogsHandler(store *db.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctid, err := strconv.Atoi(r.PathValue("ctid"))
		if err != nil || ctid <= 0 {
			http.Error(w, "ctid tidak valid", http.StatusBadRequest)
			return
		}
		ct, err := store.GetContainer(r.Context(), ctid)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "container tidak ada"})
			return
		}
		if ct.Runtime != "docker" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "logs hanya untuk runtime docker"})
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
		target := ct.RuntimeID
		if target == "" {
			target = "ogpve-" + strconv.Itoa(ctid)
		}
		logs, err := dockdrv.NewClient("").Logs(r.Context(), target, tail)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gagal membaca logs: " + err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
	}
}
