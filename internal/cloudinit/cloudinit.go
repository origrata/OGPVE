// Package cloudinit membuat ISO cloud-init (datasource NoCloud) dari
// konfigurasi VM dengan tool genisoimage/xorriso yang tersedia di host.
package cloudinit

import (
	"context"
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
	SSHKeys    string // satu kunci per baris
	IPConfig   string // "dhcp" (default) atau YAML network-config mentah
	Nameserver string
	Packages   string // satu paket apt per baris (cloud-init `packages:`)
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
	if user != "" {
		b.WriteString("users:\n")
		fmt.Fprintf(&b, "  - name: %s\n", user)
		fmt.Fprintf(&b, "    sudo: ALL=(ALL) NOPASSWD:ALL\n")
		b.WriteString("    shell: /bin/bash\n")
		keys := sshKeyLines(cfg.SSHKeys)
		if len(keys) > 0 {
			b.WriteString("    ssh_authorized_keys:\n")
			for _, k := range keys {
				fmt.Fprintf(&b, "      - %s\n", sanitizeYAMLValue(k))
			}
		}
	}
	if pkgs := sshKeyLines(cfg.Packages); len(pkgs) > 0 {
		b.WriteString("packages:\n")
		for _, p := range pkgs {
			fmt.Fprintf(&b, "  - %s\n", sanitizeYAMLValue(p))
		}
	}
	return b.String()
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
	if ip != "" && ip != "dhcp" {
		return ip + "\n"
	}
	ns := sanitizeYAMLValue(cfg.Nameserver)
	if ns == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("version: 2\nethernets:\n  id0:\n    match:\n      name: \"e*\"\n    dhcp4: true\n")
	parts := strings.FieldsFunc(ns, func(r rune) bool { return r == ' ' || r == ',' })
	if len(parts) > 0 {
		b.WriteString("    nameservers:\n      addresses:\n")
		for _, p := range parts {
			fmt.Fprintf(&b, "        - %s\n", p)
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
