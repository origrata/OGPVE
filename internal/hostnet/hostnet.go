// Package hostnet mengeksekusi konfigurasi bridge host dari panel API
// (spec: docs/superpowers/specs/2026-12-23-network-bridge-ui-design.md).
// Backend v1 hanya NetworkManager; kegagalan sesudah mutasi wajib
// rollback ke profil standalone semula. Password tidak pernah masuk
// package ini: port Wi-Fi selalu memakai profil NM yang sudah ada.
package hostnet

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"ogpve/internal/nodeinfo"
)

var bridgeNameRe = regexp.MustCompile(`^vmbr[0-9]+$`)

// ValidBridgeName melaporkan apakah nama layak menjadi nama bridge
// yang dibuat dari UI (vmbr<angka>, gaya Proxmox).
func ValidBridgeName(name string) bool {
	return bridgeNameRe.MatchString(name)
}

// Runner menjalankan satu perintah host dan mengembalikan outputnya.
// Diuji dengan fake runner di unit test.
type Runner func(ctx context.Context, name string, args ...string) (string, error)

// Logger menulis satu baris log task (level info/warn/error).
type Logger func(level, format string, args ...any)

// CreateRequest adalah permintaan buat bridge dari params task.
type CreateRequest struct {
	Name      string `json:"name"`
	Port      string `json:"port"`
	VLANAware bool   `json:"vlan_aware"`
}

// DeleteRequest adalah permintaan hapus bridge dari params task.
type DeleteRequest struct {
	Name string `json:"name"`
}

// Driver mengeksekusi konfigurasi bridge via NetworkManager.
// Field nol mengambil default produksi; test menyuntik fake.
type Driver struct {
	Run            Runner
	Inventory      func() nodeinfo.NetworksInfo
	LookPath       func(string) (string, error)
	DispatcherPath string
	BridgeConfPath string
	PollInterval   time.Duration
	PollAttempts   int
	// TapTest membuktikan port Wi-Fi meneruskan MAC asing (default TapDHCPTest).
	TapTest func(ctx context.Context, d *Driver, bridge string) error
}

const (
	defaultDispatcherPath = "/etc/NetworkManager/dispatcher.d/90-ogpve-wifi-4addr"
	defaultBridgeConfPath = "/etc/qemu/bridge.conf"
)

func (d *Driver) ensureDefaults() {
	if d.Run == nil {
		d.Run = func(ctx context.Context, name string, args ...string) (string, error) {
			out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
			return string(out), err
		}
	}
	if d.Inventory == nil {
		d.Inventory = nodeinfo.CollectNetworks
	}
	if d.LookPath == nil {
		d.LookPath = exec.LookPath
	}
	if d.DispatcherPath == "" {
		d.DispatcherPath = defaultDispatcherPath
	}
	if d.BridgeConfPath == "" {
		d.BridgeConfPath = defaultBridgeConfPath
	}
	if d.PollInterval <= 0 {
		d.PollInterval = 2 * time.Second
	}
	if d.PollAttempts <= 0 {
		d.PollAttempts = 30
	}
	if d.TapTest == nil {
		d.TapTest = func(ctx context.Context, drv *Driver, bridge string) error {
			return TapDHCPTest(ctx, drv.Run, bridge)
		}
	}
}

func logLine(log Logger, level, format string, args ...any) {
	if log != nil {
		log(level, format, args...)
	}
}

// runCmd menjalankan perintah mutasi/probe dan mencatat outputnya.
// Kegagalan dibungkus dengan nama perintah + output (dipotong 2000 char).
func (d *Driver) runCmd(ctx context.Context, log Logger, name string, args ...string) (string, error) {
	out, err := d.Run(ctx, name, args...)
	trimmed := strings.TrimSpace(out)
	if trimmed != "" {
		logLine(log, "info", "$ %s %s\n%s", name, strings.Join(args, " "), truncate(trimmed, 2000))
	}
	if err != nil {
		return out, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, truncate(trimmed, 500))
	}
	return out, nil
}

func (d *Driver) runIgnore(ctx context.Context, log Logger, name string, args ...string) {
	out, err := d.Run(ctx, name, args...)
	if err != nil {
		logLine(log, "warn", "rollback: %s %s gagal (diabaikan): %v: %s", name, strings.Join(args, " "), err, truncate(strings.TrimSpace(out), 500))
	}
}

func truncate(s string, max int) string {
	if len(s) > max {
		return s[:max] + "…"
	}
	return s
}

func (d *Driver) nmRunning(ctx context.Context) error {
	out, err := d.Run(ctx, "nmcli", "-t", "-f", "RUNNING", "general")
	if err != nil || strings.TrimSpace(out) != "running" {
		return fmt.Errorf("backend bukan NetworkManager yang aktif (nmcli general: %q, err=%v) — konfigurasi bridge dari UI baru didukung di host NetworkManager", strings.TrimSpace(out), err)
	}
	return nil
}

func (d *Driver) connExists(ctx context.Context, name string) bool {
	_, err := d.Run(ctx, "nmcli", "connection", "show", name)
	return err == nil
}

func findIface(inv nodeinfo.NetworksInfo, name string) *nodeinfo.InterfaceInfo {
	for i := range inv.Interfaces {
		if inv.Interfaces[i].Name == name {
			return &inv.Interfaces[i]
		}
	}
	return nil
}

func bridgeExists(inv nodeinfo.NetworksInfo, name string) bool {
	for _, b := range inv.Bridges {
		if b.Name == name {
			return true
		}
	}
	return false
}

// Create membuat bridge NM baru dengan satu port slave.
// Urutan & rollback mengikuti spec network-bridge-ui.
func (d *Driver) Create(ctx context.Context, log Logger, req CreateRequest) error {
	d.ensureDefaults()
	if !ValidBridgeName(req.Name) {
		return fmt.Errorf("nama bridge %q tidak valid (harus vmbr<angka>)", req.Name)
	}
	if err := d.nmRunning(ctx); err != nil {
		return err
	}
	inv := d.Inventory()
	if bridgeExists(inv, req.Name) {
		return fmt.Errorf("bridge %s sudah ada di host", req.Name)
	}
	if d.connExists(ctx, req.Name) {
		return fmt.Errorf("koneksi NetworkManager bernama %s sudah ada", req.Name)
	}
	port := findIface(inv, req.Port)
	if port == nil {
		return fmt.Errorf("interface %s tidak ditemukan di host", req.Port)
	}
	if port.Type != "ethernet" && port.Type != "wireless" {
		return fmt.Errorf("interface %s bertipe %s — hanya ethernet/wireless yang bisa menjadi port bridge", req.Port, port.Type)
	}
	if port.BridgePortOf != "" {
		return fmt.Errorf("interface %s sudah menjadi port bridge %s", req.Port, port.BridgePortOf)
	}

	isWiFi := port.Type == "wireless"
	originalProfile := port.Connection
	createdSlaveProfile := false
	profileName := originalProfile
	if isWiFi {
		if _, err := d.LookPath("iw"); err != nil {
			return fmt.Errorf("perintah iw tidak ditemukan (pasang: sudo apt install -y iw): %w", err)
		}
		if originalProfile == "" {
			return fmt.Errorf("interface Wi-Fi %s tidak memiliki profil NetworkManager aktif — v1 hanya memakai profil yang sudah terhubung", req.Port)
		}
	} else if profileName == "" {
		profileName = req.Name + "-" + req.Port
		createdSlaveProfile = true
	}

	var createdBridge, slaveMutated, slaveCreated, wifiDisconnected bool
	fail := func(err error) error {
		if !createdBridge && !slaveMutated && !wifiDisconnected {
			return err
		}
		logLine(log, "warn", "rollback dimulai karena: %v", err)
		if createdBridge {
			d.runIgnore(ctx, log, "nmcli", "connection", "down", req.Name)
		}
		switch {
		case slaveCreated || (createdSlaveProfile && createdBridge):
			d.runIgnore(ctx, log, "nmcli", "connection", "delete", profileName)
		case slaveMutated && originalProfile != "":
			d.runIgnore(ctx, log, "nmcli", "connection", "modify", originalProfile, "connection.master", "", "connection.slave-type", "")
		}
		if createdBridge {
			d.runIgnore(ctx, log, "nmcli", "connection", "delete", req.Name)
		}
		if originalProfile != "" && !slaveCreated && (slaveMutated || wifiDisconnected) {
			d.runIgnore(ctx, log, "nmcli", "connection", "up", originalProfile)
		}
		logLine(log, "warn", "rollback selesai (periksa: ip -br addr, ip route)")
		return err
	}

	if isWiFi {
		logLine(log, "info", "port Wi-Fi %s: disconnect + aktifkan 4-address (WDS)", req.Port)
		if _, err := d.runCmd(ctx, log, "nmcli", "device", "disconnect", req.Port); err != nil {
			return fail(err)
		}
		wifiDisconnected = true
		if _, err := d.runCmd(ctx, log, "iw", "dev", req.Port, "set", "4addr", "on"); err != nil {
			return fail(fmt.Errorf("driver/AP menolak 4addr: %w", err))
		}
		if out, err := d.Run(ctx, "iw", "dev", req.Port, "info"); err != nil || !strings.Contains(out, "4addr: on") {
			return fail(fmt.Errorf("4addr tidak aktif sesudah set (info=%q err=%v)", strings.TrimSpace(out), err))
		}
	}

	vlanVal := "no"
	if req.VLANAware {
		vlanVal = "yes"
	}
	logLine(log, "info", "membuat koneksi bridge NM %s (port %s, vlan-aware=%s)", req.Name, req.Port, vlanVal)
	if _, err := d.runCmd(ctx, log, "nmcli", "connection", "add", "type", "bridge",
		"ifname", req.Name, "con-name", req.Name,
		"ipv4.method", "auto", "ipv6.method", "ignore", "bridge.stp", "no", "bridge.vlan-filtering", vlanVal); err != nil {
		return fail(err)
	}
	createdBridge = true

	if createdSlaveProfile {
		if _, err := d.runCmd(ctx, log, "nmcli", "connection", "add", "type", "ethernet",
			"ifname", req.Port, "con-name", profileName,
			"master", req.Name, "slave-type", "bridge",
			"ipv4.method", "disabled", "ipv6.method", "ignore"); err != nil {
			return fail(err)
		}
		slaveMutated = true
		slaveCreated = true
	} else {
		if _, err := d.runCmd(ctx, log, "nmcli", "connection", "modify", profileName,
			"connection.master", req.Name, "connection.slave-type", "bridge"); err != nil {
			return fail(err)
		}
		slaveMutated = true
	}

	if _, err := d.runCmd(ctx, log, "nmcli", "connection", "up", req.Name); err != nil {
		return fail(err)
	}

	if err := d.verifyCreate(ctx, log, req, port); err != nil {
		return fail(err)
	}
	if isWiFi {
		logLine(log, "info", "uji tap-netns: lease DHCP router lewat MAC asing (bukti 4addr/WDS)...")
		if err := d.TapTest(ctx, d, req.Name); err != nil {
			return fail(fmt.Errorf("uji DHCP via bridge GAGAL: %w", err))
		}
		logLine(log, "info", "uji tap-netns lolos — AP meneruskan MAC VM")
	}

	// Langkah tambahan persisten. Kegagalannya dicatat sebagai error
	// task TANPA rollback: bridge yang bekerja tidak dirobohkan hanya
	// karena berkas dispatcher/ACL tak tertulis (operator bisa hapus
	// bridge dari UI untuk mengulang).
	if isWiFi {
		if err := d.installDispatcher(req.Port); err != nil {
			logLine(log, "error", "bridge aktif tetapi dispatcher 4addr gagal dipasang: %v", err)
			return err
		}
		logLine(log, "info", "dispatcher 4addr terpasang: %s", d.DispatcherPath)
	}
	if err := d.ensureBridgeConf(req.Name); err != nil {
		logLine(log, "error", "bridge aktif tetapi allow bridge.conf gagal: %v", err)
		return err
	}
	logLine(log, "info", "bridge %s aktif dengan port %s", req.Name, req.Port)
	return nil
}

func (d *Driver) verifyCreateOnce(ctx context.Context, log Logger, req CreateRequest, port *nodeinfo.InterfaceInfo) bool {
	isWiFi := port.Type == "wireless"
	// Port ter-slave ke bridge?
	linkOut, err := d.Run(ctx, "ip", "link", "show", port.Name)
	if err != nil || !strings.Contains(linkOut, "master "+req.Name) {
		return false
	}
	if isWiFi {
		routeOut, err := d.Run(ctx, "ip", "route")
		if err != nil || !strings.Contains(routeOut, "default") || !strings.Contains(routeOut, "dev "+req.Name) {
			return false
		}
		infoOut, err := d.Run(ctx, "iw", "dev", port.Name, "info")
		if err != nil || !strings.Contains(infoOut, "4addr: on") {
			return false
		}
		addrOut, err := d.Run(ctx, "ip", "-br", "addr", "show", req.Name)
		if err != nil || firstIPv4(addrOut) == "" {
			return false
		}
		return true
	}
	// Ethernet: bridge aktif + ter-slave cukup; tanpa carrier/lease hanya warning.
	addrOut, _ := d.Run(ctx, "ip", "-br", "addr", "show", req.Name)
	if firstIPv4(addrOut) == "" {
		logLine(log, "warn", "bridge %s aktif tanpa alamat IPv4 (belum ada DHCP/carrier?) — tetap dianggap berhasil untuk port ethernet", req.Name)
	}
	return true
}

func (d *Driver) verifyCreate(ctx context.Context, log Logger, req CreateRequest, port *nodeinfo.InterfaceInfo) error {
	for attempt := 0; attempt < d.PollAttempts; attempt++ {
		if d.verifyCreateOnce(ctx, log, req, port) {
			return nil
		}
		if attempt+1 < d.PollAttempts {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(d.PollInterval):
			}
		}
	}
	return fmt.Errorf("verifikasi gagal: bridge %s tidak lengkap aktif dalam %d percobaan", req.Name, d.PollAttempts)
}

func (d *Driver) installDispatcher(port string) error {
	if err := os.MkdirAll(filepath.Dir(d.DispatcherPath), 0o755); err != nil {
		return err
	}
	content := fmt.Sprintf(`#!/bin/sh
# OGPVE: port Wi-Fi bridge butuh mode 4-address (WDS) SEBELUM asosiasi.
# Dipasang oleh ogpve-agent (internal/hostnet). Jangan edit manual.
if [ "$1" = "%s" ] && [ "$2" = "pre-up" ]; then
  /usr/sbin/iw dev %s set 4addr on >/dev/null 2>&1 || true
fi
`, port, port)
	return os.WriteFile(d.DispatcherPath, []byte(content), 0o755)
}

func (d *Driver) ensureBridgeConf(bridge string) error {
	if err := os.MkdirAll(filepath.Dir(d.BridgeConfPath), 0o755); err != nil {
		return err
	}
	data, _ := os.ReadFile(d.BridgeConfPath)
	line := "allow " + bridge
	for _, l := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(l) == line {
			return nil
		}
	}
	f, err := os.OpenFile(d.BridgeConfPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if len(data) > 0 && !strings.HasSuffix(string(data), "\n") {
		if _, err := f.WriteString("\n"); err != nil {
			return err
		}
	}
	_, err = f.WriteString(line + "\n")
	return err
}

func (d *Driver) removeBridgeConfAllow(bridge string) {
	data, err := os.ReadFile(d.BridgeConfPath)
	if err != nil {
		return
	}
	var kept []string
	changed := false
	for _, l := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(l) == "allow "+bridge {
			changed = true
			continue
		}
		kept = append(kept, l)
	}
	if changed {
		_ = os.WriteFile(d.BridgeConfPath, []byte(strings.Join(kept, "\n")), 0o644)
	}
}

// Delete menghapus bridge NM: lepas slave (profil asli diaktifkan lagi
// bila dipakai ulang dari UI), hapus koneksi bridge, cabut dispatcher
// Wi-Fi dan allow bridge.conf khusus bridge ini.
func (d *Driver) Delete(ctx context.Context, log Logger, req DeleteRequest) error {
	d.ensureDefaults()
	if !ValidBridgeName(req.Name) {
		return fmt.Errorf("nama bridge %q tidak valid (harus vmbr<angka>)", req.Name)
	}
	if err := d.nmRunning(ctx); err != nil {
		return err
	}
	inv := d.Inventory()
	var bridge *nodeinfo.BridgeInfo
	for i := range inv.Bridges {
		if inv.Bridges[i].Name == req.Name {
			bridge = &inv.Bridges[i]
			break
		}
	}
	if bridge == nil {
		return fmt.Errorf("bridge %s tidak ditemukan di host", req.Name)
	}

	// Bridge belum terhapus sampai langkah delete koneksi; kegagalan
	// sebelumnya mencoba mengaktifkan lagi bridge apa adanya.
	fail := func(err error) error {
		logLine(log, "warn", "delete gagal (%v) — mencoba mengaktifkan lagi bridge %s", err, req.Name)
		d.runIgnore(ctx, log, "nmcli", "connection", "up", req.Name)
		return err
	}

	if _, err := d.runCmd(ctx, log, "nmcli", "connection", "down", req.Name); err != nil {
		logLine(log, "warn", "connection down %s gagal (mungkin sudah nonaktif): %v", req.Name, err)
	}

	removedWiFiPort := ""
	for _, p := range bridge.Ports {
		portName := p.Name
		slaveName := req.Name + "-" + portName
		createdSlave := d.connExists(ctx, slaveName)
		iface := findIface(inv, portName)
		switch {
		case createdSlave:
			logLine(log, "info", "menghapus profil slave buatan UI %s (port %s)", slaveName, portName)
			if _, err := d.runCmd(ctx, log, "nmcli", "connection", "delete", slaveName); err != nil {
				return fail(err)
			}
		case iface != nil && iface.Connection != "":
			logLine(log, "info", "melepas profil %s dari bridge, mengaktifkan standalone", iface.Connection)
			if _, err := d.runCmd(ctx, log, "nmcli", "connection", "modify", iface.Connection, "connection.master", "", "connection.slave-type", ""); err != nil {
				return fail(err)
			}
			if iface.Type == "wireless" {
				removedWiFiPort = portName
			}
			if _, err := d.runCmd(ctx, log, "nmcli", "connection", "up", iface.Connection); err != nil {
				return fail(err)
			}
		default:
			logLine(log, "warn", "port %s tidak memiliki profil yang dikenal — dilewati", portName)
		}
	}
	if removedWiFiPort == "" {
		for _, p := range bridge.Ports {
			if iface := findIface(inv, p.Name); iface != nil && iface.Type == "wireless" {
				removedWiFiPort = p.Name
			}
		}
	}

	if _, err := d.runCmd(ctx, log, "nmcli", "connection", "delete", req.Name); err != nil {
		return fail(err)
	}

	if removedWiFiPort != "" {
		if data, err := os.ReadFile(d.DispatcherPath); err == nil && strings.Contains(string(data), "dev "+removedWiFiPort) {
			if err := os.Remove(d.DispatcherPath); err != nil {
				logLine(log, "warn", "gagal mencabut dispatcher %s: %v", d.DispatcherPath, err)
			} else {
				logLine(log, "info", "dispatcher 4addr dicabut: %s", d.DispatcherPath)
			}
		}
	}
	d.removeBridgeConfAllow(req.Name)
	logLine(log, "info", "bridge %s terhapus", req.Name)
	return nil
}

// ParseParamsCreate/Delete mem-parse params task secara ketat
// (field asing ditolak) untuk handler agent.
func ParseParamsCreate(raw string) (CreateRequest, error) {
	var req CreateRequest
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return req, fmt.Errorf("params network.bridge.create tidak valid: %w", err)
	}
	return req, nil
}

func ParseParamsDelete(raw string) (DeleteRequest, error) {
	var req DeleteRequest
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return req, fmt.Errorf("params network.bridge.delete tidak valid: %w", err)
	}
	return req, nil
}
