// Binary ogpve-agent: berjalan di tiap node. Menyediakan info node read-only,
// dan menjalankan task worker (M3) yang mengeksekusi pekerjaan dari DB bersama
// (single-node: file SQLite yang sama dengan API; cluster menyusul, pondasi §9).
// Operasi mutasi hypervisor menyusul di Fase 1 (M5).
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"ogpve/internal/config"
	"ogpve/internal/db"
	"ogpve/internal/hostnet"
	"ogpve/internal/hypervisor"
	"ogpve/internal/lxcdrv"
	"ogpve/internal/nodeinfo"
	"ogpve/internal/task"
)

// version disuntik CI saat rilis: -ldflags "-X main.version=v0.1.0"
var version = "dev"

func main() {
	defaults := config.AgentDefaults()
	listen := flag.String("listen", defaults.Listen, "alamat dengar HTTP agent (env OGPVE_AGENT_LISTEN)")
	scopeFile := flag.String("scope-file", defaults.ScopeFile, "file daftar paket CVE untuk versi terpasang (env OGPVE_CVE_SCOPE)")
	diskPath := flag.String("disk-path", defaults.DiskPath, "path filesystem yang dilaporkan (env OGPVE_DISK_PATH)")
	dbPath := flag.String("db", envOr("OGPVE_DB_PATH", "data/ogpve.db"), "path SQLite bersama untuk antrian task (env OGPVE_DB_PATH)")
	runDir := flag.String("run-dir", envOr("OGPVE_QEMU_RUN_DIR", "/run/ogpve/qemu"), "folder pidfile/socket QMP/log qemu (env OGPVE_QEMU_RUN_DIR)")
	ovmfCode := flag.String("ovmf-code", envOr("OGPVE_OVMF_CODE", ""), "path OVMF_CODE.fd (kosong = kandidat distro)")
	ovmfVars := flag.String("ovmf-vars", envOr("OGPVE_OVMF_VARS", ""), "path template OVMF_VARS.fd (kosong = kandidat distro)")
	showVersion := flag.Bool("version", false, "cetak versi lalu keluar")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	opts := nodeinfo.Options{DiskPath: *diskPath, ScopeFile: *scopeFile}

	store, err := db.Open(*dbPath)
	if err != nil {
		logger.Error("buka database task gagal", "path", *dbPath, "error", err)
		os.Exit(1)
	}
	defer store.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "component": "ogpve-agent"})
	})
	mux.HandleFunc("GET /v1/node/info", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, nodeinfo.Collect(opts))
	})
	mux.HandleFunc("GET /v1/networks", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, nodeinfo.CollectNetworks())
	})
	mux.HandleFunc("GET /v1/vms/{vmid}/console", consoleHandler)
	mux.HandleFunc("GET /v1/containers/{ctid}/console", func(w http.ResponseWriter, r *http.Request) {
		containerConsoleHandler(store, w, r)
	})
	mux.HandleFunc("GET /v1/containers/{ctid}/logs", containerLogsHandler(store))

	server := &http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	hostname, _ := os.Hostname()
	// Daftar diri sebagai node cluster (idempotent; flag enabled dipertahankan
	// oleh UpsertNode yang tidak menyentuh kolom enabled).
	info := nodeinfo.Collect(opts)
	infoRaw, _ := json.Marshal(info)
	if err := store.UpsertNode(context.Background(), hostname, listenAgentURL(*listen), string(infoRaw)); err != nil {
		logger.Error("daftar node sebagai agent gagal", "hostname", hostname, "error", err)
		os.Exit(1)
	}

	manager := &hypervisor.Manager{
		Store: store, Logger: logger, RunDir: *runDir,
		OVMFCode: *ovmfCode, OVMFVarsTemplate: *ovmfVars,
	}
	bridgeDrv := &hostnet.Driver{}
	handlers := map[string]task.Handler{
		"node.inventory.refresh": inventoryRefreshHandler(opts),
		"network.bridge.create":  networkBridgeCreateHandler(bridgeDrv),
		"network.bridge.delete":  networkBridgeDeleteHandler(bridgeDrv),
	}
	for typ, h := range manager.Handlers() {
		handlers[typ] = h
	}
	ctManager := &hypervisor.ContainerManager{
		Store: store, Logger: logger, Driver: &lxcdrv.Driver{},
	}
	for typ, h := range ctManager.Handlers() {
		handlers[typ] = h
	}
	// Bersihkan temp unduhan yatim dari proses agent sebelumnya sebelum
	// worker mulai (sesudah ini worker adalah satu-satunya penulis .download-*).
	if err := hypervisor.SweepDownloadTemps(ctx, store); err != nil {
		logger.Warn("sweep temp unduhan gagal", "error", err)
	}
	worker := &task.Worker{
		Store:    store,
		NodeID:   hostname,
		Logger:   logger,
		Handlers: handlers,
	}
	go worker.Run(ctx)

	collector := &hypervisor.Collector{Store: store, Manager: manager, Logger: logger, LocalNodeID: hostname}
	go collector.Run(ctx)

	// Heartbeat node: perbarui last_seen + info snapshot tiap 30 dtk.
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				bi := nodeinfo.Collect(opts)
				biRaw, _ := json.Marshal(bi)
				if err := store.TouchNode(ctx, hostname, string(biRaw)); err != nil {
					logger.Warn("heartbeat node gagal", "hostname", hostname, "error", err)
				}
			}
		}
	}()

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()

	logger.Info("ogpve-agent mulai", "version", version, "listen", *listen, "scope_file", *scopeFile)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		logger.Error("agent berhenti", "error", err)
		os.Exit(1)
	}
}

// listenAgentURL mengubah flag listen (mis. "0.0.0.0:8080") menjadi URL
// agent yang bisa dipakai browser/API untuk memanggil info node.
func listenAgentURL(listen string) string {
	l := strings.TrimSpace(listen)
	if i := strings.LastIndex(l, ":"); i > 0 {
		if l[:i] == "0.0.0.0" || l[:i] == "::" {
			l = "localhost" + l[i:]
		}
	}
	if !strings.Contains(l, "://") {
		l = "http://" + l
	}
	return l
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// inventoryRefreshHandler adalah task dummy M3: mengumpulkan ulang inventaris node
// dengan langkah dan progres nyata yang terlihat di task log UI.
func inventoryRefreshHandler(opts nodeinfo.Options) task.Handler {
	return func(tc *task.Context) error {
		tc.Log("mulai refresh inventaris node")
		tc.Progress(10)
		info := nodeinfo.Collect(opts)
		tc.Progress(45)
		tc.Log("host=%s os=%s %s kernel=%s arch=%s", info.Hostname, info.OSName, info.OSVersionID, info.KernelRelease, info.Architecture)
		tc.Log("cpu=%s cores=%d utilisasi-sesaat=%.1f%%", info.CPU.Model, info.CPU.LogicalCores, info.CPU.UtilizationPercent)
		tc.Log("memori terpakai=%d/%d byte; disk %s terpakai=%d/%d byte", info.Memory.UsedBytes, info.Memory.TotalBytes, info.Disk.Path, info.Disk.UsedBytes, info.Disk.TotalBytes)
		tc.Log("kvm available=%v detail=%q", info.KVM.Available, info.KVM.Detail)
		tc.Log("versi paket scope terbaca: %d paket", len(info.Packages))
		for _, w := range info.Warnings {
			tc.LogLevel("warn", "peringatan: %s", w)
		}
		tc.Progress(85)
		tc.Log("inventaris selesai; terkumpul %s", info.CollectedAt)
		tc.Progress(100)
		return nil
	}
}

// networkBridgeCreateHandler menjalankan pembuatan bridge NM dari task.
// Logger hostnet dipetakan ke log task; error driver (termasuk rollback)
// menjadi status error task dengan pesan apa adanya.
func networkBridgeCreateHandler(drv *hostnet.Driver) task.Handler {
	return func(tc *task.Context) error {
		req, err := hostnet.ParseParamsCreate(tc.Task().ParamsJSON)
		if err != nil {
			return err
		}
		log := bridgeTaskLogger(tc)
		tc.Progress(5)
		tc.Log("mulai buat bridge %s dengan port %s (vlan-aware=%v)", req.Name, req.Port, req.VLANAware)
		if err := drv.Create(tc.Ctx(), log, req); err != nil {
			tc.LogLevel("error", "buat bridge %s gagal: %v", req.Name, err)
			return err
		}
		tc.Progress(100)
		tc.Log("bridge %s berhasil dibuat", req.Name)
		return nil
	}
}

func networkBridgeDeleteHandler(drv *hostnet.Driver) task.Handler {
	return func(tc *task.Context) error {
		req, err := hostnet.ParseParamsDelete(tc.Task().ParamsJSON)
		if err != nil {
			return err
		}
		log := bridgeTaskLogger(tc)
		tc.Progress(5)
		tc.Log("mulai hapus bridge %s", req.Name)
		if err := drv.Delete(tc.Ctx(), log, req); err != nil {
			tc.LogLevel("error", "hapus bridge %s gagal: %v", req.Name, err)
			return err
		}
		tc.Progress(100)
		tc.Log("bridge %s berhasil dihapus", req.Name)
		return nil
	}
}

func bridgeTaskLogger(tc *task.Context) hostnet.Logger {
	return func(level, format string, args ...any) {
		switch level {
		case "warn":
			tc.LogLevel("warn", format, args...)
		case "error":
			tc.LogLevel("error", format, args...)
		default:
			tc.Log(format, args...)
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
