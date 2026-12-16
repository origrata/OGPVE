// Package vmimg membuat & menghapus berkas disk image VM di storage 'dir'.
// qcow2 dibuat dengan qemu-img (memvalidasi format dari awal); raw dibuat sparse.
package vmimg

import (
	"context"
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

// Delete menghapus berkas disk (tidak error bila sudah tidak ada).
func Delete(path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
