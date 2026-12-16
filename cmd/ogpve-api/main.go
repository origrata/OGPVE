// Binary ogpve-api: control plane OGPVE (REST/WebSocket API + UI ter-embed menyusul).
package main

import (
	"context"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"ogpve/internal/api"
	"ogpve/internal/config"
	"ogpve/internal/db"
)

func main() {
	defaults := config.APIDefaults()
	listen := flag.String("listen", defaults.Listen, "alamat dengar HTTP API (env OGPVE_API_LISTEN)")
	dbPath := flag.String("db", defaults.DBPath, "path file SQLite (env OGPVE_DB_PATH)")
	agentURL := flag.String("agent-url", defaults.AgentURL, "URL agent node lokal (env OGPVE_AGENT_URL)")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	store, err := db.Open(*dbPath)
	if err != nil {
		logger.Error("buka database gagal", "path", *dbPath, "error", err)
		os.Exit(1)
	}
	defer store.Close()

	server := &http.Server{
		Addr:              *listen,
		Handler:           api.NewServer(store, *agentURL, logger).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()

	logger.Info("ogpve-api mulai", "listen", *listen, "db", *dbPath, "agent_url", *agentURL)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		logger.Error("api berhenti", "error", err)
		os.Exit(1)
	}
}
