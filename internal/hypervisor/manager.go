// Package hypervisor adalah driver runtime KVM/QEMU di sisi agent (M5):
// merakit konfigurasi VM, menyiapkan firmware/cloud-init/jaringan, meluncurkan
// proses qemu-system, dan menjalankan aksi lifecycle lewat QMP.
//
// Status VM di DB adalah *desired/last-observed*; kebenaran runtime selalu
// diverifikasi lewat QMP (socket per VM di RunDir) dan pidfile.
package hypervisor

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"ogpve/internal/cloudinit"
	"ogpve/internal/db"
	"ogpve/internal/qemu"
	"ogpve/internal/task"
	"ogpve/internal/vmplan"
)

// Manager mengelola proses VM yang diluncurkan dari agent ini.
type Manager struct {
	Store            *db.Store
	Logger           *slog.Logger
	RunDir           string // pidfile, socket QMP, log qemu (default /run/ogpve/qemu)
	OVMFCode         string // override path OVMF_CODE; kosong = cari kandidat distro
	OVMFVarsTemplate string // override path template OVMF_VARS; kosong = cari kandidat
	ShutdownTimeout  time.Duration

	mu    sync.Mutex
	procs map[int]*procEntry
}

type procEntry struct {
	cmd  *exec.Cmd
	done chan error
	logf *os.File
}

func (m *Manager) logger() *slog.Logger {
	if m.Logger != nil {
		return m.Logger
	}
	return slog.Default()
}

func (m *Manager) runDir() string {
	if m.RunDir != "" {
		return m.RunDir
	}
	return "/run/ogpve/qemu"
}

func (m *Manager) shutdownTimeout() time.Duration {
	if m.ShutdownTimeout > 0 {
		return m.ShutdownTimeout
	}
	return 60 * time.Second
}

// Handlers memetakan tipe task lifecycle ke fungsi manager.
func (m *Manager) Handlers() map[string]task.Handler {
	return map[string]task.Handler{
		"vm.start":    m.handleStart,
		"vm.stop":     func(tc *task.Context) error { return m.qmpAction(tc, "stop") },
		"vm.shutdown": func(tc *task.Context) error { return m.qmpAction(tc, "shutdown") },
		"vm.reset":    func(tc *task.Context) error { return m.qmpAction(tc, "reset") },
		"vm.suspend":  func(tc *task.Context) error { return m.qmpAction(tc, "suspend") },
		"vm.resume":   func(tc *task.Context) error { return m.qmpAction(tc, "resume") },
	}
}

// VNCPortFor menghitung port TCP VNC satu VM (5900 + display berbasis VMID).
func VNCPortFor(vmid int) int { return 5900 + vmid }

// SocketPath path socket QMP satu VM.
func (m *Manager) SocketPath(vmid int) string {
	return filepath.Join(m.runDir(), fmt.Sprintf("%d.qmp", vmid))
}

type actionParams struct {
	VMID int    `json:"vmid"`
	Mode string `json:"mode,omitempty"`
}

func (m *Manager) parseParams(tc *task.Context) (actionParams, error) {
	var p actionParams
	if err := json.Unmarshal([]byte(tc.Task().ParamsJSON), &p); err != nil {
		return p, fmt.Errorf("params task tidak valid: %w", err)
	}
	if p.VMID <= 0 {
		return p, fmt.Errorf("params task tanpa vmid")
	}
	return p, nil
}

func (m *Manager) setStatus(ctx context.Context, vmid int, status string) {
	if err := m.Store.SetVMStatus(ctx, vmid, status); err != nil {
		m.logger().Warn("set status VM gagal", "vmid", vmid, "status", status, "error", err)
	}
}

// ChooseNetMode memutuskan mode jaringan runtime (murni, teruji):
// tanpa NIC -> none; bridge ada + helper ada -> bridge; selain itu user (dev).
func ChooseNetMode(nicCount int, bridgeExists, helperExists bool) string {
	if nicCount == 0 {
		return "none"
	}
	if bridgeExists && helperExists {
		return "bridge"
	}
	return "user"
}

func bridgeExists(name string) bool {
	if name == "" {
		return false
	}
	_, err := os.Stat("/sys/class/net/" + name)
	return err == nil
}

var bridgeHelperCandidates = []string{
	"/usr/lib/qemu/qemu-bridge-helper",
	"/usr/libexec/qemu-bridge-helper",
	"/usr/lib/qemu-bridge-helper",
}

func bridgeHelperExists() bool {
	if _, err := exec.LookPath("qemu-bridge-helper"); err == nil {
		return true
	}
	for _, p := range bridgeHelperCandidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}

var ovmfCodeCandidates = []string{
	"/usr/share/OVMF/OVMF_CODE_4M.fd",
	"/usr/share/OVMF/OVMF_CODE.fd",
	"/usr/share/qemu-efi-aarch64/QEMU_EFI.fd",
	"/usr/share/edk2-ovmf/x64/OVMF_CODE.fd",
}

var ovmfVarsCandidates = []string{
	"/usr/share/OVMF/OVMF_VARS_4M.fd",
	"/usr/share/OVMF/OVMF_VARS.fd",
	"/usr/share/edk2-ovmf/x64/OVMF_VARS.fd",
}

func firstExisting(candidates []string, override string) string {
	if override != "" {
		if _, err := os.Stat(override); err == nil {
			return override
		}
		return ""
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// ensureUEFIVars menyalin template VARS distro menjadi berkas per-VM bila belum ada.
func (m *Manager) ensureUEFIVars(detail db.VMDetail, storages map[int64]db.Storage) (codePath, varsPath string, err error) {
	codePath = firstExisting(ovmfCodeCandidates, m.OVMFCode)
	if codePath == "" {
		return "", "", fmt.Errorf("firmware OVMF_CODE tidak ditemukan di host (pasang paket ovmf)")
	}
	tmpl := firstExisting(ovmfVarsCandidates, m.OVMFVarsTemplate)
	if tmpl == "" {
		return "", "", fmt.Errorf("template OVMF_VARS tidak ditemukan di host (pasang paket ovmf)")
	}
	baseDir := m.runDir()
	if len(detail.Disks) > 0 {
		baseDir = filepath.Join(storages[detail.Disks[0].StorageID].Path, "efi")
	}
	varsPath = filepath.Join(baseDir, fmt.Sprintf("%d_VARS.fd", detail.VM.VMID))
	if _, err := os.Stat(varsPath); err == nil {
		return codePath, varsPath, nil
	}
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return "", "", err
	}
	data, err := os.ReadFile(tmpl)
	if err != nil {
		return "", "", err
	}
	if err := os.WriteFile(varsPath, data, 0o644); err != nil {
		return "", "", err
	}
	return codePath, varsPath, nil
}

// prepareCloudInit membuat ISO cloud-init bila VM punya konfigurasi cloud-init.
// Mengembalikan path ISO; kosong bila VM tidak memakainya.
func (m *Manager) prepareCloudInit(tc *task.Context, detail db.VMDetail) (string, error) {
	ci := detail.CloudInit
	if ci == nil || (ci.User == "" && ci.SSHKeys == "" && ci.IPConfig == "" && ci.Nameserver == "") {
		return "", nil
	}
	tool, err := exec.LookPath("genisoimage")
	if err != nil {
		if tool2, err2 := exec.LookPath("xorriso"); err2 == nil {
			tool = tool2
		} else {
			return "", fmt.Errorf("genisoimage/xorriso tidak ditemukan di host; pasang paket genisoimage pada node Ubuntu 26.04")
		}
	}
	outPath := filepath.Join(m.runDir(), fmt.Sprintf("%d-cloudinit.iso", detail.VM.VMID))
	cfg := cloudinit.Config{
		VMID: detail.VM.VMID, Hostname: detail.VM.Name,
		User: ci.User, SSHKeys: ci.SSHKeys, IPConfig: ci.IPConfig, Nameserver: ci.Nameserver,
	}
	if err := cloudinit.GenerateISO(cfg, tool, outPath); err != nil {
		return "", err
	}
	tc.Log("cloud-init ISO dibuat: %s (user=%q)", outPath, ci.User)
	return outPath, nil
}

// buildRuntimeConfig merakit qemu.Config final untuk satu VM yang akan dijalankan.
func (m *Manager) buildRuntimeConfig(ctx context.Context, tc *task.Context, detail db.VMDetail) (qemu.Config, []string, error) {
	storages := map[int64]db.Storage{}
	for _, d := range detail.Disks {
		st, err := m.Store.GetStorage(ctx, d.StorageID)
		if err != nil {
			return qemu.Config{}, nil, fmt.Errorf("storage disk %d tidak ditemukan: %w", d.ID, err)
		}
		storages[d.StorageID] = st
	}

	netMode := "none"
	if len(detail.NICs) > 0 {
		bridge := detail.NICs[0].Bridge
		netMode = ChooseNetMode(len(detail.NICs), bridgeExists(bridge), bridgeHelperExists())
	}
	var warnings []string
	if netMode == "user" {
		warnings = append(warnings, fmt.Sprintf("bridge %q/helper tidak tersedia di host — memakai jaringan user-mode (NAT SLiRP) untuk start ini; mode bridge butuh vmbr0 + qemu-bridge-helper (installer node)", detail.NICs[0].Bridge))
	}
	for _, n := range detail.NICs {
		if n.VLANTag != nil && *n.VLANTag != 0 && netMode == "user" {
			warnings = append(warnings, fmt.Sprintf("vlan_tag %d pada NIC %s diabaikan dalam mode user", *n.VLANTag, n.Bridge))
		}
	}

	opts := vmplan.Options{
		NetMode: netMode, RunDir: m.runDir(), VNCPort: VNCPortFor(detail.VM.VMID),
	}
	if detail.VM.BIOS == "ovmf" {
		code, vars, err := m.ensureUEFIVars(detail, storages)
		if err != nil {
			return qemu.Config{}, nil, err
		}
		opts.OVMFCode = code
		opts.UEFIVarsPath = vars
		tc.Log("firmware UEFI: code=%s vars=%s", code, vars)
	}
	isoPath, err := m.prepareCloudInit(tc, detail)
	if err != nil {
		return qemu.Config{}, nil, err
	}
	opts.CloudInitISO = isoPath

	cfg, err := vmplan.Build(detail, storages, opts)
	if err != nil {
		return qemu.Config{}, nil, err
	}
	return cfg, warnings, nil
}

func (m *Manager) handleStart(tc *task.Context) error {
	ctx := tc.Ctx()
	p, err := m.parseParams(tc)
	if err != nil {
		return err
	}
	detail, err := m.Store.GetVM(ctx, p.VMID)
	if err != nil {
		return fmt.Errorf("VM %d tidak ditemukan: %w", p.VMID, err)
	}
	tc.Log("start VM %d (%s)", detail.VM.VMID, detail.VM.Name)
	tc.Progress(5)

	// Sudah hidup? (QMP menjawab) -> tolak agar start tidak menggandakan proses.
	if st, err := m.queryStatusIfAlive(ctx, p.VMID); err == nil {
		return fmt.Errorf("VM %d sudah berjalan (QMP status=%s); start ditolak", p.VMID, st.Status)
	}

	if err := os.MkdirAll(m.runDir(), 0o755); err != nil {
		return fmt.Errorf("buat run-dir %s: %w", m.runDir(), err)
	}
	cfg, warnings, err := m.buildRuntimeConfig(ctx, tc, detail)
	if err != nil {
		return err
	}
	for _, wmsg := range warnings {
		tc.LogLevel("warn", "%s", wmsg)
	}
	args, err := qemu.Generate(cfg)
	if err != nil {
		return err
	}
	tc.Progress(25)
	tc.Log("menjalankan: %s (total %d argumen)", cfg.BinaryName(), len(args))

	logPath := filepath.Join(m.runDir(), fmt.Sprintf("%d-qemu.log", p.VMID))
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("buka log qemu: %w", err)
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return fmt.Errorf("jalankan qemu gagal: %w", err)
	}
	entry := &procEntry{cmd: cmd, done: make(chan error, 1), logf: logFile}
	m.mu.Lock()
	if m.procs == nil {
		m.procs = map[int]*procEntry{}
	}
	m.procs[p.VMID] = entry
	m.mu.Unlock()

	go func() {
		waitErr := cmd.Wait()
		_ = logFile.Close()
		m.mu.Lock()
		if cur, ok := m.procs[p.VMID]; ok && cur == entry {
			delete(m.procs, p.VMID)
		}
		m.mu.Unlock()
		entry.done <- waitErr
		if waitErr != nil {
			m.logger().Warn("proses qemu berhenti", "vmid", p.VMID, "error", waitErr, "log", logPath)
		} else {
			m.logger().Info("proses qemu berhenti bersih", "vmid", p.VMID)
		}
		// Sinkron status DB bila VM masih tercatat running/paused.
		if cur, err := m.Store.GetVM(context.Background(), p.VMID); err == nil && (cur.VM.Status == db.TaskRunning || cur.VM.Status == "paused") {
			m.setStatus(context.Background(), p.VMID, "stopped")
		}
	}()

	tc.Progress(50)
	// Tunggu QMP bisa diajak bicara (guest mulai booting).
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case waitErr := <-entry.done:
			return fmt.Errorf("qemu berhenti segera (err=%v); lihat log %s", waitErr, logPath)
		default:
		}
		if _, err := m.queryStatusIfAlive(ctx, p.VMID); err == nil {
			m.setStatus(ctx, p.VMID, "running")
			tc.Log("VM running pid=%d vnc=127.0.0.1:%d log=%s", cmd.Process.Pid, VNCPortFor(p.VMID), logPath)
			tc.Progress(100)
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("QMP tidak merespons dalam 15 dtk; proses pid=%d mungkin masih booting — periksa log %s", cmd.Process.Pid, logPath)
}

func (m *Manager) queryStatusIfAlive(ctx context.Context, vmid int) (Status, error) {
	client, err := DialQMP(m.SocketPath(vmid))
	if err != nil {
		return Status{}, err
	}
	defer client.Close()
	qctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return client.QueryStatus(qctx)
}

func (m *Manager) qmpAction(tc *task.Context, action string) error {
	ctx := tc.Ctx()
	p, err := m.parseParams(tc)
	if err != nil {
		return err
	}
	tc.Log("aksi %s pada VM %d", action, p.VMID)
	tc.Progress(10)

	client, err := DialQMP(m.SocketPath(p.VMID))
	if err != nil {
		return fmt.Errorf("tidak terhubung ke QMP VM %d (VM tidak berjalan?): %w", p.VMID, err)
	}
	defer client.Close()
	qctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	switch action {
	case "reset":
		if err := client.Command(qctx, "system_reset"); err != nil {
			return err
		}
		m.setStatus(ctx, p.VMID, "running")
		tc.Log("guest di-reset via QMP")
	case "suspend":
		if err := client.Command(qctx, "stop"); err != nil {
			return err
		}
		m.setStatus(ctx, p.VMID, "paused")
		tc.Log("guest di-suspend (QMP stop)")
	case "resume":
		if err := client.Command(qctx, "cont"); err != nil {
			return err
		}
		m.setStatus(ctx, p.VMID, "running")
		tc.Log("guest dilanjutkan (QMP cont)")
	case "stop":
		if err := client.Command(qctx, "quit"); err != nil {
			return err
		}
		m.waitGone(ctx, p.VMID, 15*time.Second)
		m.setStatus(ctx, p.VMID, "stopped")
		tc.Log("guest dimatikan paksa (QMP quit)")
	case "shutdown":
		if err := client.Command(qctx, "system_powerdown"); err != nil {
			return err
		}
		tc.Log("powerdown ACPI terkirim; menunggu guest mati (maks %s)", m.shutdownTimeout())
		tc.Progress(40)
		if !m.waitGone(ctx, p.VMID, m.shutdownTimeout()) {
			tc.LogLevel("warn", "guest tidak mati dalam batas waktu — mengirim quit")
			qctx2, cancel2 := context.WithTimeout(ctx, 10*time.Second)
			_ = client.Command(qctx2, "quit")
			cancel2()
			m.waitGone(ctx, p.VMID, 15*time.Second)
		}
		m.setStatus(ctx, p.VMID, "stopped")
		tc.Log("guest mati")
	default:
		return fmt.Errorf("aksi tidak dikenal: %s", action)
	}
	tc.Progress(100)
	return nil
}

// waitGone menunggu QMP tidak lagi menjawab (proses selesai). true bila hilang.
func (m *Manager) waitGone(ctx context.Context, vmid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := m.queryStatusIfAlive(ctx, vmid); err != nil {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(300 * time.Millisecond):
		}
	}
	return false
}
