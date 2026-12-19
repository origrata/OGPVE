// Binary ogpve-api: control plane OGPVE (REST/WebSocket API + UI ter-embed menyusul).
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"ogpve/internal/api"
	"ogpve/internal/auth"
	"ogpve/internal/config"
	"ogpve/internal/db"
	"ogpve/internal/webui"
)

// version disuntik CI saat rilis: -ldflags "-X main.version=v0.1.0"
var version = "dev"

func main() {
	defaults := config.APIDefaults()
	listen := flag.String("listen", defaults.Listen, "alamat dengar HTTP API (env OGPVE_API_LISTEN)")
	dbPath := flag.String("db", defaults.DBPath, "path file SQLite (env OGPVE_DB_PATH)")
	agentURL := flag.String("agent-url", defaults.AgentURL, "URL agent node lokal (env OGPVE_AGENT_URL)")
	adminUser := flag.String("admin-user", envOr("OGPVE_ADMIN_USERNAME", "admin"), "username admin pertama (env OGPVE_ADMIN_USERNAME)")
	adminPassword := flag.String("admin-password", os.Getenv("OGPVE_ADMIN_PASSWORD"), "password admin pertama; kosong = digenerate acak dan dicetak sekali di log (env OGPVE_ADMIN_PASSWORD)")
	showVersion := flag.Bool("version", false, "cetak versi lalu keluar")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	store, err := db.Open(*dbPath)
	if err != nil {
		logger.Error("buka database gagal", "path", *dbPath, "error", err)
		os.Exit(1)
	}
	defer store.Close()

	if err := seedAdmin(context.Background(), store, *adminUser, *adminPassword, logger); err != nil {
		logger.Error("seed admin gagal", "error", err)
		os.Exit(1)
	}

	srv := api.NewServer(store, *agentURL, logger, webui.Root())
	// Kunci enkripsi MFA (opt-in): tanpa kunci, enrollment MFA nonaktif (503),
	// login user tanpa MFA tetap berjalan normal. Kunci hilang = rahasia MFA
	// yang sudah aktif tidak bisa didekripsi — wajib dicadangkan bersama api.env.
	if keyB64 := os.Getenv("OGPVE_ENCRYPTION_KEY"); keyB64 != "" {
		key, err := auth.LoadEncryptionKey(keyB64)
		if err != nil {
			logger.Error("OGPVE_ENCRYPTION_KEY tidak valid", "error", err)
			os.Exit(1)
		}
		srv.SetMFAKey(key)
		logger.Info("kunci enkripsi MFA dimuat")
	} else {
		logger.Warn("OGPVE_ENCRYPTION_KEY kosong — enrollment MFA dinonaktifkan sampai kunci diset")
	}
	server := &http.Server{
		Addr:              *listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go srv.RunBackupScheduler(ctx)
	go srv.RunNotificationDispatcher(ctx)
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()

	logger.Info("ogpve-api mulai", "version", version, "listen", *listen, "db", *dbPath, "agent_url", *agentURL)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		logger.Error("api berhenti", "error", err)
		os.Exit(1)
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// seedAdmin membuat admin pertama bila belum ada user. Password acak (bila tidak
// diberikan lewat env/flag) dicetak sekali di log — itu satu-satunya jalur melihatnya.
func seedAdmin(ctx context.Context, store *db.Store, username, password string, logger *slog.Logger) error {
	created, generated, err := auth.SeedAdmin(ctx, store, username, password)
	if err != nil {
		return err
	}
	if created {
		if generated != "" {
			logger.Warn("admin awal dibuat dengan password acak — catat lalu ganti segera",
				"username", username, "password", generated)
		} else {
			logger.Info("admin awal dibuat dari env/flag", "username", username)
		}
	}
	return nil
}
