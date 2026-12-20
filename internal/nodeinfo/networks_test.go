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
