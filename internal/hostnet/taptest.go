package hostnet

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// TapDHCPTest adalah bukti hidup port Wi-Fi: tap uji di network-namespace
// sendiri di belakang bridge harus memperoleh lease DHCP dan menjangkau
// gateway router. MAC tap berbeda dari MAC host/interface — lolos hanya
// bila AP meneruskan frame MAC asing (mode 4-address/WDS bekerja).
// Tap dan netns selalu dibersihkan.
func TapDHCPTest(ctx context.Context, run Runner, bridge string) error {
	const tap = "ogtest0"
	const netns = "ogtest"

	cleanup := func() {
		_, _ = run(ctx, "ip", "netns", "delete", netns)
		_, _ = run(ctx, "ip", "link", "delete", tap)
	}
	cleanup()

	gateway := gatewayForBridge(ctx, run, bridge)

	steps := [][]string{
		{"ip", "tuntap", "add", "dev", tap, "mode", "tap"},
		{"ip", "link", "set", tap, "master", bridge},
		{"ip", "netns", "add", netns},
		{"ip", "link", "set", tap, "netns", netns},
		{"ip", "netns", "exec", netns, "ip", "link", "set", tap, "up"},
	}
	for _, s := range steps {
		if out, err := run(ctx, s[0], s[1:]...); err != nil {
			cleanup()
			return fmt.Errorf("%s: %w: %s", strings.Join(s, " "), err, strings.TrimSpace(out))
		}
	}

	dhcpArgs, client := dhcpClientArgs()
	if client == "" {
		cleanup()
		return fmt.Errorf("tidak ada klien DHCP (dhclient/busybox udhcpc) untuk uji tap")
	}
	dctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	dhcpFull := append([]string{"ip", "netns", "exec", netns}, dhcpArgs...)
	if out, err := run(dctx, dhcpFull[0], dhcpFull[1:]...); err != nil {
		cleanup()
		return fmt.Errorf("%s gagal (lease?): %w: %s", client, err, strings.TrimSpace(out))
	}

	leaseOut, leaseErr := run(ctx, "ip", "netns", "exec", netns, "ip", "-4", "-br", "addr", "show", tap)
	ip := firstIPv4(leaseOut)

	pingOut, pingErr := run(ctx, "ip", "netns", "exec", netns, "ping", "-c", "2", "-W", "3", gateway)

	cleanup()

	if leaseErr != nil || ip == "" {
		return fmt.Errorf("tap uji tidak memperoleh alamat IPv4 (output: %q err=%v)", strings.TrimSpace(leaseOut), leaseErr)
	}
	if pingErr != nil {
		return fmt.Errorf("ping gateway %s dari tap gagal: %w: %s", gateway, pingErr, strings.TrimSpace(pingOut))
	}
	return nil
}

var ipv4Re = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)

// gatewayForBridge membaca gateway default yang dev-nya bridge; fallback
// 192.168.1.1 (gaya router rumah) bila tak terbaca.
func gatewayForBridge(ctx context.Context, run Runner, bridge string) string {
	out, err := run(ctx, "ip", "route", "show", "default")
	if err == nil {
		for _, line := range strings.Split(out, "\n") {
			if !strings.Contains(line, "dev "+bridge) {
				continue
			}
			f := strings.Fields(line)
			for i, tok := range f {
				if tok == "via" && i+1 < len(f) {
					return f[i+1]
				}
			}
		}
	}
	return "192.168.1.1"
}

func firstIPv4(out string) string {
	return ipv4Re.FindString(out)
}

func dhcpClientArgs() ([]string, string) {
	if _, err := exec.LookPath("dhclient"); err == nil {
		return []string{"dhclient", "-1", "-v", "ogtest0"}, "dhclient"
	}
	if _, err := exec.LookPath("busybox"); err == nil {
		return []string{"busybox", "udhcpc", "-i", "ogtest0", "-n", "-q", "-t", "10", "-T", "3"}, "busybox udhcpc"
	}
	return nil, ""
}
