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

func TestRenderUserDataUnchangedWithoutAutoinstall(t *testing.T) {
	cfg := Config{
		VMID: 100, Hostname: "vm-uji", User: "debian", Password: "rahasia",
		SSHKeys: "ssh-ed25519 AAAA kunci1", Packages: "htop",
	}
	want := "#cloud-config\n" +
		"hostname: vm-uji\n" +
		"users:\n" +
		"  - name: debian\n" +
		"    sudo: ALL=(ALL) NOPASSWD:ALL\n" +
		"    shell: /bin/bash\n" +
		"    no_user_group: true\n" +
		"    password: 'rahasia'\n" +
		"    expire: false\n" +
		"    ssh_authorized_keys:\n" +
		"      - ssh-ed25519 AAAA kunci1\n" +
		"ssh_pwauth: true\n" +
		"packages:\n" +
		"  - htop\n"
	if got := RenderUserData(cfg); got != want {
		t.Fatalf("user-data berubah tanpa autoinstall:\n--- dapat ---\n%s\n--- harap ---\n%s", got, want)
	}
}

// TestRenderUserDataNoUserGroup mengunci fix: cloud-init secara default membuat
// group bernama sama dengan user (UPG). Bila group itu sudah ada di image
// (kasus nyata: "admin" group sudah ada di Ubuntu noble), useradd gagal
// ("group admin exists") -> users_groups module FAIL -> user & SSH key tidak
// dibuat. no_user_group: true mencegah cloud-init membuat group user.
func TestRenderUserDataNoUserGroup(t *testing.T) {
	ud := RenderUserData(Config{User: "admin", SSHKeys: "ssh-ed25519 AAAA kunci"})
	if !strings.Contains(ud, "    no_user_group: true\n") {
		t.Fatalf("user-data harus menyetel no_user_group: true:\n%s", ud)
	}
}

func TestRenderAutoinstall(t *testing.T) {
	cfg := Config{
		VMID: 100, Hostname: "vm-uji", User: "ubuntu",
		PasswordHash: "$6$salt$hash", SSHKeys: "ssh-ed25519 AAAA uji", Packages: "curl\nhtop",
		Autoinstall: true,
	}
	ud := RenderUserData(cfg)
	for _, want := range []string{
		"autoinstall:\n",
		"  version: 1\n",
		"  identity:\n",
		"    hostname: vm-uji\n",
		"    username: ubuntu\n",
		"    password: $6$salt$hash\n",
		"  ssh:\n",
		"    install-server: true\n",
		"    authorized-keys:\n",
		"      - ssh-ed25519 AAAA uji\n",
		"  packages:\n",
		"    - curl\n",
		"    - htop\n",
	} {
		if !strings.Contains(ud, want) {
			t.Fatalf("user-data autoinstall tidak memuat %q:\n%s", want, ud)
		}
	}
	// Hostname kosong -> vm-<vmid>.
	cfg2 := Config{VMID: 107, User: "ubuntu", PasswordHash: "$6$salt$hash", Autoinstall: true}
	if ud2 := RenderUserData(cfg2); !strings.Contains(ud2, "    hostname: vm-107\n") {
		t.Fatalf("hostname default salah:\n%s", ud2)
	}
	// Tanpa user -> blok tidak ditulis sama sekali.
	cfg3 := Config{VMID: 100, Autoinstall: true, PasswordHash: "$6$salt$hash"}
	if ud3 := RenderUserData(cfg3); strings.Contains(ud3, "autoinstall:") {
		t.Fatalf("blok autoinstall ditulis tanpa user:\n%s", ud3)
	}
	// Tanpa hash -> identity tanpa baris password.
	cfg4 := Config{VMID: 100, User: "ubuntu", Autoinstall: true}
	if ud4 := RenderUserData(cfg4); !strings.Contains(ud4, "  identity:\n") || strings.Contains(ud4, "    password:") {
		t.Fatalf("identity tanpa hash salah:\n%s", ud4)
	}
}

func TestHashPassword(t *testing.T) {
	bin, err := exec.LookPath("openssl")
	if err != nil {
		t.Skip("openssl tidak ada di mesin uji — HashPassword dilewati")
	}
	h, err := HashPassword("rahasia: #123")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$6$") {
		t.Fatalf("format hash salah: %q", h)
	}
	parts := strings.Split(h, "$")
	if len(parts) != 4 {
		t.Fatalf("struktur hash salah: %q", h)
	}
	recompute := func(pw string) string {
		cmd := exec.Command(bin, "passwd", "-6", "-salt", parts[2], "-stdin")
		cmd.Stdin = strings.NewReader(pw)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	if recompute("rahasia: #123") != h {
		t.Fatal("hash tidak terverifikasi dengan sandi yang benar")
	}
	if recompute("salah") == h {
		t.Fatal("hash cocok dengan sandi yang salah")
	}
}

func TestHashPasswordRejectsNewlineAndMissingOpenSSL(t *testing.T) {
	if _, err := HashPassword("satu\ndua"); err == nil {
		t.Fatal("sandi berbaris baru harus ditolak")
	}
	t.Setenv("PATH", "")
	if _, err := HashPassword("rahasia123"); err == nil {
		t.Fatal("tanpa openssl di PATH harus error (bukan hash kosong diam-diam)")
	}
}
