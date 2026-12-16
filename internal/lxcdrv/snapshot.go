package lxcdrv

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// SnapshotInfo adalah satu snapshot LXC menurut lxc-snapshot -L.
type SnapshotInfo struct {
	Name    string // snap0, snap1, ...
	Path    string // direktori snaps induk
	Comment string
}

// ParseSnapshotList mem-parse output `lxc-snapshot -L -C`:
//
//	snap0 (/var/lib/lxc/<nama>/snaps) (komentar)
//	snap1 (/var/lib/lxc/<nama>/snaps) (null)
func ParseSnapshotList(output string) []SnapshotInfo {
	out := []SnapshotInfo{}
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line == "No snapshots" {
			continue
		}
		fields := strings.Fields(line)
		info := SnapshotInfo{Name: fields[0]}
		if i := strings.Index(line, "("); i >= 0 {
			if j := strings.Index(line[i:], ")"); j >= 0 {
				info.Path = line[i+1 : i+j]
			}
		}
		if i := strings.Index(line, ") ("); i >= 0 {
			comment := strings.TrimSuffix(line[i+3:], ")")
			if comment != "null" {
				info.Comment = comment
			}
		}
		out = append(out, info)
	}
	return out
}

// ListSnapshots memuat daftar snapshot LXC satu container.
func (d *Driver) ListSnapshots(ctx context.Context, name string) ([]SnapshotInfo, error) {
	out, err := d.runner().Run(ctx, "lxc-snapshot", "-n", name, "-L", "-C")
	if err != nil {
		return nil, fmt.Errorf("lxc-snapshot -L %s: %w: %s", name, err, tailLines(out, 3))
	}
	return ParseSnapshotList(out), nil
}

// SnapshotsDir direktori induk semua snap satu container.
func (d *Driver) SnapshotsDir(name string) string {
	return filepath.Join(d.ContainerDir(name), "snaps")
}

// SnapshotRootfsPath path rootfs satu snap LXC.
func (d *Driver) SnapshotRootfsPath(name, snap string) string {
	return filepath.Join(d.SnapshotsDir(name), snap, "rootfs")
}

func snapNumber(snap string) int {
	n, err := strconv.Atoi(strings.TrimPrefix(snap, "snap"))
	if err != nil {
		return -1
	}
	return n
}

func dirHasEntries(path string) bool {
	entries, err := os.ReadDir(path)
	return err == nil && len(entries) > 0
}

// CreateSnapshot membuat snapshot LXC baru dan mengembalikan nama snap-nya
// (snap0, snap1, ...; ditentukan LXC, dideteksi dari selisih daftar).
// Snapshot parsial/kosong — mis. karena kernel menolak mapped-root user-namespace
// (host dev) — dibersihkan dan dilaporkan sebagai error, tidak dibiarkan yatim.
func (d *Driver) CreateSnapshot(ctx context.Context, name, comment string) (string, error) {
	before, err := d.ListSnapshots(ctx, name)
	if err != nil {
		return "", err
	}
	beforeSet := map[string]bool{}
	for _, s := range before {
		beforeSet[s.Name] = true
	}

	cctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()

	args := []string{"-n", name}
	if comment != "" {
		f, err := os.CreateTemp("", "ogpve-lxc-snap-*.comment")
		if err != nil {
			return "", fmt.Errorf("buat berkas komentar snapshot: %w", err)
		}
		defer os.Remove(f.Name())
		if _, err := f.WriteString(comment); err != nil {
			_ = f.Close()
			return "", fmt.Errorf("tulis komentar snapshot: %w", err)
		}
		_ = f.Close()
		args = append(args, "-c", f.Name())
	}
	out, runErr := d.runLogged(cctx, "lxc-snapshot", args...)

	after, listErr := d.ListSnapshots(ctx, name)
	var fresh []string
	if listErr == nil {
		for _, s := range after {
			if !beforeSet[s.Name] {
				fresh = append(fresh, s.Name)
			}
		}
	}
	cleanupFresh := func() {
		for _, snap := range fresh {
			_ = d.DeleteSnapshot(ctx, name, snap)
		}
	}
	if runErr != nil {
		cleanupFresh()
		return "", fmt.Errorf("lxc-snapshot %s: %w: %s", name, runErr, tailLines(out, 5))
	}
	if len(fresh) == 0 {
		return "", fmt.Errorf("lxc-snapshot %s tidak menghasilkan snapshot baru", name)
	}
	sort.Slice(fresh, func(i, j int) bool { return snapNumber(fresh[i]) < snapNumber(fresh[j]) })
	snap := fresh[len(fresh)-1]
	if !dirHasEntries(d.SnapshotRootfsPath(name, snap)) {
		cleanupFresh()
		return "", fmt.Errorf("rootfs snapshot %s kosong — snapshot dibatalkan (lxc-snapshot gagal menyalin rootfs; pada mode unprivileged ini biasanya berarti kernel menolak user-namespace mapped-root)", snap)
	}
	return snap, nil
}

// DeleteSnapshot menghapus satu snapshot LXC.
func (d *Driver) DeleteSnapshot(ctx context.Context, name, snap string) error {
	out, err := d.runLogged(ctx, "lxc-snapshot", "-n", name, "-d", snap)
	if err != nil {
		return fmt.Errorf("lxc-snapshot -d %s %s: %w: %s", name, snap, err, tailLines(out, 5))
	}
	return nil
}

// RestoreSnapshot memulihkan snapshot ke container yang sama (in-place):
// container asli diganti salinan snapshot oleh LXC.
func (d *Driver) RestoreSnapshot(ctx context.Context, name, snap string) error {
	cctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	out, err := d.runLogged(cctx, "lxc-snapshot", "-n", name, "-r", snap, "-N", name)
	if err != nil {
		return fmt.Errorf("lxc-snapshot -r %s %s: %w: %s", name, snap, err, tailLines(out, 5))
	}
	return nil
}

// CopyContainer menggandakan container dengan lxc-copy (salinan penuh).
// Hasil parsial/kosong dibersihkan dan dilaporkan sebagai error.
func (d *Driver) CopyContainer(ctx context.Context, srcName, dstName string) error {
	cctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	out, err := d.runLogged(cctx, "lxc-copy", "-n", srcName, "-N", dstName)
	if err != nil {
		_ = d.cleanupPartialContainer(ctx, dstName)
		return fmt.Errorf("lxc-copy %s -> %s: %w: %s", srcName, dstName, err, tailLines(out, 5))
	}
	if !dirHasEntries(d.DefaultRootfsPath(dstName)) {
		_ = d.cleanupPartialContainer(ctx, dstName)
		return fmt.Errorf("rootfs hasil clone %s kosong — clone dibatalkan (lxc-copy gagal menyalin rootfs; pada mode unprivileged ini biasanya berarti kernel menolak user-namespace mapped-root)", dstName)
	}
	return nil
}

// runLogged menjalankan perintah lxc dengan log berkas (-o/-l INFO) karena
// tool lxc menulis error (mis. mapped-root user-namespace) ke sana, bukan ke
// stdout/stderr. Pada kegagalan, isi log ditambahkan ke output yang dikembalikan
// agar alasan kegagalan ikut tercantum di log task.
func (d *Driver) runLogged(ctx context.Context, name string, args ...string) (string, error) {
	f, err := os.CreateTemp("", "ogpve-lxc-*.log")
	if err != nil {
		return d.runner().Run(ctx, name, args...)
	}
	logPath := f.Name()
	_ = f.Close()
	defer os.Remove(logPath)
	full := append(append([]string{}, args...), "-o", logPath, "-l", "INFO")
	out, runErr := d.runner().Run(ctx, name, full...)
	if runErr != nil {
		if data, rerr := os.ReadFile(logPath); rerr == nil && len(data) > 0 {
			out += "\n" + string(data)
		}
	}
	return out, runErr
}

func (d *Driver) cleanupPartialContainer(ctx context.Context, name string) error {
	_, _ = d.runner().Run(ctx, "lxc-destroy", "-n", name, "-f")
	return os.RemoveAll(d.ContainerDir(name))
}

// FixConfig menulis ulang kepemilikan config pasca-copy/restore: semua baris
// lxc.uts.name/lxc.rootfs.path lama dibuang (lxc-copy mewarisi uts.name sumber,
// dan rootfs.path bisa menunjuk rootfs sumber), lalu baris yang benar ditulis
// di akhir berkas. Bila customRootfs kosong, tidak ada baris rootfs.path
// (rootfs di lokasi bawaan LXC).
func (d *Driver) FixConfig(name, customRootfs string) error {
	path := d.ConfigPath(name)
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("baca config %s: %w", path, err)
	}
	var lines []string
	for _, line := range strings.Split(string(data), "\n") {
		if key, _, found := strings.Cut(line, "="); found {
			key = strings.TrimSpace(key)
			if key == "lxc.uts.name" || key == "lxc.rootfs.path" {
				continue
			}
		}
		lines = append(lines, line)
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	lines = append(lines, "lxc.uts.name = "+name)
	if customRootfs != "" {
		lines = append(lines, "lxc.rootfs.path = dir:"+customRootfs)
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}

// ReplaceCustomRootfs memindahkan rootfs bawaan hasil copy/restore ke path
// storage pool kustom lalu memperbaiki config. Bila customRootfs kosong,
// cukup FixConfig. Pada rollback in-place, rootfs pool lama digantikan rootfs
// hasil restore.
func (d *Driver) ReplaceCustomRootfs(name, customRootfs string) error {
	if customRootfs == "" {
		return d.FixConfig(name, "")
	}
	def := d.DefaultRootfsPath(name)
	switch {
	case dirHasEntries(def):
		if err := os.RemoveAll(customRootfs); err != nil {
			return fmt.Errorf("ganti rootfs pool %s: %w", customRootfs, err)
		}
		if err := os.MkdirAll(filepath.Dir(customRootfs), 0o755); err != nil {
			return fmt.Errorf("buat direktori pool %s: %w", filepath.Dir(customRootfs), err)
		}
		if err := moveTree(def, customRootfs); err != nil {
			return err
		}
	case dirHasEntries(customRootfs):
		// lxc menempatkan rootfs langsung di path kustom — biarkan.
	default:
		return fmt.Errorf("rootfs bawaan %s tidak ditemukan untuk dipindah ke pool %s", def, customRootfs)
	}
	return d.FixConfig(name, customRootfs)
}

func moveTree(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := copyTree(src, dst); err != nil {
		return fmt.Errorf("pindah rootfs %s -> %s: %w", src, dst, err)
	}
	return os.RemoveAll(src)
}

// copyTree menyalin pohon berkas menjaga mode, symlink, dan mtime; kepemilikan
// dicoba dipertahankan (berhasil sebagai root; best-effort selain itu).
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			_ = os.Lchown(target, int(st.Uid), int(st.Gid))
		}
		switch {
		case entry.IsDir():
			if err := os.MkdirAll(target, info.Mode().Perm()); err != nil {
				return err
			}
			return os.Chmod(target, info.Mode().Perm())
		case entry.Type()&os.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			if err := os.Symlink(link, target); err != nil {
				return err
			}
			return nil
		case entry.Type().IsRegular():
			in, err := os.Open(path)
			if err != nil {
				return err
			}
			defer in.Close()
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, in); err != nil {
				_ = out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
			return os.Chtimes(target, info.ModTime(), info.ModTime())
		default:
			return nil // abaikan device/fifo/socket pada rootfs dir
		}
	})
}
