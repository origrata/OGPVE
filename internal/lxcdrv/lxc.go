// Package lxcdrv adalah driver LXC container berbasis CLI deb `lxc`
// (ADR-0001): lxc-create/-start/-stop/-info/-destroy/-attach.
//
// Dua mode:
//
//   - System (agent berjalan sebagai root): container di /var/lib/lxc.
//   - Unprivileged (agent non-root, default produksi): user-namespace dengan
//     idmap dari subuid user agent; rootfs tetap bisa dipindah ke storage pool.
//
// Perbedaan mode dideteksi dari EUID proses agent.
package lxcdrv

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Runner menjalankan satu perintah lxc-* dan mengembalikan output gabungannya.
type Runner interface {
	Run(ctx context.Context, name string, args ...string) (string, error)
}

// ExecRunner adalah Runner produksi berbasis os/exec.
type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	return string(out), err
}

// Driver mengoperasikan container LXC lewat Runner.
type Driver struct {
	Run          Runner
	EUID         int // -1/0-auto: nilai 0 berarti "deteksi dari proses" bila UnsetEUID
	UnsetEUID    bool
	HomeDir      string // home user agent (mode unprivileged); kosong = os.UserHomeDir
	Username     string // untuk lookup subuid; kosong = current user
	BridgeExists func(name string) bool
}

func (d *Driver) runner() Runner {
	if d.Run != nil {
		return d.Run
	}
	return ExecRunner{}
}

func (d *Driver) euid() int {
	if !d.UnsetEUID && d.EUID != 0 {
		return d.EUID
	}
	return os.Geteuid()
}

func (d *Driver) homeDir() string {
	if d.HomeDir != "" {
		return d.HomeDir
	}
	home, _ := os.UserHomeDir()
	return home
}

func (d *Driver) username() string {
	if d.Username != "" {
		return d.Username
	}
	if usr, err := user.Current(); err == nil {
		return usr.Username
	}
	return ""
}

// NameFor nama container LXC dari CTID.
func NameFor(ctid int) string { return fmt.Sprintf("ogpve-%d", ctid) }

// IsRootMode true bila agent berjalan sebagai root (system containers).
func (d *Driver) IsRootMode() bool { return d.euid() == 0 }

// ContainerDir direktori config container untuk mode saat ini.
func (d *Driver) ContainerDir(name string) string {
	if d.IsRootMode() {
		return filepath.Join("/var/lib/lxc", name)
	}
	return filepath.Join(d.homeDir(), ".local", "share", "lxc", name)
}

// ConfigPath path berkas config container.
func (d *Driver) ConfigPath(name string) string { return filepath.Join(d.ContainerDir(name), "config") }

// DefaultRootfsPath path rootfs bawaan sebelum (kemungkinan) dipindah ke pool.
func (d *Driver) DefaultRootfsPath(name string) string {
	return filepath.Join(d.ContainerDir(name), "rootfs")
}

// DefaultRelease rilis template default per distro (image server linuxcontainers).
func DefaultRelease(distro string) string {
	switch strings.ToLower(distro) {
	case "debian":
		return "trixie"
	case "alpine":
		return "3.23"
	default:
		return "resolute"
	}
}

// CreateConfig adalah input pembuatan satu container.
type CreateConfig struct {
	CTID         int
	Distro       string
	Release      string
	Arch         string
	RootfsPath   string // path tujuan di storage pool; kosong = lokasi bawaan LXC
	Bridge       string
	Cores        int
	MemoryMB     int
	Unprivileged bool
	SubuidStart  int // untuk idmap mode root+unprivileged; 0 = 100000
	SubuidCount  int // 0 = 65536
}

// parseSubuid membaca satu entri "user:start:count" dari isi /etc/subuid.
func parseSubuid(content, username string) (start, count int, ok bool) {
	for _, line := range strings.Split(content, "\n") {
		parts := strings.Split(strings.TrimSpace(line), ":")
		if len(parts) == 3 && parts[0] == username {
			start, err1 := strconv.Atoi(parts[1])
			count, err2 := strconv.Atoi(parts[2])
			if err1 == nil && err2 == nil {
				return start, count, true
			}
		}
	}
	return 0, 0, false
}

// ensureUserDefaultConf membuat ~/.config/lxc/default.conf untuk user agent
// non-root dari rentang subuid-nya (sekali saja; tidak menimpa yang ada).
func (d *Driver) ensureUserDefaultConf() error {
	if d.IsRootMode() {
		return nil
	}
	confPath := filepath.Join(d.homeDir(), ".config", "lxc", "default.conf")
	if _, err := os.Stat(confPath); err == nil {
		return nil
	}
	username := d.username()
	subuidBytes, err := os.ReadFile("/etc/subuid")
	if err != nil {
		return fmt.Errorf("baca /etc/subuid: %w", err)
	}
	start, count, ok := parseSubuid(string(subuidBytes), username)
	if !ok {
		return fmt.Errorf("rentang subuid untuk user %q tidak ada di /etc/subuid (installer node mengalokasikannya)", username)
	}
	if err := os.MkdirAll(filepath.Dir(confPath), 0o755); err != nil {
		return err
	}
	content := fmt.Sprintf("lxc.include = /etc/lxc/default.conf\nlxc.idmap = u 0 %d %d\nlxc.idmap = g 0 %d %d\n", start, count, start, count)
	return os.WriteFile(confPath, []byte(content), 0o644)
}

// Create membuat container dari template download, memindahkan rootfs ke
// RootfsPath bila diminta, lalu menulis tambahan konfigurasi OGPVE.
func (d *Driver) Create(ctx context.Context, cfg CreateConfig) error {
	name := NameFor(cfg.CTID)
	release := cfg.Release
	if release == "" {
		release = DefaultRelease(cfg.Distro)
	}
	arch := cfg.Arch
	if arch == "" {
		arch = "amd64"
	}
	distro := cfg.Distro
	if distro == "" {
		distro = "ubuntu"
	}
	if err := d.ensureUserDefaultConf(); err != nil {
		return err
	}
	// Resolve rentang subuid untuk idmap eksplisit (konfigurasi langsung).
	if cfg.Unprivileged && cfg.SubuidStart == 0 {
		if data, err := os.ReadFile("/etc/subuid"); err == nil {
			if start, count, ok := parseSubuid(string(data), d.username()); ok {
				cfg.SubuidStart, cfg.SubuidCount = start, count
			}
		}
	}

	bridgeUp := cfg.Bridge != "" && d.bridgeExists(cfg.Bridge)
	cctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()

	if cfg.RootfsPath != "" {
		// Jalur langsung (terbukti di spike): config lengkap diberikan sejak create
		// dengan lxc.rootfs.path menunjuk pool. Menghindari rename lintas-filesystem
		// dan membuat rootfs persis di storage pool.
		if err := os.MkdirAll(cfg.RootfsPath, 0o777); err != nil {
			return err
		}
		if err := os.Chmod(cfg.RootfsPath, 0o777); err != nil {
			return err
		}
		lines := RenderAppendConfig(cfg, name, bridgeUp, d.euid())
		tmpConf, err := os.CreateTemp("", "ogpve-lxc-*.conf")
		if err != nil {
			return err
		}
		defer os.Remove(tmpConf.Name())
		for _, line := range lines {
			_, _ = fmt.Fprintln(tmpConf, line)
		}
		_ = tmpConf.Close()
		out, err := d.runner().Run(cctx, "lxc-create",
			"-n", name, "-f", tmpConf.Name(), "-B", "dir", "-t", "download", "--",
			"-d", distro, "-r", release, "-a", arch)
		if err != nil {
			return fmt.Errorf("lxc-create %s: %w: %s", name, err, tailLines(out, 5))
		}
		return nil
	}

	out, err := d.runner().Run(cctx, "lxc-create",
		"-n", name, "-B", "dir", "-t", "download", "--",
		"-d", distro, "-r", release, "-a", arch)
	if err != nil {
		return fmt.Errorf("lxc-create %s: %w: %s", name, err, tailLines(out, 5))
	}
	lines := RenderAppendConfig(cfg, name, bridgeUp, d.euid())
	if len(lines) > 0 {
		f, err := os.OpenFile(d.ConfigPath(name), os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return fmt.Errorf("buka config container: %w", err)
		}
		for _, line := range lines {
			_, _ = fmt.Fprintln(f, line)
		}
		_ = f.Close()
	}
	return nil
}

func (d *Driver) bridgeExists(name string) bool {
	if d.BridgeExists != nil {
		return d.BridgeExists(name)
	}
	_, err := os.Stat("/sys/class/net/" + name)
	return err == nil
}

// RenderAppendConfig baris konfigurasi tambahan yang di-append ke config
// hasil template. Urutan penting: baris terakhir menang untuk kunci yang sama.
func RenderAppendConfig(cfg CreateConfig, name string, bridgeUsable bool, euid int) []string {
	var lines []string
	lines = append(lines, "lxc.uts.name = "+name)
	if cfg.RootfsPath != "" {
		lines = append(lines, "lxc.rootfs.path = dir:"+cfg.RootfsPath)
	}
	if cfg.Bridge != "" && bridgeUsable {
		lines = append(lines,
			"lxc.net.0.type = veth",
			"lxc.net.0.link = "+cfg.Bridge,
			"lxc.net.0.flags = up",
		)
	} else {
		lines = append(lines, "lxc.net.0.type = none")
	}
	if cfg.Unprivileged {
		start := cfg.SubuidStart
		if start == 0 {
			start = 100000
		}
		count := cfg.SubuidCount
		if count == 0 {
			count = 65536
		}
		lines = append(lines,
			fmt.Sprintf("lxc.idmap = u 0 %d %d", start, count),
			fmt.Sprintf("lxc.idmap = g 0 %d %d", start, count),
		)
		if euid != 0 {
			// Kernel dengan apparmor_restrict_unprivileged_userns tidak bisa membuat
			// namespace AppArmor per-container dari proses tak berprivilege
			// (terbukti di spike ADR-0001); terima trade-off yang tercatat ini.
			lines = append(lines, "lxc.apparmor.profile = unconfined")
		}
	}
	if cfg.Cores > 0 {
		lines = append(lines, fmt.Sprintf("lxc.cgroup2.cpu.max = %d 100000", cfg.Cores*100000))
	}
	if cfg.MemoryMB > 0 {
		lines = append(lines,
			fmt.Sprintf("lxc.cgroup2.memory.max = %d", int64(cfg.MemoryMB)*1024*1024),
			"lxc.cgroup2.memory.swap.max = 0",
		)
	}
	return lines
}

// State membaca status container lewat lxc-info: running|stopped|frozen|starting|stopping|unknown.
func (d *Driver) State(ctx context.Context, name string) (string, error) {
	out, err := d.runner().Run(ctx, "lxc-info", "-n", name)
	if err != nil {
		if strings.Contains(out, "doesn't exist") {
			return "absent", nil
		}
		return "", fmt.Errorf("lxc-info %s: %w: %s", name, err, tailLines(out, 3))
	}
	return ParseState(out), nil
}

// ParseState mem-parse baris "State:" dari output lxc-info.
func ParseState(output string) string {
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "State:") {
			v := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(line, "State:")))
			switch v {
			case "running":
				return "running"
			case "frozen":
				return "frozen"
			case "starting":
				return "starting"
			case "stopping":
				return "stopping"
			case "aborting":
				return "stopped"
			default:
				return "stopped"
			}
		}
	}
	return "unknown"
}

// Start menjalankan container dan menunggu sampai RUNNING (maks 30 dtk).
func (d *Driver) Start(ctx context.Context, name string) error {
	out, err := d.runner().Run(ctx, "lxc-start", "-n", name, "-d")
	if err != nil {
		return fmt.Errorf("lxc-start %s: %w: %s", name, err, tailLines(out, 5))
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		state, err := d.State(ctx, name)
		if err == nil && state == "running" {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("container %s tidak mencapai RUNNING dalam 30 dtk (terakhir: %s)", name, mustState(d, ctx, name))
}

func mustState(d *Driver, ctx context.Context, name string) string {
	s, err := d.State(ctx, name)
	if err != nil {
		return "unknown"
	}
	return s
}

// Stop menghentikan container secara graceful (lxc-stop -t 60), lalu paksa bila perlu.
func (d *Driver) Stop(ctx context.Context, name string) error {
	state, err := d.State(ctx, name)
	if err != nil {
		return err
	}
	if state == "stopped" || state == "absent" {
		return nil
	}
	out, err := d.runner().Run(ctx, "lxc-stop", "-n", name, "-t", "60")
	if err != nil {
		return fmt.Errorf("lxc-stop %s: %w: %s", name, err, tailLines(out, 5))
	}
	deadline := time.Now().Add(70 * time.Second)
	for time.Now().Before(deadline) {
		if s, err := d.State(ctx, name); err == nil && (s == "stopped" || s == "absent") {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	// Paksa.
	if out, err := d.runner().Run(ctx, "lxc-stop", "-n", name, "-k"); err != nil {
		return fmt.Errorf("lxc-stop -k %s: %w: %s", name, err, tailLines(out, 5))
	}
	deadline = time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if s, err := d.State(ctx, name); err == nil && (s == "stopped" || s == "absent") {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("container %s tidak berhenti setelah SIGKILL", name)
}

// Freeze membekukan container.
func (d *Driver) Freeze(ctx context.Context, name string) error {
	out, err := d.runner().Run(ctx, "lxc-freeze", "-n", name)
	if err != nil {
		return fmt.Errorf("lxc-freeze %s: %w: %s", name, err, tailLines(out, 5))
	}
	return nil
}

// Unfreeze melanjutkan container yang beku.
func (d *Driver) Unfreeze(ctx context.Context, name string) error {
	out, err := d.runner().Run(ctx, "lxc-unfreeze", "-n", name)
	if err != nil {
		return fmt.Errorf("lxc-unfreeze %s: %w: %s", name, err, tailLines(out, 5))
	}
	return nil
}

// Destroy menghancurkan container (stop dulu bila hidup) dan membersihkan
// rootfs kustom di storage pool bila ada.
func (d *Driver) Destroy(ctx context.Context, name, customRootfs string) error {
	state, _ := d.State(ctx, name)
	if state == "running" || state == "frozen" {
		if err := d.Stop(ctx, name); err != nil {
			return err
		}
	}
	out, err := d.runner().Run(ctx, "lxc-destroy", "-n", name, "-f")
	if err != nil {
		return fmt.Errorf("lxc-destroy %s: %w: %s", name, err, tailLines(out, 5))
	}
	if customRootfs != "" {
		if err := os.RemoveAll(customRootfs); err != nil {
			return fmt.Errorf("bersihkan rootfs kustom %s: %w", customRootfs, err)
		}
	}
	return nil
}

func tailLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}
