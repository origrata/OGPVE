package hypervisor

import (
	"context"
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
