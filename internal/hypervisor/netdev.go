package hypervisor

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// CommandRunner menjalankan satu perintah host (ip/iptables) dan mengembalikan outputnya.
// Diuji dengan fake runner di unit test.
type CommandRunner func(ctx context.Context, name string, args ...string) (string, error)

func (m *Manager) runCommand(ctx context.Context, name string, args ...string) (string, error) {
	if m.CommandRunner != nil {
		return m.CommandRunner(ctx, name, args...)
	}
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	return string(out), err
}

// TapNameFor nama tap deterministik satu NIC VM: tapv<vmid>i<idx> (maks 15 char).
func TapNameFor(vmid, nicIndex int) string {
	return fmt.Sprintf("tapv%di%d", vmid, nicIndex)
}

// canManageTap melaporkan izin membuat tap: euid root atau CAP_NET_ADMIN efektif.
func (m *Manager) canManageTap() bool {
	if os.Geteuid() == 0 {
		return true
	}
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return false
	}
	const capNetAdmin = 12 // CAP_NET_ADMIN
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "CapEff:") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				return false
			}
			eff, err := strconv.ParseUint(fields[1], 16, 64)
			return err == nil && (eff>>capNetAdmin)&1 == 1
		}
	}
	return false
}

// ensureTap membuat tap bila belum ada, memasangnya ke bridge, dan menyalakannya.
func (m *Manager) ensureTap(ctx context.Context, tap, bridge string) error {
	if _, err := os.Stat(filepath.Join("/sys/class/net", tap)); err != nil {
		if out, err := m.runCommand(ctx, "ip", "tuntap", "add", "dev", tap, "mode", "tap"); err != nil {
			return fmt.Errorf("buat tap %s: %w: %s", tap, err, strings.TrimSpace(out))
		}
	}
	for _, args := range [][]string{
		{"link", "set", tap, "master", bridge},
		{"link", "set", tap, "up"},
	} {
		if out, err := m.runCommand(ctx, "ip", args...); err != nil {
			return fmt.Errorf("ip %s (tap %s): %w: %s", strings.Join(args, " "), tap, err, strings.TrimSpace(out))
		}
	}
	return nil
}

// sysClassNet root sysfs antarmuka jaringan — dapat disuntik unit test.
var sysClassNet = "/sys/class/net"

// ensureTapVlan applies 802.1Q to a deterministic tap for a tagged NIC: the bridge
// must be VLAN-aware (vlan_filtering=1), otherwise it fails closed (owner decision —
// incorrect network semantics are worse than a failed start). Idempotent across restarts:
// del (ignore "doesn't exist yet") followed by add PVID untagged — the guest sees untagged
// traffic on VLAN vid, the host side does the tagging.
func (m *Manager) ensureTapVlan(ctx context.Context, bridge, tap string, vid int) error {
	raw, err := os.ReadFile(filepath.Join(sysClassNet, bridge, "bridge", "vlan_filtering"))
	if err != nil || strings.TrimSpace(string(raw)) != "1" {
		return fmt.Errorf("bridge %q belum VLAN-aware (vlan_filtering != 1) — vlan_tag %d pada tap %s tidak dapat ditegakkan; aktifkan: ip link set %s type bridge vlan_filtering 1 (persisten via netplan), atau kosongkan VLAN tag NIC", bridge, vid, tap, bridge)
	}
	// del: error diabaikan (belum ada = OK) — konvergen ke state yang diinginkan.
	_, _ = m.runCommand(ctx, "bridge", "vlan", "del", "dev", tap, "vid", strconv.Itoa(vid))
	if out, err := m.runCommand(ctx, "bridge", "vlan", "add", "dev", tap, "vid", strconv.Itoa(vid), "pvid", "untagged"); err != nil {
		return fmt.Errorf("vlan add %s vid %d: %w: %s", tap, vid, err, strings.TrimSpace(out))
	}
	return nil
}

// vlanUplinkWarning is a best-effort honest warning: if a VLAN vid is not tagged on
// other bridge ports (uplink has not been trunked — that's an admin/netplan job, same
// as PVE), warn. Never fails a start: command/parse failure or empty output = silently skip.
func (m *Manager) vlanUplinkWarning(ctx context.Context, bridge, tap string, vid int) string {
	out, err := m.runCommand(ctx, "bridge", "-j", "vlan", "show", "dev", bridge)
	if err != nil {
		return ""
	}
	var parsed struct {
		VLAN map[string]map[string]json.RawMessage `json:"vlan"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil || parsed.VLAN == nil {
		return ""
	}
	key := strconv.Itoa(vid)
	var devices []string
	for dev, vlans := range parsed.VLAN {
		if _, ok := vlans[key]; ok {
			devices = append(devices, dev)
		}
	}
	if len(devices) == 1 && devices[0] == tap {
		return fmt.Sprintf("vlan_tag %d: tidak ter-tag pada port bridge lain — trunk uplink belum dikonfigurasi; trafik VM di VLAN %d tidak akan keluar host sampai port uplink meng-tag VLAN %d", vid, vid, vid)
	}
	return ""
}
