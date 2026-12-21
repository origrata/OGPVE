// Package cloudinit membuat ISO cloud-init (datasource NoCloud) dari
// konfigurasi VM dengan tool genisoimage/xorriso yang tersedia di host.
package cloudinit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Config adalah input pembuatan ISO.
type Config struct {
	VMID       int
	Hostname   string
	User       string
	Password   string // kata sandi user pertama (plaintext; kosong = tanpa sandi)
	SSHKeys    string // satu kunci per baris
	IPConfig   string // "dhcp" (default), "ip=<addr>/<prefix>,gw=<gw>", atau YAML network-config mentah
	Nameserver string // daftar IP DNS, pisah koma/spasi
	DNSDomain  string // domain pencarian DNS (nameservers.search)
	Packages   string // satu paket apt per baris (cloud-init `packages:`)
	// Autoinstall mengaktifkan blok autoinstall subiquity pada user-data;
	// PasswordHash adalah sandi ter-hash SHA512-crypt untuk blok identity.
	Autoinstall  bool
	PasswordHash string
}

// HashPassword menghitung hash SHA512-crypt ($6$) lewat `openssl passwd -6`
// dengan salt acak; dipakai blok autoinstall subiquity. Sandi berisi baris
// baru ditolak: `openssl passwd -stdin` akan me-hash tiap baris menjadi
// banyak hash yang tidak valid sebagai satu sandi.
func HashPassword(plaintext string) (string, error) {
	if strings.ContainsAny(plaintext, "\n\r") {
		return "", errors.New("sandi tidak boleh mengandung baris baru")
	}
	bin, err := exec.LookPath("openssl")
	if err != nil {
		return "", err
	}
	saltBytes := make([]byte, 8)
	if _, err := rand.Read(saltBytes); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "passwd", "-6", "-salt", hex.EncodeToString(saltBytes), "-stdin")
	cmd.Stdin = strings.NewReader(plaintext)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("openssl passwd gagal: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// sanitizeYAMLValue membuang karakter baris-baru dari nilai skalar agar tidak
// bisa menyuntikkan direktif YAML tambahan lewat field konfigurasi.
func sanitizeYAMLValue(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	return strings.TrimSpace(s)
}

// RenderUserData menghasilkan isi user-data.
func RenderUserData(cfg Config) string {
	var b strings.Builder
	b.WriteString("#cloud-config\n")
	hostname := sanitizeYAMLValue(cfg.Hostname)
	if hostname != "" {
		fmt.Fprintf(&b, "hostname: %s\n", hostname)
	}
	user := sanitizeYAMLValue(cfg.User)
	password := sanitizeYAMLValue(cfg.Password)
	if user != "" {
		b.WriteString("users:\n")
		fmt.Fprintf(&b, "  - name: %s\n", user)
		fmt.Fprintf(&b, "    sudo: ALL=(ALL) NOPASSWD:ALL\n")
		b.WriteString("    shell: /bin/bash\n")
		// no_user_group: jangan buat group bernama sama dengan user (UPG). Bila
		// group itu sudah ada di image guest (kasus nyata: group "admin" sudah
		// ada di Ubuntu noble), useradd gagal -> users_groups FAIL -> user & SSH
		// key tidak dibuat -> akses VM mustahil.
		b.WriteString("    no_user_group: true\n")
		if password != "" {
			// Skalar quoted: sandi bebas mengandung ': ', '#', atau nilai
			// yang terbaca sebagai int/bool YAML tanpa merusak user-data.
			quoted := "'" + strings.ReplaceAll(password, "'", "''") + "'"
			fmt.Fprintf(&b, "    password: %s\n", quoted)
			b.WriteString("    expire: false\n")
		}
		keys := sshKeyLines(cfg.SSHKeys)
		if len(keys) > 0 {
			b.WriteString("    ssh_authorized_keys:\n")
			for _, k := range keys {
				fmt.Fprintf(&b, "      - %s\n", sanitizeYAMLValue(k))
			}
		}
	}
	if user != "" && password != "" {
		b.WriteString("ssh_pwauth: true\n")
	}
	if pkgs := sshKeyLines(cfg.Packages); len(pkgs) > 0 {
		b.WriteString("packages:\n")
		for _, p := range pkgs {
			fmt.Fprintf(&b, "  - %s\n", sanitizeYAMLValue(p))
		}
	}
	renderAutoinstall(&b, cfg)
	return b.String()
}

// renderAutoinstall menambahkan blok autoinstall subiquity (versi 1) dari
// field existing, hanya bila aktif dan user terisi.
func renderAutoinstall(b *strings.Builder, cfg Config) {
	user := sanitizeYAMLValue(cfg.User)
	if !cfg.Autoinstall || user == "" {
		return
	}
	hostname := sanitizeYAMLValue(cfg.Hostname)
	if hostname == "" {
		hostname = fmt.Sprintf("vm-%d", cfg.VMID)
	}
	b.WriteString("autoinstall:\n")
	b.WriteString("  version: 1\n")
	b.WriteString("  identity:\n")
	fmt.Fprintf(b, "    hostname: %s\n", hostname)
	fmt.Fprintf(b, "    username: %s\n", user)
	if h := sanitizeYAMLValue(cfg.PasswordHash); h != "" {
		fmt.Fprintf(b, "    password: %s\n", h)
	}
	if keys := sshKeyLines(cfg.SSHKeys); len(keys) > 0 {
		b.WriteString("  ssh:\n")
		b.WriteString("    install-server: true\n")
		b.WriteString("    authorized-keys:\n")
		for _, k := range keys {
			fmt.Fprintf(b, "      - %s\n", sanitizeYAMLValue(k))
		}
	}
	if pkgs := sshKeyLines(cfg.Packages); len(pkgs) > 0 {
		b.WriteString("  packages:\n")
		for _, p := range pkgs {
			fmt.Fprintf(b, "    - %s\n", sanitizeYAMLValue(p))
		}
	}
}

// RenderMetaData menghasilkan isi meta-data.
func RenderMetaData(cfg Config) string {
	hostname := sanitizeYAMLValue(cfg.Hostname)
	if hostname == "" {
		hostname = fmt.Sprintf("vm-%d", cfg.VMID)
	}
	return fmt.Sprintf("instance-id: i-%d\nlocal-hostname: %s\n", cfg.VMID, hostname)
}

// RenderNetworkConfig menghasilkan network-config (versi 2), atau "" bila
// tidak perlu menimpa jaringan bawaan image. Untuk DHCP polos kita sengaja
// tidak menulis berkas: image Ubuntu memakai nama interface prediktif
// (ens3/enp0s3) yang tidak cocok dengan tebakan "eth0" — menimpanya membuat
// guest tanpa IP (terbukti di live M10). Bila nameserver diminta, pakai
// match wildcard "e*" agar semua nama interface e* tercakup.
func RenderNetworkConfig(cfg Config) string {
	ip := strings.TrimSpace(cfg.IPConfig)
	ns := sanitizeYAMLValue(cfg.Nameserver)
	domain := sanitizeYAMLValue(cfg.DNSDomain)
	if kv, ok := parseIPConfigKV(ip); ok {
		ipAddr := kv["ip"]
		if ipAddr == "dhcp" {
			ipAddr = "" // idiom Proxmox ip=dhcp berarti DHCP
		}
		return renderNetplan(ipAddr, kv["gw"], ns, domain)
	}
	if ip != "" && ip != "dhcp" {
		return ip + "\n"
	}
	if ns == "" && domain == "" {
		return ""
	}
	return renderNetplan("", "", ns, domain)
}

// parseIPConfigKV mem-parsing ipconfig gaya Proxmox "ip=10.0.0.5/24,gw=10.0.0.1".
// Hanya string satu baris tanpa spasi yang pasangan pertamanya berkey ip/gw
// yang dianggap format terstruktur; sisanya bukan format ini (YAML mentah dsb).
func parseIPConfigKV(s string) (map[string]string, bool) {
	if s == "" || strings.ContainsAny(s, " \t\n\r") || !strings.Contains(s, "=") {
		return nil, false
	}
	out := map[string]string{}
	for i, pair := range strings.Split(s, ",") {
		k, v, found := strings.Cut(pair, "=")
		if !found {
			return nil, false
		}
		if i == 0 && k != "ip" && k != "gw" {
			return nil, false
		}
		out[k] = v
	}
	return out, true
}

// renderNetplan menghasilkan network-config v2 untuk semua interface e*.
// ipAddr kosong berarti DHCP (gateway diabaikan); nameservers/search hanya
// ditulis bila isiannya ada.
func renderNetplan(ipAddr, gw, ns, domain string) string {
	var b strings.Builder
	b.WriteString("version: 2\nethernets:\n  id0:\n    match:\n      name: \"e*\"\n")
	if ipAddr != "" {
		b.WriteString("    dhcp4: false\n    addresses:\n")
		fmt.Fprintf(&b, "      - %s\n", sanitizeYAMLValue(ipAddr))
		if gw != "" {
			fmt.Fprintf(&b, "    gateway4: %s\n", sanitizeYAMLValue(gw))
		}
	} else {
		b.WriteString("    dhcp4: true\n")
	}
	parts := strings.FieldsFunc(ns, func(r rune) bool { return r == ' ' || r == ',' })
	if len(parts) > 0 || domain != "" {
		b.WriteString("    nameservers:\n")
		if len(parts) > 0 {
			b.WriteString("      addresses:\n")
			for _, p := range parts {
				fmt.Fprintf(&b, "        - %s\n", sanitizeYAMLValue(p))
			}
		}
		if domain != "" {
			b.WriteString("      search:\n")
			fmt.Fprintf(&b, "        - %s\n", domain)
		}
	}
	return b.String()
}

func sshKeyLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
	}
	return out
}

// GenerateISO menulis user-data/meta-data/network-config ke direktori sementara
// lalu mengemasnya menjadi ISO NoCloud (volume label "cidata") memakai tool.
// tool adalah path biner absolut (dicari pemanggil dengan exec.LookPath).
func GenerateISO(cfg Config, tool, outPath string) error {
	if tool == "" {
		return fmt.Errorf("tool pembuat ISO tidak diberikan")
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	tmpDir, err := os.MkdirTemp("", "ogpve-cloudinit-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	files := map[string]string{
		"user-data": RenderUserData(cfg),
		"meta-data": RenderMetaData(cfg),
	}
	if nc := RenderNetworkConfig(cfg); nc != "" {
		files["network-config"] = nc
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(tmpDir, name), []byte(content), 0o644); err != nil {
			return err
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	isoArgs := []string{"-output", outPath, "-V", "cidata", "-joliet", "-rock", "-quiet",
		"user-data", "meta-data"}
	if _, hasNC := files["network-config"]; hasNC {
		isoArgs = append(isoArgs, "network-config")
	}
	if strings.Contains(filepath.Base(tool), "xorriso") {
		isoArgs = append([]string{"-as", "mkisofs"}, isoArgs...)
	}
	cmd := exec.CommandContext(ctx, tool, isoArgs...)
	cmd.Dir = tmpDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s gagal membuat cloud-init ISO: %w: %s", filepath.Base(tool), err, strings.TrimSpace(string(out)))
	}
	return nil
}
