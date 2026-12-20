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
	"ogpve/internal/vmimg"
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
	// CommandRunner menjalankan perintah host ip/iptables (test mengisinya dengan fake).
	CommandRunner CommandRunner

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
		"vm.start":             m.handleStart,
		"vm.stop":              func(tc *task.Context) error { return m.qmpAction(tc, "stop") },
		"vm.shutdown":          func(tc *task.Context) error { return m.qmpAction(tc, "shutdown") },
		"vm.reset":             func(tc *task.Context) error { return m.qmpAction(tc, "reset") },
		"vm.suspend":           func(tc *task.Context) error { return m.qmpAction(tc, "suspend") },
		"vm.resume":            func(tc *task.Context) error { return m.qmpAction(tc, "resume") },
		"vm.clone":             m.handleClone,
		"vm.snapshot.create":   m.handleSnapshotCreate,
		"vm.snapshot.rollback": m.handleSnapshotRollback,
		"vm.snapshot.delete":   m.handleSnapshotDelete,
		"vm.backup":            m.handleBackup,
		"vm.restore":           m.handleRestore,
		"vm.firewall":          m.handleFirewallApply,
		"storage.import-url":   m.handleImportURL,
		"vm.disk.resize":       m.handleDiskResize,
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
// tanpa NIC -> none; bridge ada dan tap bisa dibuat agent -> tap deterministik;
// bridge+helper -> bridge (tap anonim); selain itu user (dev).
func ChooseNetMode(nicCount int, bridgeExists, helperExists, canTap bool) string {
	if nicCount == 0 {
		return "none"
	}
	if bridgeExists && canTap {
		return "tap"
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
	if ci == nil || (ci.User == "" && ci.Password == "" && ci.SSHKeys == "" && ci.IPConfig == "" && ci.Nameserver == "" && ci.DNSDomain == "" && ci.Packages == "" && !ci.Autoinstall) {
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
		User: ci.User, Password: ci.Password, SSHKeys: ci.SSHKeys,
		IPConfig: ci.IPConfig, Nameserver: ci.Nameserver, DNSDomain: ci.DNSDomain,
		Packages: ci.Packages, Autoinstall: ci.Autoinstall,
	}
	if ci.Autoinstall && ci.Password != "" {
		// Gagal hash = install autoinstall pasti gagal di guest; gagalkan
		// start di sini dengan pesan jelas (sejajar fail-fast tool ISO).
		hash, err := cloudinit.HashPassword(ci.Password)
		if err != nil {
			return "", fmt.Errorf("hash sandi autoinstall gagal: %w", err)
		}
		cfg.PasswordHash = hash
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
	var tapNames map[int]string
	var warnings []string
	if len(detail.NICs) > 0 {
		bridge := detail.NICs[0].Bridge
		netMode = ChooseNetMode(len(detail.NICs), bridgeExists(bridge), bridgeHelperExists(), m.canManageTap())
		switch netMode {
		case "tap":
			bindings := tapBindingsDariDetail(detail)
			tapNames = map[int]string{}
			for i, b := range bindings {
				if err := m.ensureTap(ctx, b.Tap, b.Bridge); err != nil {
					return qemu.Config{}, nil, fmt.Errorf("siapkan tap %s: %w", b.Tap, err)
				}
				tapNames[i] = b.Tap
				tc.Log("tap %s dipasang ke bridge %s", b.Tap, b.Bridge)
				if b.VLANTag != nil && *b.VLANTag != 0 {
					if err := m.ensureTapVlan(ctx, b.Bridge, b.Tap, *b.VLANTag); err != nil {
						return qemu.Config{}, nil, err // fail-closed (keputusan owner)
					}
					if w := m.vlanUplinkWarning(ctx, b.Bridge, b.Tap, *b.VLANTag); w != "" {
						warnings = append(warnings, w)
					}
					tc.Log("vlan_tag %d ditegakkan pada %s (pvid untagged)", *b.VLANTag, b.Tap)
				}
			}
			if detail.VM.FirewallEnabled {
				rules, err := m.Store.ListFirewallRules(ctx, detail.VM.VMID)
				if err != nil {
					return qemu.Config{}, nil, err
				}
				if err := m.applyFirewall(ctx, detail.VM.VMID, rules, bindings); err != nil {
					return qemu.Config{}, nil, fmt.Errorf("terapkan firewall (fail-closed): %w", err)
				}
				tc.Log("firewall diterapkan (%d aturan) pada tap deterministik", len(rules))
			}
		case "bridge":
			if detail.VM.FirewallEnabled {
				warnings = append(warnings, "firewall aktif di DB tetapi mode bridge-helper tidak punya nama tap deterministik — aturan TIDAK diterapkan pada start ini")
			}
		case "user":
			warnings = append(warnings, fmt.Sprintf("bridge %q/helper tidak tersedia di host — memakai jaringan user-mode (NAT SLiRP) untuk start ini; mode bridge butuh vmbr0 + qemu-bridge-helper (installer node)", detail.NICs[0].Bridge))
		}
	}
	warnings = append(warnings, vlanWarnings(detail.NICs, netMode)...)

	opts := vmplan.Options{
		NetMode: netMode, TapNames: tapNames, RunDir: m.runDir(), VNCPort: VNCPortFor(detail.VM.VMID),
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

// vlanWarnings returns honest warnings for VLAN tags that cannot be enforced in the
// current network mode. Tap mode is silent (enforcement goes through ensureTapVlan in
// buildRuntimeConfig); bridge-helper (anonymous tap — no deterministic name for filtering)
// and user/none get warnings. Tag nil/0 = untagged → always silent.
func vlanWarnings(nics []db.VMNIC, netMode string) []string {
	var out []string
	if netMode == "tap" {
		return out
	}
	for _, n := range nics {
		if n.VLANTag == nil || *n.VLANTag == 0 {
			continue
		}
		if netMode == "bridge" {
			out = append(out, fmt.Sprintf("vlan_tag %d diabaikan pada mode bridge-helper (tap anonim — tanpa nama tap deterministik untuk filter VLAN)", *n.VLANTag))
			continue
		}
		out = append(out, fmt.Sprintf("vlan_tag %d pada NIC %s diabaikan pada mode %s (v1 tanpa vlan filtering bridge)", *n.VLANTag, n.Bridge, netMode))
	}
	return out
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
	if detail.VM.Template {
		return fmt.Errorf("VM %d adalah template dan tidak bisa dijalankan; clone dulu untuk menjalankannya", p.VMID)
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
		_ = client.Close() // bebaskan slot koneksi QMP sebelum polling koneksi baru
		m.waitGone(ctx, p.VMID, 15*time.Second)
		m.setStatus(ctx, p.VMID, "stopped")
		tc.Log("guest dimatikan paksa (QMP quit)")
	case "shutdown":
		if err := client.Command(qctx, "system_powerdown"); err != nil {
			return err
		}
		tc.Log("powerdown ACPI terkirim; menunggu guest mati (maks %s)", m.shutdownTimeout())
		tc.Progress(40)
		// Polling waitGone membuka koneksi QMP baru — koneksi handler ini harus
		// ditutup dulu agar tidak mengantre di server QMP yang melayani satu
		// koneksi aktif dalam satu waktu.
		_ = client.Close()
		if !m.waitGone(ctx, p.VMID, m.shutdownTimeout()) {
			tc.LogLevel("warn", "guest tidak mati dalam batas waktu — mengirim quit via koneksi baru")
			if client2, err := DialQMP(m.SocketPath(p.VMID)); err == nil {
				qctx2, cancel2 := context.WithTimeout(ctx, 10*time.Second)
				_ = client2.Command(qctx2, "quit")
				cancel2()
				_ = client2.Close()
			}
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

// --- Snapshot & clone (M6a: offline/stopped saja) ---

type snapshotParams struct {
	VMID        int    `json:"vmid"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type cloneParams struct {
	VMID            int    `json:"vmid"`
	Name            string `json:"name"`
	TargetStorageID int64  `json:"target_storage_id,omitempty"`
	NodeID          string `json:"node_id,omitempty"` // hostname node tujuan clone; kosong = node sumber
}

// diskPaths memetakan diskID -> path berkas absolutnya.
func (m *Manager) diskPaths(ctx context.Context, detail db.VMDetail) (map[int64]string, map[int64]db.Storage, error) {
	paths := map[int64]string{}
	storages := map[int64]db.Storage{}
	for _, d := range detail.Disks {
		st, ok := storages[d.StorageID]
		if !ok {
			var err error
			st, err = m.Store.GetStorage(ctx, d.StorageID)
			if err != nil {
				return nil, nil, fmt.Errorf("storage disk %d tidak ditemukan: %w", d.ID, err)
			}
			storages[d.StorageID] = st
		}
		paths[d.ID] = vmplan.DiskPathForDisk(st.Path, detail.VM.VMID, d)
	}
	return paths, storages, nil
}

// requireStopped menolak operasi offline bila VM tercatat hidup atau QMP menjawab.
func (m *Manager) requireStopped(ctx context.Context, detail db.VMDetail, actionLabel string) error {
	if detail.VM.Status != "stopped" {
		return fmt.Errorf("%s hanya untuk VM stopped (status saat ini: %s)", actionLabel, detail.VM.Status)
	}
	if _, err := m.queryStatusIfAlive(ctx, detail.VM.VMID); err == nil {
		return fmt.Errorf("%s hanya untuk VM stopped (QMP masih menjawab — VM hidup)", actionLabel)
	}
	return nil
}

func (m *Manager) handleSnapshotCreate(tc *task.Context) error {
	ctx := tc.Ctx()
	var p snapshotParams
	if err := json.Unmarshal([]byte(tc.Task().ParamsJSON), &p); err != nil || p.VMID <= 0 || p.Name == "" {
		return fmt.Errorf("params snapshot tidak valid")
	}
	detail, err := m.Store.GetVM(ctx, p.VMID)
	if err != nil {
		return fmt.Errorf("VM %d tidak ditemukan: %w", p.VMID, err)
	}
	for _, d := range detail.Disks {
		if d.Readonly && d.Bus == "ide" {
			continue // CD-ROM ISO tidak ikut snapshot
		}
		if d.Format != "qcow2" {
			return fmt.Errorf("snapshot hanya mendukung disk qcow2; disk %s berformat %s", d.Filename, d.Format)
		}
	}
	if detail.VM.Status == "paused" {
		return fmt.Errorf("snapshot tidak bisa saat VM paused — resume atau stop dulu")
	}
	paths, _, err := m.diskPaths(ctx, detail)
	if err != nil {
		return err
	}
	if _, err := m.Store.CreateSnapshot(ctx, p.VMID, p.Name, p.Description); err != nil {
		return fmt.Errorf("daftar snapshot: %w", err)
	}
	dropRow := func() { _ = m.Store.DeleteSnapshotRow(ctx, p.VMID, p.Name) }

	if detail.VM.Status == "running" {
		// Snapshot live: bekukan guest (bila agent ada), snapshot-save internal via QMP, thaw.
		tc.Log("snapshot live %q pada VM berjalan %d (%d disk qcow2)", p.Name, p.VMID, len(detail.Disks))
		thaw, frozen, err := m.freezeGuest(ctx, p.VMID)
		if err != nil {
			dropRow()
			return err
		}
		defer thaw()
		if frozen {
			tc.Log("guest filesystem dibekukan (guest-fsfreeze)")
		} else {
			tc.LogLevel("warn", "guest tidak dibekukan (guest-agent absen atau fsfreeze tidak tersedia) — snapshot block-level tetap dibuat; konsistensi filesystem bergantung aplikasi di guest")
		}
		tc.Progress(30)
		client, err := DialQMP(m.SocketPath(p.VMID))
		if err != nil {
			dropRow()
			return fmt.Errorf("hubungi QMP untuk snapshot live: %w", err)
		}
		// blockdev-snapshot-internal-sync: sinkron per-device dan tersedia di semua
		// build QEMU (snapshot-save baru berubah-ubah skemanya antar-versi).
		sctx, cancel := context.WithTimeout(ctx, 180*time.Second)
		madeLive := []string{}
		var snapErr error
		for i, d := range detail.Disks {
			if d.Readonly && d.Bus == "ide" {
				continue // CD-ROM ISO tidak punya blockdev yang perlu snapshot
			}
			deviceID := fmt.Sprintf("drive-%s%d", d.Bus, d.Position)
			if _, err := client.Execute(sctx, "blockdev-snapshot-internal-sync", map[string]any{
				"device": deviceID, "name": p.Name,
			}); err != nil {
				snapErr = fmt.Errorf("snapshot internal disk %s (%s) gagal: %w", d.Filename, deviceID, err)
				break
			}
			madeLive = append(madeLive, deviceID)
			tc.Log("snapshot internal %q dibuat pada %s via QMP", p.Name, d.Filename)
			tc.Progress(30 + (i+1)*60/max(len(detail.Disks), 1))
		}
		if snapErr != nil {
			for _, deviceID := range madeLive {
				_, _ = client.Execute(sctx, "blockdev-snapshot-delete-internal-sync", map[string]any{
					"device": deviceID, "name": p.Name,
				})
			}
		}
		cancel()
		_ = client.Close()
		if snapErr != nil {
			dropRow()
			return snapErr
		}
		tc.Progress(90)
		tc.Progress(100)
		return nil
	}

	// VM stopped: jalur lama per-disk qemu-img.
	if err := m.requireStopped(ctx, detail, "snapshot"); err != nil {
		dropRow()
		return err
	}
	tc.Log("snapshot %q pada VM %d (%d disk qcow2)", p.Name, p.VMID, len(detail.Disks))
	made := []db.VMDisk{}
	for i, d := range detail.Disks {
		if d.Readonly && d.Bus == "ide" {
			continue
		}
		if err := vmimg.SnapshotCreate(paths[d.ID], p.Name); err != nil {
			for _, done := range made {
				_ = vmimg.SnapshotDelete(paths[done.ID], p.Name)
			}
			dropRow()
			return fmt.Errorf("snapshot disk %s gagal: %w", d.Filename, err)
		}
		made = append(made, d)
		tc.Progress(10 + (i+1)*80/len(detail.Disks))
		tc.Log("snapshot internal dibuat pada %s", d.Filename)
	}
	tc.Progress(100)
	return nil
}

func (m *Manager) handleSnapshotRollback(tc *task.Context) error {
	ctx := tc.Ctx()
	var p snapshotParams
	if err := json.Unmarshal([]byte(tc.Task().ParamsJSON), &p); err != nil || p.VMID <= 0 || p.Name == "" {
		return fmt.Errorf("params rollback tidak valid")
	}
	detail, err := m.Store.GetVM(ctx, p.VMID)
	if err != nil {
		return fmt.Errorf("VM %d tidak ditemukan: %w", p.VMID, err)
	}
	if _, err := m.Store.GetSnapshot(ctx, p.VMID, p.Name); err != nil {
		return fmt.Errorf("snapshot %q tidak ada: %w", p.Name, err)
	}
	if err := m.requireStopped(ctx, detail, "rollback snapshot"); err != nil {
		return err
	}
	paths, _, err := m.diskPaths(ctx, detail)
	if err != nil {
		return err
	}
	for i, d := range detail.Disks {
		if d.Readonly && d.Bus == "ide" {
			continue
		}
		if err := vmimg.SnapshotApply(paths[d.ID], p.Name); err != nil {
			return fmt.Errorf("rollback disk %s gagal: %w", d.Filename, err)
		}
		tc.Log("disk %s dikembalikan ke snapshot %q", d.Filename, p.Name)
		tc.Progress(10 + (i+1)*80/max(len(detail.Disks), 1))
	}
	tc.Progress(100)
	return nil
}

func (m *Manager) handleSnapshotDelete(tc *task.Context) error {
	ctx := tc.Ctx()
	var p snapshotParams
	if err := json.Unmarshal([]byte(tc.Task().ParamsJSON), &p); err != nil || p.VMID <= 0 || p.Name == "" {
		return fmt.Errorf("params hapus snapshot tidak valid")
	}
	detail, err := m.Store.GetVM(ctx, p.VMID)
	if err != nil {
		return fmt.Errorf("VM %d tidak ditemukan: %w", p.VMID, err)
	}
	if _, err := m.Store.GetSnapshot(ctx, p.VMID, p.Name); err != nil {
		return fmt.Errorf("snapshot %q tidak ada: %w", p.Name, err)
	}
	if err := m.requireStopped(ctx, detail, "hapus snapshot"); err != nil {
		return err
	}
	paths, _, err := m.diskPaths(ctx, detail)
	if err != nil {
		return err
	}
	for i, d := range detail.Disks {
		if d.Readonly && d.Bus == "ide" {
			continue
		}
		if err := vmimg.SnapshotDelete(paths[d.ID], p.Name); err != nil {
			return fmt.Errorf("hapus snapshot pada disk %s gagal: %w", d.Filename, err)
		}
		tc.Log("snapshot %q dihapus dari %s", p.Name, d.Filename)
		tc.Progress(10 + (i+1)*80/max(len(detail.Disks), 1))
	}
	if err := m.Store.DeleteSnapshotRow(ctx, p.VMID, p.Name); err != nil {
		return err
	}
	tc.Progress(100)
	return nil
}

func (m *Manager) handleClone(tc *task.Context) error {
	ctx := tc.Ctx()
	var p cloneParams
	if err := json.Unmarshal([]byte(tc.Task().ParamsJSON), &p); err != nil || p.VMID <= 0 || p.Name == "" {
		return fmt.Errorf("params clone tidak valid")
	}
	src, err := m.Store.GetVM(ctx, p.VMID)
	if err != nil {
		return fmt.Errorf("VM sumber %d tidak ditemukan: %w", p.VMID, err)
	}
	if err := m.requireStopped(ctx, src, "clone"); err != nil {
		return err
	}
	if p.TargetStorageID > 0 {
		if _, err := m.Store.GetStorage(ctx, p.TargetStorageID); err != nil {
			return fmt.Errorf("storage target tidak ditemukan: %w", err)
		}
	}
	cloned, err := m.Store.CloneVM(ctx, p.VMID, p.Name, p.TargetStorageID)
	if err != nil {
		return fmt.Errorf("buat definisi clone: %w", err)
	}
	if p.NodeID != "" {
		if err := m.Store.SetVMNodeID(ctx, cloned.VM.VMID, p.NodeID); err != nil {
			return fmt.Errorf("tetapkan node pada clone VM: %w", err)
		}
	}
	tc.Log("clone VM %d -> VMID %d (%s), menyalin %d disk", p.VMID, cloned.VM.VMID, p.Name, len(cloned.Disks))
	srcPaths, _, err := m.diskPaths(ctx, src)
	if err != nil {
		_ = deleteVMQuiet(m.Store, cloned.VM.VMID)
		return err
	}
	dstPaths, _, err := m.diskPaths(ctx, cloned)
	if err != nil {
		_ = deleteVMQuiet(m.Store, cloned.VM.VMID)
		return err
	}
	made := []string{}
	for i, dst := range cloned.Disks {
		srcDisk := src.Disks[i] // urutan detail sama-sama ORDER BY bus, position
		if err := vmimg.Convert(srcPaths[srcDisk.ID], dstPaths[dst.ID], srcDisk.Format, dst.Format); err != nil {
			for _, madePath := range made {
				_ = vmimg.Delete(madePath)
			}
			_ = deleteVMQuiet(m.Store, cloned.VM.VMID)
			return fmt.Errorf("salin disk %s gagal (clone dibatalkan): %w", dst.Filename, err)
		}
		made = append(made, dstPaths[dst.ID])
		tc.Log("disk %s tersalin -> %s", srcDisk.Filename, dst.Filename)
		tc.Progress(10 + (i+1)*85/max(len(cloned.Disks), 1))
	}
	tc.Log("clone selesai: VMID %d", cloned.VM.VMID)
	tc.Progress(100)
	return nil
}

func deleteVMQuiet(store *db.Store, vmid int) error {
	_, err := store.DeleteVM(context.Background(), vmid)
	return err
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
