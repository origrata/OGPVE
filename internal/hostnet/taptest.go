package hostnet

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// TapDHCPTest adalah bukti hidup port Wi-Fi bridge: perangkat uji di
// network-namespace sendiri di belakang bridge harus memperoleh lease
// DHCP dan menjangkau gateway router. MAC perangkat uji berbeda dari
// MAC host/interface — lolos hanya bila AP meneruskan frame MAC asing
// (mode 4-address/WDS bekerja).
//
// Perangkat uji memakai pasangan veth, BUKAN tap: tap tanpa proses
// pembuka membuang frame sehingga DHCP tidak pernah mencapai bridge
// (terbukti di live spike pertama: lease gagal palsu padahal AP sehat).
// Veth meneruskan antar-kernel di kedua ujungnya.
func TapDHCPTest(ctx context.Context, run Runner, bridge string) error {
	return tapDHCPTest(ctx, run, bridge, exec.LookPath)
}

func tapDHCPTest(ctx context.Context, run Runner, bridge string, lookPath func(string) (string, error)) error {
	const hostEnd = "oghost0"
	const netnsEnd = "ogtest0"
	const netns = "ogtest"

	cleanup := func() {
		_, _ = run(ctx, "ip", "netns", "delete", netns)
		_, _ = run(ctx, "ip", "link", "delete", hostEnd)
		_, _ = run(ctx, "ip", "link", "delete", netnsEnd)
	}
	cleanup()

	gateway := gatewayForBridge(ctx, run, bridge)

	steps := [][]string{
		{"ip", "link", "add", netnsEnd, "type", "veth", "peer", "name", hostEnd},
		{"ip", "link", "set", hostEnd, "master", bridge},
		{"ip", "link", "set", hostEnd, "up"},
		{"ip", "netns", "add", netns},
		{"ip", "link", "set", netnsEnd, "netns", netns},
		{"ip", "netns", "exec", netns, "ip", "link", "set", netnsEnd, "up"},
	}
	for _, s := range steps {
		if out, err := run(ctx, s[0], s[1:]...); err != nil {
			cleanup()
			return fmt.Errorf("%s: %w: %s", strings.Join(s, " "), err, strings.TrimSpace(out))
		}
	}

	dhcpArgs, client := dhcpClientArgs(lookPath, netnsEnd)
	if client == "" {
		cleanup()
		return fmt.Errorf("tidak ada klien DHCP (dhclient/busybox udhcpc) untuk uji veth")
	}
	dctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	dhcpFull := append([]string{"ip", "netns", "exec", netns}, dhcpArgs...)
	dhcpOut, dhcpErr := run(dctx, dhcpFull[0], dhcpFull[1:]...)
	if dhcpErr != nil {
		cleanup()
		return fmt.Errorf("%s gagal (lease?): %w: %s", client, dhcpErr, strings.TrimSpace(dhcpOut))
	}

	// busybox udhcpc bisa tidak memasang alamat/route bila script
	// down-nya absen: ambil IP lease dari addr/output lalu pasang
	// manual agar ping gateway bermakna.
	leaseIP, leasePrefix := "", "24"
	addrOut, _ := run(ctx, "ip", "netns", "exec", netns, "ip", "-4", "-o", "addr", "show", netnsEnd)
	if ip, prefix, ok := parseInetCIDR(addrOut); ok {
		leaseIP, leasePrefix = ip, prefix
	} else if m := leaseOfRe.FindStringSubmatch(dhcpOut); m != nil {
		leaseIP = m[1]
	}
	if leaseIP == "" {
		cleanup()
		return fmt.Errorf("perangkat uji tidak memperoleh alamat IPv4 (addr=%q dhcp=%q)", strings.TrimSpace(addrOut), strings.TrimSpace(dhcpOut))
	}
	for _, s := range [][]string{
		{"ip", "netns", "exec", netns, "ip", "addr", "replace", leaseIP + "/" + leasePrefix, "dev", netnsEnd},
		{"ip", "netns", "exec", netns, "ip", "route", "replace", "default", "via", gateway, "dev", netnsEnd},
	} {
		if out, err := run(ctx, s[0], s[1:]...); err != nil {
			cleanup()
			return fmt.Errorf("%s: %w: %s", strings.Join(s, " "), err, strings.TrimSpace(out))
		}
	}

	pingOut, pingErr := run(ctx, "ip", "netns", "exec", netns, "ping", "-c", "2", "-W", "3", gateway)

	cleanup()

	if pingErr != nil {
		return fmt.Errorf("ping gateway %s dari perangkat uji gagal: %w: %s", gateway, pingErr, strings.TrimSpace(pingOut))
	}
	return nil
}

var ipv4Re = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)

func firstIPv4(out string) string {
	return ipv4Re.FindString(out)
}

var leaseOfRe = regexp.MustCompile(`lease of (\d{1,3}(?:\.\d{1,3}){3}) obtained`)

// parseInetCIDR mengambil alamat inet pertama berbentuk a.b.c.d/prefix
// dari output `ip -4 -o addr show`.
func parseInetCIDR(out string) (ip, prefix string, ok bool) {
	f := strings.Fields(out)
	for i, tok := range f {
		if tok == "inet" && i+1 < len(f) && strings.Contains(f[i+1], "/") {
			parts := strings.SplitN(f[i+1], "/", 2)
			if ipv4Re.MatchString(parts[0]) && len(parts) == 2 {
				return parts[0], parts[1], true
			}
		}
	}
	return "", "", false
}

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

func dhcpClientArgs(lookPath func(string) (string, error), iface string) ([]string, string) {
	if _, err := lookPath("dhclient"); err == nil {
		return []string{"dhclient", "-1", "-v", iface}, "dhclient"
	}
	if _, err := lookPath("busybox"); err == nil {
		return []string{"busybox", "udhcpc", "-i", iface, "-n", "-q", "-t", "10", "-T", "3"}, "busybox udhcpc"
	}
	return nil, ""
}
