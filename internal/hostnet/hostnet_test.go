package hostnet

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ogpve/internal/nodeinfo"
)

type fakeRunner struct {
	calls [][]string
	out   map[string]string
	fail  map[string]error
}

func fakeKey(name string, args ...string) string { return name + " " + strings.Join(args, " ") }

func (f *fakeRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	key := fakeKey(name, args...)
	if f.fail != nil {
		if err, ok := f.fail[key]; ok {
			return "", err
		}
	}
	if f.out != nil {
		if v, ok := f.out[key]; ok {
			return v, nil
		}
	}
	switch {
	case key == "nmcli -t -f RUNNING general":
		return "running\n", nil
	case strings.HasPrefix(key, "nmcli connection show "):
		return "", fmt.Errorf("tidak ada koneksi")
	case key == "iw dev wlp1s0 info":
		return "ifname wlp1s0\n\t4addr: on\n", nil
	case key == "ip route":
		return "default via 192.168.1.1 dev vmbr1 proto dhcp metric 600\n", nil
	case key == "ip link show enp2s0f0" || key == "ip link show wlp1s0":
		return "3: x: <BROADCAST> master vmbr1\n", nil
	case key == "ip -br addr show vmbr1":
		return "vmbr1 UP 192.168.1.168/24\n", nil
	case strings.HasPrefix(key, "nmcli connection add"),
		strings.HasPrefix(key, "nmcli connection modify"),
		strings.HasPrefix(key, "nmcli connection up"),
		strings.HasPrefix(key, "nmcli connection down"),
		strings.HasPrefix(key, "nmcli connection delete"),
		strings.HasPrefix(key, "nmcli device disconnect"),
		key == "iw dev wlp1s0 set 4addr on":
		return "ok\n", nil
	}
	return "", fmt.Errorf("perintah tak diprogram: %s", key)
}

// joined memakai "|" agar argumen kosong (master "") tetap terlihat.
func (f *fakeRunner) joined() []string {
	out := make([]string, len(f.calls))
	for i, c := range f.calls {
		out[i] = strings.Join(c, "|")
	}
	return out
}

func (f *fakeRunner) find(substr string) int {
	for i, j := range f.joined() {
		if strings.Contains(j, substr) {
			return i
		}
	}
	return -1
}

func (f *fakeRunner) findLast(substr string) int {
	latest := -1
	for i, j := range f.joined() {
		if strings.Contains(j, substr) {
			latest = i
		}
	}
	return latest
}

func (f *fakeRunner) assertOrder(t *testing.T, a, b string) {
	t.Helper()
	ia, ib := f.find(a), f.find(b)
	if ia < 0 || ib < 0 || ia >= ib {
		t.Fatalf("urutan %q (%d) harus sebelum %q (%d); calls=%v", a, ia, b, ib, f.joined())
	}
}

func (f *fakeRunner) assertNoMutation(t *testing.T) {
	t.Helper()
	for _, j := range f.joined() {
		for _, bad := range []string{"connection|add", "connection|modify", "connection|up", "connection|down", "connection|delete", "device|disconnect"} {
			if strings.Contains(j, bad) {
				t.Fatalf("preflight tidak boleh mutasi, ditemukan: %s (semua calls=%v)", j, f.joined())
			}
		}
	}
}

func testDriver(t *testing.T, fake *fakeRunner, inv nodeinfo.NetworksInfo, tapErr error) (*Driver, string, string) {
	t.Helper()
	dir := t.TempDir()
	bridgeConf := filepath.Join(dir, "bridge.conf")
	if err := os.WriteFile(bridgeConf, []byte("allow vmbr0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := &Driver{
		Run:            fake.Run,
		Inventory:      func() nodeinfo.NetworksInfo { return inv },
		LookPath:       func(string) (string, error) { return "/usr/sbin/iw", nil },
		DispatcherPath: filepath.Join(dir, "dispatcher.d", "90-ogpve-wifi-4addr"),
		BridgeConfPath: bridgeConf,
		PollInterval:   time.Millisecond,
		PollAttempts:   1,
		TapTest: func(context.Context, *Driver, string) error {
			return tapErr
		},
	}
	return d, bridgeConf, d.DispatcherPath
}

func discardLog(string, string, ...any) {}

func TestValidBridgeName(t *testing.T) {
	for _, ok := range []string{"vmbr0", "vmbr1", "vmbr12"} {
		if !ValidBridgeName(ok) {
			t.Fatalf("%q harus valid", ok)
		}
	}
	for _, bad := range []string{"", "br0", "vmbr", "vmbr1a", "vmbr-1", "VMBR1"} {
		if ValidBridgeName(bad) {
			t.Fatalf("%q harus tidak valid", bad)
		}
	}
	if _, err := ParseParamsCreate(`{"name":"vmbr1","port":"wlp1s0","password":"x"}`); err == nil {
		t.Fatal("params dengan field asing (password) harus ditolak")
	}
}

func TestCreateEthernetNoProfile(t *testing.T) {
	fake := &fakeRunner{}
	inv := nodeinfo.NetworksInfo{
		Bridges:    []nodeinfo.BridgeInfo{{Name: "vmbr0"}},
		Interfaces: []nodeinfo.InterfaceInfo{{Name: "enp2s0f0", Type: "ethernet", OperState: "DOWN"}},
	}
	d, bridgeConf, dispatcher := testDriver(t, fake, inv, nil)
	if err := d.Create(context.Background(), discardLog, CreateRequest{Name: "vmbr1", Port: "enp2s0f0"}); err != nil {
		t.Fatal(err)
	}
	fake.assertOrder(t, "connection|add|type|bridge", "connection|add|type|ethernet")
	fake.assertOrder(t, "connection|add|type|ethernet", "connection|up|vmbr1")
	data, _ := os.ReadFile(bridgeConf)
	if !strings.Contains(string(data), "allow vmbr1") {
		t.Fatalf("bridge.conf harus allow vmbr1: %q", data)
	}
	if _, err := os.Stat(dispatcher); !os.IsNotExist(err) {
		t.Fatal("dispatcher tidak boleh dipasang untuk ethernet")
	}
}

func TestCreateWiFiSuccess(t *testing.T) {
	fake := &fakeRunner{}
	inv := nodeinfo.NetworksInfo{
		Bridges: []nodeinfo.BridgeInfo{{Name: "vmbr0"}},
		Interfaces: []nodeinfo.InterfaceInfo{{Name: "wlp1s0", Type: "wireless",
			Connection: "SHANUM_4G", IPv4: []string{"192.168.1.66/24"}}},
	}
	d, bridgeConf, dispatcher := testDriver(t, fake, inv, nil)
	if err := d.Create(context.Background(), discardLog, CreateRequest{Name: "vmbr1", Port: "wlp1s0"}); err != nil {
		t.Fatal(err)
	}
	fake.assertOrder(t, "device|disconnect|wlp1s0", "iw|dev|wlp1s0|set|4addr|on")
	fake.assertOrder(t, "iw|dev|wlp1s0|set|4addr|on", "connection|modify|SHANUM_4G")
	fake.assertOrder(t, "connection|modify|SHANUM_4G", "connection|up|vmbr1")
	data, err := os.ReadFile(dispatcher)
	if err != nil || !strings.Contains(string(data), "iw dev wlp1s0 set 4addr on") {
		t.Fatalf("dispatcher: %q err=%v", data, err)
	}
	conf, _ := os.ReadFile(bridgeConf)
	if !strings.Contains(string(conf), "allow vmbr1") {
		t.Fatalf("bridge.conf: %q", conf)
	}
}

func TestCreateWiFiTapFailRollbacks(t *testing.T) {
	fake := &fakeRunner{}
	inv := nodeinfo.NetworksInfo{
		Interfaces: []nodeinfo.InterfaceInfo{{Name: "wlp1s0", Type: "wireless", Connection: "SHANUM_4G"}},
	}
	d, _, _ := testDriver(t, fake, inv, fmt.Errorf("dhcp timeout"))
	err := d.Create(context.Background(), discardLog, CreateRequest{Name: "vmbr1", Port: "wlp1s0"})
	if err == nil || !strings.Contains(err.Error(), "uji DHCP") {
		t.Fatalf("harus gagal di uji tap: %v", err)
	}
	iUp := fake.find("connection|up|vmbr1")
	iUnslave := fake.find("connection.master||connection.slave-type|")
	iDelBridge := fake.findLast("connection|delete|vmbr1")
	iUpProfile := fake.findLast("connection|up|SHANUM_4G")
	if !(iUp >= 0 && iUnslave > iUp && iDelBridge > iUnslave && iUpProfile > iDelBridge) {
		t.Fatalf("urutan rollback salah: up=%d unslave=%d del=%d upProfile=%d calls=%v",
			iUp, iUnslave, iDelBridge, iUpProfile, fake.joined())
	}
}

func TestCreatePreflightNoMutation(t *testing.T) {
	// Port sudah jadi port bridge lain.
	fake := &fakeRunner{}
	inv := nodeinfo.NetworksInfo{
		Interfaces: []nodeinfo.InterfaceInfo{{Name: "wlp1s0", Type: "wireless", Connection: "SHANUM_4G", BridgePortOf: "vmbr0"}},
	}
	d, _, _ := testDriver(t, fake, inv, nil)
	if err := d.Create(context.Background(), discardLog, CreateRequest{Name: "vmbr1", Port: "wlp1s0"}); err == nil {
		t.Fatal("port yang sudah dipakai bridge harus ditolak")
	}
	fake.assertNoMutation(t)

	// iw tidak ada.
	fake2 := &fakeRunner{}
	inv2 := nodeinfo.NetworksInfo{
		Interfaces: []nodeinfo.InterfaceInfo{{Name: "wlp1s0", Type: "wireless", Connection: "SHANUM_4G"}},
	}
	d2, _, _ := testDriver(t, fake2, inv2, nil)
	d2.LookPath = func(string) (string, error) { return "", fmt.Errorf("not found") }
	if err := d2.Create(context.Background(), discardLog, CreateRequest{Name: "vmbr1", Port: "wlp1s0"}); err == nil {
		t.Fatal("iw absen harus ditolak")
	}
	fake2.assertNoMutation(t)

	// Wi-Fi tanpa profil aktif.
	fake3 := &fakeRunner{}
	inv3 := nodeinfo.NetworksInfo{
		Interfaces: []nodeinfo.InterfaceInfo{{Name: "wlp1s0", Type: "wireless"}},
	}
	d3, _, _ := testDriver(t, fake3, inv3, nil)
	if err := d3.Create(context.Background(), discardLog, CreateRequest{Name: "vmbr1", Port: "wlp1s0"}); err == nil {
		t.Fatal("Wi-Fi tanpa profil aktif harus ditolak")
	}
	fake3.assertNoMutation(t)
}

func TestCreateUnsupportedBackend(t *testing.T) {
	fake := &fakeRunner{out: map[string]string{"nmcli -t -f RUNNING general": "disabled\n"}}
	d, _, _ := testDriver(t, fake, nodeinfo.NetworksInfo{}, nil)
	err := d.Create(context.Background(), discardLog, CreateRequest{Name: "vmbr1", Port: "enp2s0f0"})
	if err == nil || !strings.Contains(err.Error(), "NetworkManager") {
		t.Fatalf("harus error backend: %v", err)
	}
	fake.assertNoMutation(t)
}

func TestTapDHCPTestUsesVethNotTap(t *testing.T) {
	okOut := map[string]string{
		"ip route show default":                                                     "default via 192.168.1.1 dev vmbr1 proto dhcp\n",
		"ip link add ogtest0 type veth peer name oghost0":                           "ok\n",
		"ip link set oghost0 master vmbr1":                                          "ok\n",
		"ip link set oghost0 up":                                                    "ok\n",
		"ip netns add ogtest":                                                       "ok\n",
		"ip link set ogtest0 netns ogtest":                                          "ok\n",
		"ip netns exec ogtest ip link set ogtest0 up":                               "ok\n",
		"ip netns exec ogtest busybox udhcpc -i ogtest0 -n -q -t 10 -T 3":           "udhcpc: lease of 192.168.1.6 obtained from 192.168.1.1, lease time 86400\n",
		"ip netns exec ogtest ip -4 -o addr show ogtest0":                           "2: ogtest0 inet 192.168.1.6/24 scope global ogtest0\n",
		"ip netns exec ogtest ip addr replace 192.168.1.6/24 dev ogtest0":           "ok\n",
		"ip netns exec ogtest ip route replace default via 192.168.1.1 dev ogtest0": "ok\n",
		"ip netns exec ogtest ping -c 2 -W 3 192.168.1.1":                           "64 bytes from 192.168.1.1\n",
	}
	fake := &fakeRunner{out: okOut}
	look := func(name string) (string, error) {
		if name == "busybox" {
			return "/usr/bin/busybox", nil
		}
		return "", fmt.Errorf("tidak ada")
	}
	if err := tapDHCPTest(context.Background(), fake.Run, "vmbr1", look); err != nil {
		t.Fatalf("uji veth harus lolos: %v (calls=%v)", err, fake.joined())
	}
	if fake.find("type|veth") < 0 {
		t.Fatalf("uji harus memakai veth: %v", fake.joined())
	}
	for _, j := range fake.joined() {
		if strings.Contains(j, "tuntap") {
			t.Fatalf("uji tidak boleh memakai tap (frame hilang tanpa pembuka): %s", j)
		}
	}

	// DHCP gagal → error, dan tetap dibersihkan.
	fake2 := &fakeRunner{
		out:  okOut,
		fail: map[string]error{"ip netns exec ogtest busybox udhcpc -i ogtest0 -n -q -t 10 -T 3": fmt.Errorf("exit 1")},
	}
	if err := tapDHCPTest(context.Background(), fake2.Run, "vmbr1", look); err == nil {
		t.Fatal("DHCP gagal harus menghasilkan error uji")
	}
}

func TestDeleteWiFiBridge(t *testing.T) {
	fake := &fakeRunner{}
	inv := nodeinfo.NetworksInfo{
		Bridges:    []nodeinfo.BridgeInfo{{Name: "vmbr1", Ports: []nodeinfo.PortInfo{{Name: "wlp1s0"}}}},
		Interfaces: []nodeinfo.InterfaceInfo{{Name: "wlp1s0", Type: "wireless", Connection: "SHANUM_4G", BridgePortOf: "vmbr1"}},
	}
	d, bridgeConf, dispatcher := testDriver(t, fake, inv, nil)
	if err := os.MkdirAll(filepath.Dir(dispatcher), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dispatcher, []byte("#!/bin/sh\niw dev wlp1s0 set 4addr on\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bridgeConf, []byte("allow vmbr1\nallow vmbr0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := d.Delete(context.Background(), discardLog, DeleteRequest{Name: "vmbr1"}); err != nil {
		t.Fatal(err)
	}
	fake.assertOrder(t, "connection|down|vmbr1", "connection.master||connection.slave-type|")
	fake.assertOrder(t, "connection|up|SHANUM_4G", "connection|delete|vmbr1")
	if _, err := os.Stat(dispatcher); !os.IsNotExist(err) {
		t.Fatal("dispatcher harus dicabut")
	}
	conf, _ := os.ReadFile(bridgeConf)
	if strings.Contains(string(conf), "allow vmbr1") || !strings.Contains(string(conf), "allow vmbr0") {
		t.Fatalf("bridge.conf sesudah delete: %q", conf)
	}
}
