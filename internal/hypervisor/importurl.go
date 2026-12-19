package hypervisor

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ogpve/internal/db"
	"ogpve/internal/task"
	"ogpve/internal/vmimg"
)

// validateIP menolak alamat non-publik: privat, loopback, link-local,
// multicast, unspecified — termasuk bentuk IPv4-mapped IPv6 dan seluruh
// rentang khusus IANA (CGNAT, dokumentasi, benchmark, 6to4/NAT64/Teredo,
// sisaan IPv4-compatible) yang tidak tertangkap predikat bawaan netip.
func validateIP(ip netip.Addr) error {
	ip = ip.Unmap()
	if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalMulticast() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() {
		return fmt.Errorf("alamat %s bukan alamat publik", ip.String())
	}
	for _, pfx := range deniedPrefixes {
		if pfx.Contains(ip) {
			return fmt.Errorf("alamat %s bukan alamat publik", ip.String())
		}
	}
	return nil
}

var deniedPrefixes = []netip.Prefix{
	// IPv4 khusus (RFC 6890 dkk.)
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	// IPv6 khusus: sisaan kompatibel-IPv4 ::/96 (post-Unmap), NAT64, 6to4, Teredo, dokumentasi
	netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001::/32"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
}

// ssrfDialContext me-resolve host lalu hanya men-dial IP yang lolos validateIP
// (kecuali allowPrivate untuk test lokal). Validasi dan dial terjadi dalam
// panggilan yang sama, sehingga DNS rebinding tidak punya celah TOCTOU.
func ssrfDialContext(dialer *net.Dialer, allowPrivate bool) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if ip, perr := netip.ParseAddr(host); perr == nil {
			if !allowPrivate {
				if err := validateIP(ip); err != nil {
					return nil, fmt.Errorf("host %s: %w", host, err)
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		}
		addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		var lastErr error
		for _, a := range addrs {
			ip, ok := netip.AddrFromSlice(a.IP)
			if !ok {
				continue
			}
			if !allowPrivate {
				if err := validateIP(ip); err != nil {
					lastErr = err
					continue
				}
			}
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		if lastErr != nil {
			return nil, fmt.Errorf("host %s: %w", host, lastErr)
		}
		return nil, fmt.Errorf("host %s tidak ter-resolve", host)
	}
}

// newGuardedClient membuat klien HTTP untuk unduhan import: dialer penjaga
// SSRF, tanpa proxy lingkungan, redirect maks 5 dan wajib https.
// Verifikasi sertifikat default tetap aktif.
func newGuardedClient(allowPrivate bool) *http.Client {
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Client{
		Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         ssrfDialContext(dialer, allowPrivate),
			TLSHandshakeTimeout: 15 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 5 {
				return errors.New("redirect melebihi 5 kali")
			}
			if req.URL.Scheme != "https" {
				return errors.New("redirect ke skema non-https ditolak")
			}
			if req.URL.User != nil {
				return errors.New("redirect dengan userinfo ditolak")
			}
			return nil
		},
	}
}

// maxImportBytes membatasi satu unduhan import URL (samakan batas upload manual).
const maxImportBytes = 20 << 30

type importURLParams struct {
	StorageID int64  `json:"storage_id"`
	URL       string `json:"url"`
	Filename  string `json:"filename"`
}

// progressWriter meneruskan progres persen ke callback saat berubah.
type progressWriter struct {
	w          io.Writer
	contentLen int64
	written    int64
	lastPct    int
	progress   func(int)
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.written += int64(n)
	if p.progress != nil && p.contentLen > 0 {
		pct := int(p.written * 100 / p.contentLen)
		if pct > 100 {
			pct = 100
		}
		if pct != p.lastPct {
			p.lastPct = pct
			p.progress(pct)
		}
	}
	return n, err
}

// downloadImport mengunduh rawurl ke folder import/ storagePath dengan nama
// filename: stream ke berkas temp (dibatasi maxBytes), probe disk image,
// lalu rename ke nama final. Bentrok nama final (termasuk yang muncul selama
// unduhan) adalah error dan berkas lama tidak disentuh. Pada error apa pun
// berkas temp dibersihkan; tidak ada berkas final baru yang tertinggal.
func downloadImport(ctx context.Context, client *http.Client, storagePath, rawurl, filename string, maxBytes int64, progress func(int)) (string, int64, string, error) {
	// Params task tidak dipercaya: validasi ulang di sini (endpoint khusus
	// juga memvalidasi, tetapi handler tidak boleh bergantung padanya).
	if _, err := vmimg.ValidateImportURL(rawurl); err != nil {
		return "", 0, "", err
	}
	if err := vmimg.ValidateUploadFilename("import", filename); err != nil {
		return "", 0, "", err
	}
	dir := filepath.Join(storagePath, "import")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", 0, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawurl, nil)
	if err != nil {
		return "", 0, "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", 0, "", fmt.Errorf("unduh gagal: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", 0, "", fmt.Errorf("unduh gagal: HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		return "", 0, "", fmt.Errorf("ukuran konten %d byte melebihi batas %d byte", resp.ContentLength, maxBytes)
	}

	rnd := make([]byte, 8)
	_, _ = rand.Read(rnd)
	tmpPath := filepath.Join(dir, ".download-"+hex.EncodeToString(rnd))
	tmp, err := os.Create(tmpPath)
	if err != nil {
		return "", 0, "", err
	}
	cleanupTmp := func() { _ = tmp.Close(); _ = os.Remove(tmpPath) }

	hash := sha256.New()
	pw := &progressWriter{w: io.MultiWriter(tmp, hash), contentLen: resp.ContentLength, progress: progress}
	size, err := io.Copy(pw, io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		cleanupTmp()
		return "", 0, "", fmt.Errorf("unduh terputus: %w", err)
	}
	if size > maxBytes {
		cleanupTmp()
		return "", 0, "", fmt.Errorf("ukuran melebihi batas %d byte", maxBytes)
	}
	if size == 0 {
		cleanupTmp()
		return "", 0, "", errors.New("respons kosong")
	}
	if err := tmp.Sync(); err != nil {
		cleanupTmp()
		return "", 0, "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", 0, "", err
	}
	if err := vmimg.ProbeDiskImage(tmpPath, filename); err != nil {
		_ = os.Remove(tmpPath)
		return "", 0, "", fmt.Errorf("berkas unduhan bukan disk image yang valid: %w", err)
	}
	finalPath := filepath.Join(dir, filename)
	// Defense-in-depth: path final wajib tepat di dalam folder import/.
	rel, err := filepath.Rel(dir, finalPath)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		_ = os.Remove(tmpPath)
		return "", 0, "", errors.New("path final di luar folder import")
	}
	// Link bersifat atomik terhadap nama yang sudah ada (EEXIST), menutup
	// race Stat->Rename; rename biasa POSIX dapat menimpa berkas pemenang.
	if err := os.Link(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		if errors.Is(err, os.ErrExist) {
			return "", 0, "", errors.New("berkas dengan nama itu sudah ada di disk storage")
		}
		return "", 0, "", err
	}
	_ = os.Remove(tmpPath)
	return finalPath, size, hex.EncodeToString(hash.Sum(nil)), nil
}

// handleImportURL mengeksekusi task storage.import-url: unduh dari URL,
// probe, lalu daftarkan master kind import. Error di langkah mana pun
// membatalkan pendaftaran (berkas final dihapus bila DB gagal mendaftar).
func (m *Manager) handleImportURL(tc *task.Context) error {
	var p importURLParams
	if err := json.Unmarshal([]byte(tc.Task().ParamsJSON), &p); err != nil {
		return err
	}
	st, err := m.Store.GetStorage(tc.Ctx(), p.StorageID)
	if err != nil {
		return fmt.Errorf("storage %d tidak ditemukan: %w", p.StorageID, err)
	}
	if !st.Enabled {
		return errors.New("storage nonaktif")
	}
	finalPath, size, shaHex, err := downloadImport(tc.Ctx(), newGuardedClient(false), st.Path, p.URL, p.Filename, maxImportBytes, tc.Progress)
	if err != nil {
		return err
	}
	if _, err := m.Store.AddStorageFile(tc.Ctx(), db.StorageFile{
		StorageID: p.StorageID, Kind: "import", Filename: p.Filename, SizeBytes: size, SHA256: shaHex,
	}); err != nil {
		_ = os.Remove(finalPath)
		return fmt.Errorf("gagal mendaftarkan berkas import: %w", err)
	}
	tc.Log("master import terdaftar: %s (%d byte)", p.Filename, size)
	tc.Progress(100)
	return nil
}

// sweepDownloadTempsInDir menghapus berkas temp unduhan (.download-*) di satu
// folder import/ dan mengembalikan jumlah yang terhapus. Berkas .upload-*
// milik proses API tidak disentuh (upload manual berjalan di proses lain).
func sweepDownloadTempsInDir(dir string) int {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range ents {
		if e.IsDir() || !strings.HasPrefix(e.Name(), ".download-") {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err == nil {
			n++
		}
	}
	return n
}

// SweepDownloadTemps membersihkan temp unduhan yatim di semua storage —
// dipanggil agent saat startup, sebelum worker mulai meng-claim task,
// sehingga tidak ada unduhan aktif yang tersapu.
func SweepDownloadTemps(ctx context.Context, store *db.Store) error {
	storages, err := store.ListStorages(ctx)
	if err != nil {
		return err
	}
	total := 0
	for _, st := range storages {
		total += sweepDownloadTempsInDir(filepath.Join(st.Path, "import"))
	}
	if total > 0 {
		fmt.Printf("sweep: %d berkas temp unduhan yatim dibersihkan\n", total)
	}
	return nil
}
