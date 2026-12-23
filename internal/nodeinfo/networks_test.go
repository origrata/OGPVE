package nodeinfo

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type netStub struct {
	out string
	err error
}

// withNetStubs menyuntik runNetCmd palsu (key = name + " " + join(args)) dan root sysfs sementara.
func withNetStubs(t *testing.T, stubs map[string]netStub) string {
	t.Helper()
	oldRun, oldSys := runNetCmd, sysClassNet
	root := t.TempDir()
	sysClassNet = root
	runNetCmd = func(name string, args ...string) (string, error) {
		key := name + " " + strings.Join(args, " ")
		if s, ok := stubs[key]; ok {
			return s.out, s.err
		}
		return "", fmt.Errorf("stub tidak dikenal: %s", key)
	}
	t.Cleanup(func() { runNetCmd, sysClassNet = oldRun, oldSys })
	return root
}

// writeFiltering menulis nilai vlan_filtering bridge; val "" = tidak menulis (file absen).
func writeFiltering(t *testing.T, root, bridge, val string) {
	t.Helper()
	if val == "" {
		return
	}
	dir := filepath.Join(root, bridge, "bridge")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "vlan_filtering"), []byte(val+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCollectNetworksParsesBridgesVlans(t *testing.T) {
	root := withNetStubs(t, map[string]netStub{
		"ip -j link show type bridge":   {out: `[{"ifname":"vmbr1"},{"ifname":"vmbr0"}]`},
		"bridge -j vlan show dev vmbr0": {out: `{"vlan":{"vmbr0":{},"tapv100i0":{"10":{"flags":["pvid","untagged"]}}}}`},
		"bridge -j vlan show dev vmbr1": {out: `{"vlan":{"vmbr1":{}}}`},
	})
	writeFiltering(t, root, "vmbr0", "1")
	writeFiltering(t, root, "vmbr1", "0")

	info := CollectNetworks()
	if len(info.Bridges) != 2 {
		t.Fatalf("harus 2 bridge terurut: %+v", info.Bridges)
	}
	b0 := info.Bridges[0]
	if b0.Name != "vmbr0" || !b0.VLANTagFiltering {
		t.Fatalf("bridge[0] harus vmbr0 VLAN-aware: %+v", b0)
	}
	if len(b0.Ports) != 1 || b0.Ports[0].Name != "tapv100i0" {
		t.Fatalf("ports vmbr0: %+v", b0.Ports)
	}
	v := b0.Ports[0].Vlans
	if len(v) != 1 || v[0].Vid != 10 || !v[0].PVID || !v[0].Untagged {
		t.Fatalf("vlan port: %+v", v)
	}
	b1 := info.Bridges[1]
	if b1.Name != "vmbr1" || b1.VLANTagFiltering || len(b1.Ports) != 0 {
		t.Fatalf("bridge[1] harus vmbr1 non-aware tanpa port: %+v", b1)
	}
}

func findIface(t *testing.T, ifs []InterfaceInfo, name string) InterfaceInfo {
	t.Helper()
	for _, i := range ifs {
		if i.Name == name {
			return i
		}
	}
	t.Fatalf("interface %s tidak ditemukan di %+v", name, ifs)
	return InterfaceInfo{}
}

func TestCollectNetworksInterfacesAndBackend(t *testing.T) {
	root := withNetStubs(t, map[string]netStub{
		"ip -j link show type bridge":   {out: `[{"ifname":"vmbr0"}]`},
		"bridge -j vlan show dev vmbr0": {out: `{"vlan":{"vmbr0":{},"enp2s0f0":{}}}`},
		"ip -j link show": {out: `[
			{"ifname":"lo","operstate":"UNKNOWN","address":"00:00:00:00:00:00","flags":["LOOPBACK"]},
			{"ifname":"enp2s0f0","operstate":"DOWN","address":"00:2b:67:0b:fb:12"},
			{"ifname":"wlp1s0","operstate":"UP","address":"28:7f:cf:69:f7:d0"},
			{"ifname":"vmbr0","operstate":"UP","address":"52:54:00:00:00:01"},
			{"ifname":"tapv100i0","operstate":"UNKNOWN","address":"fe:00:00:00:00:01"}
		]`},
		"ip -j addr show": {out: `[
			{"ifname":"wlp1s0","addr_info":[{"family":"inet","local":"192.168.1.66","prefixlen":24},{"family":"inet6","local":"fe80::1","prefixlen":64}]},
			{"ifname":"vmbr0","addr_info":[{"family":"inet","local":"192.168.1.166","prefixlen":24}]}
		]`},
		"nmcli -t -f RUNNING general":                                {out: "running\n"},
		"nmcli -t -f DEVICE,TYPE,STATE,CONNECTION device":            {out: "wlp1s0:wifi:connected:SHANUM_4G\nenp2s0f0:ethernet:unavailable:\n"},
		"nmcli -t -f 802-11-wireless.ssid connection show SHANUM_4G": {out: "802-11-wireless.ssid:SHANUM_4G\n"},
	})
	writeFiltering(t, root, "vmbr0", "0")
	oldNetplan := netplanDir
	netplanDir = t.TempDir()
	t.Cleanup(func() { netplanDir = oldNetplan })
	// sysfs: wireless punya phy80211, ethernet fisik punya device.
	for _, p := range []string{"wlp1s0/phy80211", "enp2s0f0/device"} {
		if err := os.MkdirAll(filepath.Join(root, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	info := CollectNetworks()
	if info.Backend != "networkmanager" {
		t.Fatalf("backend: %q", info.Backend)
	}
	if len(info.Interfaces) != 4 {
		t.Fatalf("interfaces (lo harus absen): %+v", info.Interfaces)
	}
	enp := findIface(t, info.Interfaces, "enp2s0f0")
	if enp.Type != "ethernet" || enp.OperState != "DOWN" || enp.BridgePortOf != "vmbr0" || len(enp.IPv4) != 0 {
		t.Fatalf("enp2s0f0: %+v", enp)
	}
	wlp := findIface(t, info.Interfaces, "wlp1s0")
	if wlp.Type != "wireless" || wlp.SSID != "SHANUM_4G" || wlp.Connection != "SHANUM_4G" || wlp.BridgePortOf != "" {
		t.Fatalf("wlp1s0: %+v", wlp)
	}
	if len(wlp.IPv4) != 1 || wlp.IPv4[0] != "192.168.1.66/24" {
		t.Fatalf("ipv4 wlp1s0: %+v", wlp.IPv4)
	}
	if vmbr := findIface(t, info.Interfaces, "vmbr0"); vmbr.Type != "bridge" {
		t.Fatalf("vmbr0 type: %+v", vmbr)
	}
	if tap := findIface(t, info.Interfaces, "tapv100i0"); tap.Type != "other" {
		t.Fatalf("tap type: %+v", tap)
	}
}

func TestCollectNetworksBackendFallback(t *testing.T) {
	np := t.TempDir()
	oldNetplan := netplanDir
	netplanDir = np
	t.Cleanup(func() { netplanDir = oldNetplan })
	withNetStubs(t, map[string]netStub{
		"ip -j link show type bridge": {out: `[]`},
		"ip -j link show":             {out: `[]`},
		"ip -j addr show":             {out: `[]`},
		"nmcli -t -f RUNNING general": {err: fmt.Errorf("nmcli: tidak ada")},
	})
	// Tanpa file netplan → unknown; interfaces tetap slice kosong (bukan null).
	info := CollectNetworks()
	if info.Backend != "unknown" || info.Interfaces == nil || len(info.Interfaces) != 0 {
		t.Fatalf("tanpa nm/netplan: backend=%q interfaces=%v", info.Backend, info.Interfaces)
	}
	// Dengan file netplan → netplan.
	if err := os.WriteFile(filepath.Join(np, "01-test.yaml"), []byte("network:\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if info := CollectNetworks(); info.Backend != "netplan" {
		t.Fatalf("dengan netplan yaml: backend=%q", info.Backend)
	}
}

func TestCollectNetworksNotAware(t *testing.T) {
	root := withNetStubs(t, map[string]netStub{
		"ip -j link show type bridge":   {out: `[{"ifname":"vmbr0"}]`},
		"bridge -j vlan show dev vmbr0": {out: `{"vlan":{"vmbr0":{}}}`},
	})
	// filter "0" → false.
	writeFiltering(t, root, "vmbr0", "0")
	if info := CollectNetworks(); len(info.Bridges) != 1 || info.Bridges[0].VLANTagFiltering {
		t.Fatalf("filter=0 → false: %+v", info.Bridges)
	}
	// file absen → false (tanpa crash).
	if err := os.Remove(filepath.Join(root, "vmbr0", "bridge", "vlan_filtering")); err != nil {
		t.Fatal(err)
	}
	if info := CollectNetworks(); len(info.Bridges) != 1 || info.Bridges[0].VLANTagFiltering {
		t.Fatalf("filter absen → false: %+v", info.Bridges)
	}
}

func TestCollectNetworksNeverCrashes(t *testing.T) {
	// a) ip gagal → Bridges kosong.
	withNetStubs(t, map[string]netStub{
		"ip -j link show type bridge": {err: fmt.Errorf("ip: command not found")},
	})
	if info := CollectNetworks(); len(info.Bridges) != 0 {
		t.Fatalf("ip gagal → kosong: %+v", info.Bridges)
	}
	// b) ip OK, vlan show per-bridge gagal → bridge tetap ada (sysfs), ports kosong.
	root := withNetStubs(t, map[string]netStub{
		"ip -j link show type bridge":   {out: `[{"ifname":"vmbr0"}]`},
		"bridge -j vlan show dev vmbr0": {err: fmt.Errorf("RTNETLINK answers: Operation not supported")},
	})
	writeFiltering(t, root, "vmbr0", "1")
	info := CollectNetworks()
	if len(info.Bridges) != 1 || info.Bridges[0].Name != "vmbr0" || !info.Bridges[0].VLANTagFiltering || len(info.Bridges[0].Ports) != 0 {
		t.Fatalf("vlan show gagal → bridge tetap + ports kosong: %+v", info.Bridges)
	}
	// c) output ip junk → kosong.
	withNetStubs(t, map[string]netStub{
		"ip -j link show type bridge": {out: "junk"},
	})
	if info := CollectNetworks(); len(info.Bridges) != 0 {
		t.Fatalf("ip junk → kosong: %+v", info.Bridges)
	}
	// d) output vlan junk (ip OK) → bridge ada, ports kosong.
	root = withNetStubs(t, map[string]netStub{
		"ip -j link show type bridge":   {out: `[{"ifname":"vmbr0"}]`},
		"bridge -j vlan show dev vmbr0": {out: "not json"},
	})
	writeFiltering(t, root, "vmbr0", "1")
	info = CollectNetworks()
	if len(info.Bridges) != 1 || len(info.Bridges[0].Ports) != 0 {
		t.Fatalf("vlan junk → bridge + ports kosong: %+v", info.Bridges)
	}
	// e) JSON valid tapi vlan null → bridge ada, ports kosong (pin jalur parsed.VLAN==nil).
	root = withNetStubs(t, map[string]netStub{
		"ip -j link show type bridge":   {out: `[{"ifname":"vmbr0"}]`},
		"bridge -j vlan show dev vmbr0": {out: `{"vlan":null}`},
	})
	writeFiltering(t, root, "vmbr0", "1")
	info = CollectNetworks()
	if len(info.Bridges) != 1 || len(info.Bridges[0].Ports) != 0 {
		t.Fatalf("vlan null → bridge + ports kosong: %+v", info.Bridges)
	}
}
