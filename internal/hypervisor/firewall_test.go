package hypervisor

import (
	"context"
	"strings"
	"testing"

	"ogpve/internal/db"
)

func TestBuildFirewallCommands(t *testing.T) {
	rules := []db.FirewallRule{
		{Direction: "in", Action: "accept", Protocol: "tcp", Source: "10.0.0.0/24", DestPort: "22", Enabled: true},
		{Direction: "in", Action: "accept", Protocol: "tcp", DestPort: "443", Enabled: true},
		{Direction: "out", Action: "drop", Protocol: "all", Enabled: true},
		{Direction: "in", Action: "accept", Protocol: "udp", DestPort: "53", Enabled: false}, // nonaktif dilewati
	}
	cmds := BuildFirewallCommands(100, rules, []TapBinding{{Tap: "tapv100i0", Bridge: "vmbr0"}})
	joined := ""
	for _, c := range cmds {
		joined += strings.Join(c, " ") + "\n"
	}
	for _, want := range []string{
		"-A OGPF100 -i vmbr0 -o tapv100i0 -s 10.0.0.0/24 -p tcp --dport 22 -j ACCEPT",
		"-A OGPF100 -i vmbr0 -o tapv100i0 -p tcp --dport 443 -j ACCEPT",
		"-A OGPF100 -i tapv100i0 -o vmbr0 -j DROP",
		"-A OGPF100 -o tapv100i0 -j DROP",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("tidak memuat %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "--dport 53") {
		t.Fatalf("aturan nonaktif ikut diterapkan:\n%s", joined)
	}
	// Baris terakhir per tap adalah default-drop inbound.
	last := strings.Join(cmds[len(cmds)-1], " ")
	if !strings.Contains(last, "-o tapv100i0 -j DROP") {
		t.Fatalf("baris terakhir harus default drop inbound: %s", last)
	}
}

func TestApplyFirewallWithFakeRunner(t *testing.T) {
	var calls []string
	mgr := &Manager{
		CommandRunner: func(ctx context.Context, name string, args ...string) (string, error) {
			calls = append(calls, name+" "+strings.Join(args, " "))
			return "", nil
		},
	}
	rules := []db.FirewallRule{
		{Direction: "in", Action: "accept", Protocol: "tcp", DestPort: "22", Enabled: true},
	}
	err := mgr.applyFirewall(context.Background(), 100, rules, []TapBinding{{Tap: "tapv100i0", Bridge: "vmbr0"}})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{
		"iptables -N OGPF100",
		"iptables -F OGPF100",
		"iptables -C FORWARD -j OGPF100",
		"iptables -A OGPF100 -i vmbr0 -o tapv100i0 -p tcp --dport 22 -j ACCEPT",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("tidak memuat %q:\n%s", want, joined)
		}
	}
}

func TestTapNameFor(t *testing.T) {
	if TapNameFor(100, 0) != "tapv100i0" || TapNameFor(123456, 2) != "tapv123456i2" {
		t.Fatalf("tap name salah: %s %s", TapNameFor(100, 0), TapNameFor(123456, 2))
	}
	if len(TapNameFor(123456, 2)) > 15 {
		t.Fatal("nama tap melebihi batas 15 karakter")
	}
}
