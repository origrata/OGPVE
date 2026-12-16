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
