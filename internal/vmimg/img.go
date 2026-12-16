// Package vmimg membuat & menghapus berkas disk image VM di storage 'dir'.
// qcow2 dibuat dengan qemu-img (memvalidasi format dari awal); raw dibuat sparse.
package vmimg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ErrQemuImgMissing menandai qemu-img tidak ada di PATH host.
var ErrQemuImgMissing = errors.New("qemu-img tidak ditemukan di PATH host")

// Create membuat berkas disk kosong sebesar sizeGB pada path (parent dibuat).
func Create(path, format string, sizeGB int) error {
	if sizeGB <= 0 {
		return fmt.Errorf("ukuran disk harus > 0 GB")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	switch format {
	case "qcow2":
		return createQcow2(path, sizeGB)
	case "raw":
		return createRaw(path, sizeGB)
	default:
		return fmt.Errorf("format tidak dikenal: %s", format)
	}
}

func createRaw(path string, sizeGB int) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	// Truncate membuat berkas sparse: ukuran logis benar, blok fisik menyusul saat ditulis.
	return f.Truncate(int64(sizeGB) * 1024 * 1024 * 1024)
}

func createQcow2(path string, sizeGB int) error {
	bin, err := exec.LookPath("qemu-img")
	if err != nil {
		return ErrQemuImgMissing
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "create", "-f", "qcow2", path, fmt.Sprintf("%dG", sizeGB))
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("qemu-img create gagal: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Copy menyalin berkas sumber (hasil import) menjadi berkas disk baru.
func Copy(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	return out.Close()
}

// Convert menyalin citra sumber menjadi citra tujuan berformat dstFormat
// memakai qemu-img convert; tanpa qemu-img hanya salinan byte se-format yang boleh.
func Convert(srcPath, dstPath, srcFormat, dstFormat string) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	bin, lookErr := exec.LookPath("qemu-img")
	if lookErr != nil {
		if srcFormat == dstFormat {
			return Copy(srcPath, dstPath)
		}
		return ErrQemuImgMissing
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "convert", "-O", dstFormat, srcPath, dstPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		_ = os.Remove(dstPath)
		return fmt.Errorf("qemu-img convert gagal: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func runQemuImg(args ...string) error {
	bin, err := exec.LookPath("qemu-img")
	if err != nil {
		return ErrQemuImgMissing
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("qemu-img %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// SnapshotCreate membuat snapshot internal qcow2 bernama name pada satu berkas.
func SnapshotCreate(path, name string) error { return runQemuImg("snapshot", "-c", name, path) }

// SnapshotDelete menghapus snapshot internal dari satu berkas.
func SnapshotDelete(path, name string) error { return runQemuImg("snapshot", "-d", name, path) }

// SnapshotApply mengembalikan isi berkas ke keadaan snapshot bernama name.
func SnapshotApply(path, name string) error { return runQemuImg("snapshot", "-a", name, path) }

// SnapshotNames mem-parse `qemu-img snapshot -l` menjadi daftar nama tag.
func SnapshotNames(path string) ([]string, error) {
	bin, err := exec.LookPath("qemu-img")
	if err != nil {
		return nil, ErrQemuImgMissing
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "snapshot", "-l", path).Output()
	if err != nil {
		return nil, fmt.Errorf("qemu-img snapshot -l: %w", err)
	}
	var names []string
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] != "ID" && isDigits(fields[0]) {
			names = append(names, fields[1])
		}
	}
	return names, nil
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return len(s) > 0
}

// VirtualSizeGib membaca ukuran virtual berkas qcow2 (GB, dibulatkan ke atas)
// lewat qemu-img info; ukuran berkas qcow2 sendiri jauh lebih kecil dan menyesatkan.
func VirtualSizeGib(path string) int {
	bin, err := exec.LookPath("qemu-img")
	if err != nil {
		return 0
	}
	out, err := exec.Command(bin, "info", "--output=json", path).Output()
	if err != nil {
		return 0
	}
	var info struct {
		VirtualSize int64 `json:"virtual-size"`
	}
	if err := json.Unmarshal(out, &info); err != nil || info.VirtualSize <= 0 {
		return 0
	}
	return int((info.VirtualSize + (1 << 30) - 1) >> 30)
}

// Delete menghapus berkas disk (tidak error bila sudah tidak ada).
func Delete(path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
