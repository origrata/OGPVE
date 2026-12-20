package hypervisor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"ogpve/internal/db"
	"ogpve/internal/task"
)

// Firewall per-VM (v1): satu rantai iptables OGPF<vmid> di tabel filter yang
// meloncat dari FORWARD. Aturan in: bridge -> tap; out: tap -> bridge.
// Akhir rantai: inbound default DROP (hanya bila firewall VM aktif),
// outbound jatuh ke RETURN (accept oleh FORWARD lanjutan).
// Mode tap deterministik adalah prasyarat; mode helper/user tidak diterapkannya.

func firewallChainName(vmid int) string { return fmt.Sprintf("OGPF%d", vmid) }

// TapBinding memasangkan nama tap dengan bridge tempatnya terpasang.
type TapBinding struct {
	Tap     string
	Bridge  string
	VLANTag *int
}

// BuildFirewallCommands menerjemahkan aturan DB menjadi perintah iptables
// berurutan (tanpa pembuatan/penghapusan rantai — itu ApplyFirewall).
func BuildFirewallCommands(vmid int, rules []db.FirewallRule, bindings []TapBinding) [][]string {
	chain := firewallChainName(vmid)
	var cmds [][]string
	for _, b := range bindings {
		for _, r := range rules {
			if !r.Enabled {
				continue
			}
			args := []string{"-A", chain}
			if r.Direction == "in" {
				args = append(args, "-i", b.Bridge, "-o", b.Tap)
				if r.Source != "" {
					args = append(args, "-s", r.Source)
				}
			} else {
				args = append(args, "-i", b.Tap, "-o", b.Bridge)
				if r.Source != "" {
					args = append(args, "-d", r.Source)
				}
			}
			if r.Protocol != "" && r.Protocol != "all" {
				args = append(args, "-p", r.Protocol)
				if (r.Protocol == "tcp" || r.Protocol == "udp") && r.DestPort != "" {
					args = append(args, "--dport", r.DestPort)
				}
			}
			target := "DROP"
			if r.Action == "accept" {
				target = "ACCEPT"
			}
			args = append(args, "-j", target)
			cmds = append(cmds, args)
		}
		// Default inbound deny khusus tap ini (outbound jatuh ke RETURN implisit).
		cmds = append(cmds, []string{"-A", chain, "-o", b.Tap, "-j", "DROP"})
	}
	return cmds
}

// ApplyFirewallLogs adalah perintah katalog iptables yang dijalankan Apply (untuk test via fake runner).
func (m *Manager) applyFirewall(ctx context.Context, vmid int, rules []db.FirewallRule, bindings []TapBinding) error {
	chain := firewallChainName(vmid)
	// Buat rantai bila belum ada (error "already exists" diabaikan), lalu kosongkan.
	_, _ = m.runCommand(ctx, "iptables", "-N", chain)
	if out, err := m.runCommand(ctx, "iptables", "-F", chain); err != nil {
		return fmt.Errorf("flush rantai %s: %w: %s", chain, err, strings.TrimSpace(out))
	}
	// Pasang lompatan dari FORWARD bila belum ada.
	if _, err := m.runCommand(ctx, "iptables", "-C", "FORWARD", "-j", chain); err != nil {
		if out, err := m.runCommand(ctx, "iptables", "-A", "FORWARD", "-j", chain); err != nil {
			return fmt.Errorf("pasang lompatan FORWARD %s: %w: %s", chain, err, strings.TrimSpace(out))
		}
	}
	for _, args := range BuildFirewallCommands(vmid, rules, bindings) {
		if out, err := m.runCommand(ctx, "iptables", args...); err != nil {
			return fmt.Errorf("iptables %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(out))
		}
	}
	return nil
}

// clearFirewall menghapus rantai firewall VM dari FORWARD dan isinya.
func (m *Manager) clearFirewall(ctx context.Context, vmid int) error {
	chain := firewallChainName(vmid)
	_, _ = m.runCommand(ctx, "iptables", "-D", "FORWARD", "-j", chain)
	_, _ = m.runCommand(ctx, "iptables", "-F", chain)
	if out, err := m.runCommand(ctx, "iptables", "-X", chain); err != nil {
		return fmt.Errorf("hapus rantai %s: %w: %s", chain, err, strings.TrimSpace(out))
	}
	return nil
}

// tapBindingsDariDetail memetakan NIC VM ke tap deterministiknya.
func tapBindingsDariDetail(detail db.VMDetail) []TapBinding {
	bindings := make([]TapBinding, 0, len(detail.NICs))
	for i, n := range detail.NICs {
		bindings = append(bindings, TapBinding{Tap: TapNameFor(detail.VM.VMID, i), Bridge: n.Bridge, VLANTag: n.VLANTag})
	}
	return bindings
}

func tapExists(tap string) bool {
	_, err := os.Stat(filepath.Join("/sys/class/net", tap))
	return err == nil
}

// handleFirewallApply menerapkan/membersihkan aturan firewall VM berjalan.
func (m *Manager) handleFirewallApply(tc *task.Context) error {
	ctx := tc.Ctx()
	p, err := m.parseParams(tc)
	if err != nil {
		return err
	}
	detail, err := m.Store.GetVM(ctx, p.VMID)
	if err != nil {
		return fmt.Errorf("VM %d tidak ditemukan: %w", p.VMID, err)
	}
	if !detail.VM.FirewallEnabled {
		if err := m.clearFirewall(ctx, p.VMID); err != nil {
			tc.LogLevel("warn", "bersihkan rantai firewall gagal (mungkin memang tidak ada): %v", err)
		}
		tc.Log("firewall VM %d nonaktif — rantai dibersihkan", p.VMID)
		tc.Progress(100)
		return nil
	}
	if detail.VM.Status != "running" {
		tc.Log("firewall VM %d tersimpan dan akan diterapkan saat start berikutnya", p.VMID)
		tc.Progress(100)
		return nil
	}
	bindings := []TapBinding{}
	for _, b := range tapBindingsDariDetail(detail) {
		if tapExists(b.Tap) {
			bindings = append(bindings, b)
		}
	}
	if len(bindings) == 0 {
		tc.LogLevel("warn", "tidak ada tap deterministik untuk VM %d (mode jaringan user/helper) — aturan firewall tidak diterapkan", p.VMID)
		tc.Progress(100)
		return nil
	}
	rules, err := m.Store.ListFirewallRules(ctx, p.VMID)
	if err != nil {
		return err
	}
	if err := m.applyFirewall(ctx, p.VMID, rules, bindings); err != nil {
		return err
	}
	tc.Log("firewall diterapkan pada %d tap (%d aturan aktif)", len(bindings), len(rules))
	tc.Progress(100)
	return nil
}
