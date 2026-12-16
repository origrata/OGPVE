// Binary ogpve-agent: berjalan di tiap node, menyediakan info node read-only
// untuk ogpve-api. Operasi mutasi hypervisor menyusul di Fase 1 (M5).
package main

import (
	"context"
	"encoding/json"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"ogpve/internal/config"
	"ogpve/internal/nodeinfo"
)

func main() {
	defaults := config.AgentDefaults()
	listen := flag.String("listen", defaults.Listen, "alamat dengar HTTP agent (env OGPVE_AGENT_LISTEN)")
	scopeFile := flag.String("scope-file", defaults.ScopeFile, "file daftar paket CVE untuk versi terpasang (env OGPVE_CVE_SCOPE)")
	diskPath := flag.String("disk-path", defaults.DiskPath, "path filesystem yang dilaporkan (env OGPVE_DISK_PATH)")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	opts := nodeinfo.Options{DiskPath: *diskPath, ScopeFile: *scopeFile}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "component": "ogpve-agent"})
	})
	mux.HandleFunc("GET /v1/node/info", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, nodeinfo.Collect(opts))
	})

	server := &http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()

	logger.Info("ogpve-agent mulai", "listen", *listen, "scope_file", *scopeFile)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		logger.Error("agent berhenti", "error", err)
		os.Exit(1)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
