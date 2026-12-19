// Package vmimg membuat & menghapus berkas disk image VM di storage 'dir'.
// qcow2 dibuat dengan qemu-img (memvalidasi format dari awal); raw dibuat sparse.
package vmimg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path"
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

// Resize mengubah ukuran virtual berkas disk yang sudah ada ke sizeGB GiB.
// Berkas tidak ada adalah error (tidak pernah membuat berkas baru di sini).
// Untuk qcow2, shrink otomatis memakai --shrink (rollback handler resize).
func Resize(path, format string, sizeGB int) error {
	if sizeGB <= 0 {
		return fmt.Errorf("ukuran resize harus positif: %d", sizeGB)
	}
	switch format {
	case "qcow2":
		args := []string{"resize"}
		if cur := VirtualSizeGib(path); cur > 0 && sizeGB < cur {
			args = append(args, "--shrink")
		} else if cur == 0 {
			// qemu-img info gagal (berkas hilang/rusak): biarkan resize yang menilai.
			if _, err := os.Stat(path); err != nil {
				return err
			}
		}
		args = append(args, path, fmt.Sprintf("%dG", sizeGB))
		return runQemuImg(args...)
	case "raw":
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		return f.Truncate(int64(sizeGB) << 30)
	default:
		return fmt.Errorf("format resize tidak didukung: %s", format)
	}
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

// probeDiskImage memverifikasi berkas upload benar-benar disk image:
// format yang diprobe harus sama dengan yang diharapkan dari magic/ekstensi
// (meniru detectImportFormat), tanpa backing file, qcow2 harus lolos
// `qemu-img check`, dan ukuran virtual >= 1 MiB. Keterbatasan yang diterima:
// raw (.img/.raw) tidak punya magic, jadi berkas sampah >= 1 MiB tetap lolos
// sebagai raw — batas ukuran hanya menangkap sampah kecil.
func ProbeDiskImage(path, filename string) error {
	expected, err := ExpectedImportFormat(path, filename)
	if err != nil {
		return err
	}
	out, err := exec.Command("qemu-img", "info", "--output=json", "-f", expected, path).Output()
	if err != nil {
		return err
	}
	var info struct {
		Format          string `json:"format"`
		VirtualSize     int64  `json:"virtual-size"`
		BackingFilename string `json:"backing-filename"`
	}
	if err := json.Unmarshal(out, &info); err != nil {
		return err
	}
	if info.Format != expected {
		return fmt.Errorf("format terbaca %q, diharapkan %q", info.Format, expected)
	}
	if info.BackingFilename != "" {
		return fmt.Errorf("citra rantai dengan backing file %q tidak didukung", info.BackingFilename)
	}
	if info.VirtualSize < 1<<20 {
		return fmt.Errorf("ukuran virtual %d byte di bawah 1 MiB", info.VirtualSize)
	}
	if expected == "qcow2" {
		if err := exec.Command("qemu-img", "check", path).Run(); err != nil {
			return err
		}
	}
	return nil
}

// expectedImportFormat menentukan format yang diharapkan dari isi + nama
// berkas, mengikuti detectImportFormat: magic qcow2 menang atas ekstensi.
func ExpectedImportFormat(path, filename string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	magic := make([]byte, 4)
	if _, err := f.Read(magic); err == nil && string(magic) == "QFI\xfb" {
		return "qcow2", nil
	}
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".qcow2":
		return "qcow2", nil
	case ".raw", ".img":
		return "raw", nil
	case ".vmdk":
		return "vmdk", nil
	default:
		return "", errors.New("format berkas import tidak didukung: " + filename)
	}
}

// ValidateUploadFilename memvalidasi nama berkas konten storage per kind.
func ValidateUploadFilename(kind, filename string) error {
	if filename == "" || filename != filepath.Base(filename) || strings.ContainsAny(filename, "/\\\n\r") {
		return errors.New("filename tidak valid (hanya nama berkas polos)")
	}
	ext := strings.ToLower(filepath.Ext(filename))
	switch kind {
	case "iso":
		if ext != ".iso" {
			return errors.New("kind=iso hanya menerima .iso")
		}
	case "import":
		switch ext {
		case ".qcow2", ".raw", ".img", ".vmdk":
		default:
			return errors.New("kind=import menerima .qcow2/.raw/.img/.vmdk")
		}
	default:
		return fmt.Errorf("kind tidak dikenal: %s", kind)
	}
	return nil
}

// validateImportURL memastikan URL layak untuk diunduh server: skema https,
// host ada, tanpa userinfo.
func ValidateImportURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("URL tidak valid: %w", err)
	}
	if u.Scheme != "https" {
		return nil, errors.New("hanya URL https yang diizinkan")
	}
	if u.User != nil {
		return nil, errors.New("URL dengan userinfo ditolak")
	}
	if u.Hostname() == "" {
		return nil, errors.New("URL tanpa host")
	}
	return u, nil
}

// importFilenameFromURL menurunkan nama berkas dari basename path URL;
// kosong bila path tidak punya basename berkas.
func ImportFilenameFromURL(u *url.URL) string {
	base := path.Base(u.Path)
	if base == "." || base == "/" {
		return ""
	}
	return base
}
