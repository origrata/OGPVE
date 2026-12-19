package hypervisor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ogpve/internal/vmimg"
)

// testGuardedClient: klien penjaga dengan kepercayaan sertifikat server uji
// (allowPrivate untuk loopback; produksi memakai newGuardedClient(false)).
func testGuardedClient(srv *httptest.Server, allowPrivate bool) *http.Client {
	c := newGuardedClient(allowPrivate)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	if tr, ok := c.Transport.(*http.Transport); ok {
		tr.TLSClientConfig = &tls.Config{RootCAs: pool}
	}
	return c
}

func TestValidateIP(t *testing.T) {
	for _, bad := range []string{"10.0.0.5", "172.16.0.1", "192.168.1.1", "127.0.0.1", "::1", "169.254.169.254", "fe80::1", "224.0.0.1", "0.0.0.0", "::ffff:10.0.0.1",
		"100.64.0.1", "0.0.0.1", "192.0.2.1", "198.18.0.1", "198.51.100.1", "203.0.113.1", "240.0.0.1", "255.255.255.255",
		"2001:db8::1", "100::1", "64:ff9b::a9fe:a9fe", "64:ff9b:1::a9fe:a9fe", "2002:a9fe:a9fe::1", "2001::ba3:7f00:1", "::127.0.0.1"} {
		ip := netip.MustParseAddr(bad)
		if err := validateIP(ip); err == nil {
			t.Fatalf("IP %s harus ditolak", bad)
		}
	}
	for _, good := range []string{"8.8.8.8", "1.1.1.1", "2001:4860:4860::8888"} {
		if err := validateIP(netip.MustParseAddr(good)); err != nil {
			t.Fatalf("IP publik %s harus lolos: %v", good, err)
		}
	}
}

func TestValidateImportURL(t *testing.T) {
	for _, bad := range []string{"http://example.com/x.qcow2", "https://user:pass@example.com/x.qcow2", "https:///x.qcow2", "ftp://example.com/x"} {
		if _, err := vmimg.ValidateImportURL(bad); err == nil {
			t.Fatalf("URL %q harus ditolak", bad)
		}
	}
	u, err := vmimg.ValidateImportURL("https://cloud-images.ubuntu.com/noble/current/noble-server-cloudimg-amd64.img")
	if err != nil {
		t.Fatal(err)
	}
	if got := vmimg.ImportFilenameFromURL(u); got != "noble-server-cloudimg-amd64.img" {
		t.Fatalf("filename turunan = %q", got)
	}
	if u2, _ := vmimg.ValidateImportURL("https://example.com/"); vmimg.ImportFilenameFromURL(u2) != "" {
		t.Fatal("URL tanpa basename harus menghasilkan nama kosong")
	}
}

func requireQemuImgHyper(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("qemu-img"); err != nil {
		t.Skip("qemu-img tidak ada di mesin uji — test import URL dilewati")
	}
}

func dirEntries(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, e := range ents {
		names = append(names, e.Name())
	}
	return names
}

func TestDownloadImport(t *testing.T) {
	requireQemuImgHyper(t)
	srcPath := filepath.Join(t.TempDir(), "src.qcow2")
	if err := vmimg.Create(srcPath, "qcow2", 1); err != nil {
		t.Fatal(err)
	}
	srcBytes, err := os.ReadFile(srcPath)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/img", func(w http.ResponseWriter, r *http.Request) {
		w.Write(srcBytes)
	})
	mux.HandleFunc("/junk", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "2097152")
		w.Write(bytes.Repeat([]byte("x"), 2<<20))
	})
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()
	client := testGuardedClient(srv, true)
	storagePath := t.TempDir()
	ctx := context.Background()

	finalPath, size, shaHex, err := downloadImport(ctx, client, storagePath, srv.URL+"/img", "baru.img", 20<<20, nil)
	if err != nil {
		t.Fatalf("downloadImport sukses gagal: %v", err)
	}
	got, err := os.ReadFile(finalPath)
	if err != nil || !bytes.Equal(got, srcBytes) {
		t.Fatalf("isi berkas final tidak sama (err=%v)", err)
	}
	sum := sha256.Sum256(srcBytes)
	if shaHex != hex.EncodeToString(sum[:]) || size != int64(len(srcBytes)) {
		t.Fatalf("sha/size salah: %s %d", shaHex, size)
	}
}

func TestDownloadImportFailures(t *testing.T) {
	requireQemuImgHyper(t)
	srcPath := filepath.Join(t.TempDir(), "src.qcow2")
	if err := vmimg.Create(srcPath, "qcow2", 1); err != nil {
		t.Fatal(err)
	}
	srcBytes, err := os.ReadFile(srcPath)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/img", func(w http.ResponseWriter, r *http.Request) { w.Write(srcBytes) })
	mux.HandleFunc("/junk", func(w http.ResponseWriter, r *http.Request) {
		w.Write(bytes.Repeat([]byte("x"), 2<<20))
	})
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()
	client := testGuardedClient(srv, true)
	ctx := context.Background()

	// HTTP 404 -> error, folder bersih.
	sp := t.TempDir()
	if _, _, _, err := downloadImport(ctx, client, sp, srv.URL+"/tidak-ada", "x.img", 20<<20, nil); err == nil {
		t.Fatal("HTTP 404 harus error")
	}
	if names := dirEntries(t, filepath.Join(sp, "import")); len(names) != 0 {
		t.Fatalf("folder tidak bersih setelah 404: %v", names)
	}

	// Cap ukuran -> error, folder bersih.
	sp = t.TempDir()
	if _, _, _, err := downloadImport(ctx, client, sp, srv.URL+"/img", "x.img", 1024, nil); err == nil {
		t.Fatal("melebihi cap harus error")
	}
	if names := dirEntries(t, filepath.Join(sp, "import")); len(names) != 0 {
		t.Fatalf("folder tidak bersih setelah cap: %v", names)
	}

	// Bentrok nama final -> error, berkas lama utuh.
	sp = t.TempDir()
	if err := os.MkdirAll(filepath.Join(sp, "import"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sp, "import", "baru.img"), []byte("lama"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := downloadImport(ctx, client, sp, srv.URL+"/img", "baru.img", 20<<20, nil); err == nil {
		t.Fatal("bentrok nama final harus error")
	}
	if got, _ := os.ReadFile(filepath.Join(sp, "import", "baru.img")); string(got) != "lama" {
		t.Fatalf("berkas lama berubah: %q", got)
	}
	if names := dirEntries(t, filepath.Join(sp, "import")); len(names) != 1 {
		t.Fatalf("temp tertinggal setelah bentrok: %v", names)
	}

	// Gagal probe (teks bernama .qcow2) -> error, folder bersih.
	sp = t.TempDir()
	if _, _, _, err := downloadImport(ctx, client, sp, srv.URL+"/junk", "rusak.qcow2", 20<<20, nil); err == nil {
		t.Fatal("berkas gagal probe harus error")
	}
	if names := dirEntries(t, filepath.Join(sp, "import")); len(names) != 0 {
		t.Fatalf("folder tidak bersih setelah gagal probe: %v", names)
	}
}

func TestDownloadImportRejectsBadInputs(t *testing.T) {
	requireQemuImgHyper(t)
	client := newGuardedClient(false)
	ctx := context.Background()
	sp := t.TempDir()

	if _, _, _, err := downloadImport(ctx, client, sp, "http://example.com/x.qcow2", "x.qcow2", 20<<20, nil); err == nil {
		t.Fatal("URL http harus ditolak downloadImport")
	}
	if _, _, _, err := downloadImport(ctx, client, sp, "https://example.com/x.qcow2", "../escape.qcow2", 20<<20, nil); err == nil {
		t.Fatal("filename traversal harus ditolak downloadImport")
	}
	if _, err := os.Stat(filepath.Join(sp, "escape.qcow2")); !os.IsNotExist(err) {
		t.Fatal("berkas lolos ke luar folder import")
	}
}

func TestSsrfDialContextRejectsLoopback(t *testing.T) {
	dial := ssrfDialContext(&net.Dialer{Timeout: 2 * time.Second}, false)
	for _, addr := range []string{"127.0.0.1:443", "[::1]:443", "localhost:443"} {
		conn, err := dial(context.Background(), "tcp", addr)
		if err == nil {
			conn.Close()
			t.Fatalf("dial %s harus ditolak", addr)
		}
		if !strings.Contains(err.Error(), "bukan alamat publik") {
			t.Fatalf("dial %s: error tak terduga: %v", addr, err)
		}
	}
}

func TestDownloadImportRedirectGuards(t *testing.T) {
	requireQemuImgHyper(t)
	srcPath := filepath.Join(t.TempDir(), "src.qcow2")
	if err := vmimg.Create(srcPath, "qcow2", 1); err != nil {
		t.Fatal(err)
	}
	srcBytes, err := os.ReadFile(srcPath)
	if err != nil {
		t.Fatal(err)
	}
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/img", func(w http.ResponseWriter, r *http.Request) { w.Write(srcBytes) })
	mux.HandleFunc("/redir-http", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1/x.img", http.StatusFound)
	})
	mux.HandleFunc("/redir-private", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://"+r.Host+"/img", http.StatusFound)
	})
	for i := 0; i < 5; i++ {
		next := "/img"
		if i < 4 {
			next = "/chain" + string(rune('1'+i))
		}
		n := next
		mux.HandleFunc("/chain"+string(rune('0'+i)), func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, n, http.StatusFound)
		})
	}
	srv = httptest.NewTLSServer(mux)
	defer srv.Close()
	// allowPrivate=true: server uji sendiri di loopback. Penolakan IP privat
	// pada kaki redirect adalah jalur dialer yang sama — dipin langsung oleh
	// TestSsrfDialContextRejectsLoopback.
	client := testGuardedClient(srv, true)
	ctx := context.Background()

	if _, _, _, err := downloadImport(ctx, client, t.TempDir(), srv.URL+"/redir-http", "x.img", 20<<20, nil); err == nil || !strings.Contains(err.Error(), "non-https") {
		t.Fatalf("redirect http harus ditolak: %v", err)
	}
	if _, _, _, err := downloadImport(ctx, client, t.TempDir(), srv.URL+"/chain0", "x.img", 20<<20, nil); err != nil {
		t.Fatalf("rantai tepat 5 redirect harus berhasil: %v", err)
	}
}

func TestSweepDownloadTemps(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "import")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".download-abc123", ".download-def456", ".upload-xyz789", "master.qcow2"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	n := sweepDownloadTempsInDir(dir)
	if n != 2 {
		t.Fatalf("tersapu = %d, harap 2", n)
	}
	names := dirEntries(t, dir)
	if len(names) != 2 {
		t.Fatalf("sisa berkas = %v, harap .upload-xyz789 + master.qcow2", names)
	}
}
