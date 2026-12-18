package cloudinit

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderers(t *testing.T) {
	cfg := Config{
		VMID: 100, Hostname: "vm-uji", User: "debian",
		SSHKeys:    "ssh-ed25519 AAAA kunci1\n\nssh-rsa BBBB kunci2\n",
		IPConfig:   "dhcp",
		Nameserver: "1.1.1.1, 8.8.8.8",
		Packages:   "qemu-guest-agent\nhtop\n",
	}
	ud := RenderUserData(cfg)
	if !strings.HasPrefix(ud, "#cloud-config\n") || !strings.Contains(ud, "name: debian") || !strings.Contains(ud, "ssh-ed25519 AAAA kunci1") {
		t.Fatalf("user-data tidak sesuai:\n%s", ud)
	}
	if !strings.Contains(ud, "packages:\n  - qemu-guest-agent\n  - htop\n") {
		t.Fatalf("packages tidak sesuai:\n%s", ud)
	}
	md := RenderMetaData(cfg)
	if !strings.Contains(md, "instance-id: i-100") || !strings.Contains(md, "local-hostname: vm-uji") {
		t.Fatalf("meta-data: %s", md)
	}
	nc := RenderNetworkConfig(cfg)
	if !strings.Contains(nc, "dhcp4: true") || !strings.Contains(nc, "- 1.1.1.1") || !strings.Contains(nc, `name: "e*"`) {
		t.Fatalf("network-config: %s", nc)
	}
	// DHCP polos tanpa nameserver: jangan timpa jaringan bawaan image sama sekali.
	if got := RenderNetworkConfig(Config{IPConfig: "dhcp"}); got != "" {
		t.Fatalf("dhcp polos harus kosong, dapat: %q", got)
	}
	// Suntikan baris baru dari field user tidak boleh lolos menjadi direktif baru.
	evil := RenderUserData(Config{User: "root\npwned: true"})
	if strings.Contains(evil, "\npwned: true") {
		t.Fatalf("injeksi YAML lolos:\n%s", evil)
	}
}

func TestGenerateISORealTool(t *testing.T) {
	tool, err := exec.LookPath("genisoimage")
	if err != nil {
		tool, err = exec.LookPath("xorriso")
	}
	if err != nil {
		t.Skip("genisoimage/xorriso tidak ada di mesin uji — dilewati")
	}
	out := filepath.Join(t.TempDir(), "cidata.iso")
	if err := GenerateISO(Config{VMID: 101, Hostname: "vm-uji", User: "ubuntu", IPConfig: "dhcp"}, tool, out); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	// ISO9660 volume descriptor "CD001" berada di offset 32769.
	if len(data) < 32774 || string(data[32769:32774]) != "CD001" {
		t.Fatalf("berkas bukan ISO9660 yang valid (len=%d)", len(data))
	}
}

func TestRenderCloudInitInputs(t *testing.T) {
	// Password: masuk user pertama sebagai skalar quoted, expire false, ssh_pwauth aktif.
	ud := RenderUserData(Config{User: "ubuntu", Password: "rahasia123"})
	if !strings.Contains(ud, "    password: 'rahasia123'\n") ||
		!strings.Contains(ud, "    expire: false\n") ||
		!strings.Contains(ud, "ssh_pwauth: true\n") {
		t.Fatalf("password user-data tidak sesuai:\n%s", ud)
	}
	// Password dengan karakter khusus YAML tetap satu skalar utuh.
	udSpecial := RenderUserData(Config{User: "ubuntu", Password: "secret: 123 #x"})
	if !strings.Contains(udSpecial, "    password: 'secret: 123 #x'\n") {
		t.Fatalf("password khusus YAML terpotong/rusak:\n%s", udSpecial)
	}
	udQuote := RenderUserData(Config{User: "ubuntu", Password: "it's"})
	if !strings.Contains(udQuote, "    password: 'it''s'\n") {
		t.Fatalf("kutip tunggal pada password tidak di-escape:\n%s", udQuote)
	}
	// Tanpa password: tidak ada direktif sandi.
	if ud2 := RenderUserData(Config{User: "ubuntu"}); strings.Contains(ud2, "password:") || strings.Contains(ud2, "ssh_pwauth") {
		t.Fatalf("tanpa password tidak boleh ada direktif sandi:\n%s", ud2)
	}
	// Password tanpa user: blok users tidak ditulis (password tidak menggantung).
	if ud3 := RenderUserData(Config{Password: "rahasia123"}); strings.Contains(ud3, "password:") {
		t.Fatalf("password tanpa user harus diabaikan:\n%s", ud3)
	}
	// Injeksi lewat password tidak lolos.
	evil := RenderUserData(Config{User: "ubuntu", Password: "x\npwned: true"})
	if strings.Contains(evil, "\npwned: true") {
		t.Fatalf("injeksi YAML via password lolos:\n%s", evil)
	}
	// Statis dari ipconfig gaya Proxmox + nameserver + search domain.
	nc := RenderNetworkConfig(Config{
		IPConfig: "ip=10.0.0.5/24,gw=10.0.0.1", Nameserver: "1.1.1.1, 8.8.8.8", DNSDomain: "example.local",
	})
	for _, want := range []string{"dhcp4: false", "- 10.0.0.5/24", "gateway4: 10.0.0.1", "- 1.1.1.1", "- 8.8.8.8", "search:", "- example.local"} {
		if !strings.Contains(nc, want) {
			t.Fatalf("network-config statis kurang %q:\n%s", want, nc)
		}
	}
	// Hanya gw= tanpa ip= -> DHCP (tanpa addresses).
	ncGw := RenderNetworkConfig(Config{IPConfig: "gw=10.0.0.1"})
	if strings.Contains(ncGw, "addresses:") || !strings.Contains(ncGw, "dhcp4: true") {
		t.Fatalf("gw-saja harus DHCP:\n%s", ncGw)
	}
	// Idiom Proxmox ip=dhcp berarti DHCP, bukan alamat statis "dhcp".
	ncDhcp := RenderNetworkConfig(Config{IPConfig: "ip=dhcp"})
	if !strings.Contains(ncDhcp, "dhcp4: true") || strings.Contains(ncDhcp, "addresses:") {
		t.Fatalf("ip=dhcp harus DHCP:\n%s", ncDhcp)
	}
	// Domain saja pada DHCP tetap menghasilkan network-config berisi search.
	ncDom := RenderNetworkConfig(Config{IPConfig: "dhcp", DNSDomain: "example.local"})
	if !strings.Contains(ncDom, "search:") || !strings.Contains(ncDom, "- example.local") || !strings.Contains(ncDom, "dhcp4: true") {
		t.Fatalf("DHCP+domain saja harus menghasilkan search:\n%s", ncDom)
	}
	// YAML mentah lama tetap passthrough utuh (trim seperti perilaku lama).
	raw := "version: 2\nethernets:\n  eth0:\n    dhcp4: true\n"
	if got := RenderNetworkConfig(Config{IPConfig: raw}); got != strings.TrimSpace(raw)+"\n" {
		t.Fatalf("passthrough YAML berubah: %q", got)
	}
}
