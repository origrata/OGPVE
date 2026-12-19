package hypervisor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"ogpve/internal/vmimg"
)

// testGuardedClient: klien penjaga dengan kepercayaan sertifikat server uji
// (allowPrivate untuk loopback; produksi memakai newGuardedClient(false)).
func testGuardedClient(srv *httptest.Server) *http.Client {
	c := newGuardedClient(true)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	if tr, ok := c.Transport.(*http.Transport); ok {
		tr.TLSClientConfig = &tls.Config{RootCAs: pool}
	}
	return c
}

func TestValidateIP(t *testing.T) {
	for _, bad := range []string{"10.0.0.5", "172.16.0.1", "192.168.1.1", "127.0.0.1", "::1", "169.254.169.254", "fe80::1", "224.0.0.1", "0.0.0.0", "::ffff:10.0.0.1"} {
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
		if _, err := validateImportURL(bad); err == nil {
			t.Fatalf("URL %q harus ditolak", bad)
		}
	}
	u, err := validateImportURL("https://cloud-images.ubuntu.com/noble/current/noble-server-cloudimg-amd64.img")
	if err != nil {
		t.Fatal(err)
	}
	if got := importFilenameFromURL(u); got != "noble-server-cloudimg-amd64.img" {
		t.Fatalf("filename turunan = %q", got)
	}
	if u2, _ := validateImportURL("https://example.com/"); importFilenameFromURL(u2) != "" {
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
	client := testGuardedClient(srv)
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
	client := testGuardedClient(srv)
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
