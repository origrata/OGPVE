package hypervisor

import (
	"net/netip"
	"testing"
)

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
