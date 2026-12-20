package hypervisor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ogpve/internal/db"
)

// withSysClassNet mengalihkan root sysfs ke direktori sementara — test tak butuh root.
func withSysClassNet(t *testing.T) string {
	t.Helper()
	old := sysClassNet
	root := filepath.Join(t.TempDir(), "class", "net")
	sysClassNet = root
	t.Cleanup(func() { sysClassNet = old })
	return root
}

// writeFilter menulis nilai vlan_filtering bridge; val "" = file dihapus (absen).
func writeFilter(t *testing.T, root, bridge, val string) {
	t.Helper()
	dir := filepath.Join(root, bridge, "bridge")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "vlan_filtering")
	if val == "" {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return
	}
	if err := os.WriteFile(p, []byte(val+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func ptrInt(v int) *int { return &v }

func TestEnsureTapVlanAwareAppliesPVIDUntagged(t *testing.T) {
	root := withSysClassNet(t)
	writeFilter(t, root, "vmbr0", "1")
	var calls []string
	m := &Manager{CommandRunner: func(ctx context.Context, name string, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return "", nil
	}}
	if err := m.ensureTapVlan(context.Background(), "vmbr0", "tapv100i0", 10); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(calls, "\n")
	if !strings.Contains(joined, "bridge vlan del dev tapv100i0 vid 10") {
		t.Fatalf("del vid tidak dijalankan:\n%s", joined)
	}
	if !strings.Contains(joined, "bridge vlan add dev tapv100i0 vid 10 pvid untagged") {
		t.Fatalf("add pvid untagged tidak dijalankan:\n%s", joined)
	}
	if di, ai := strings.Index(joined, "vlan del"), strings.Index(joined, "vlan add"); di > ai {
		t.Fatalf("urutan harus del (abaikan hilang) lalu add:\n%s", joined)
	}
}

func TestEnsureTapVlanNotAwareFailsClosed(t *testing.T) {
	root := withSysClassNet(t)
	writeFilter(t, root, "vmbr0", "0")
	var calls []string
	m := &Manager{CommandRunner: func(ctx context.Context, name string, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return "", nil
	}}
	err := m.ensureTapVlan(context.Background(), "vmbr0", "tapv100i0", 10)
	if err == nil {
		t.Fatal("harus gagal (fail-closed) saat vlan_filtering != 1")
	}
	for _, want := range []string{"vlan_filtering", "vmbr0", "tapv100i0", "10", "ip link set vmbr0 type bridge vlan_filtering 1"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error tidak memuat %q: %v", want, err)
		}
	}
	if strings.Contains(strings.Join(calls, "\n"), "vlan add") {
		t.Fatalf("tidak boleh ada bridge vlan add saat fail-closed:\n%s", strings.Join(calls, "\n"))
	}
}

func TestEnsureTapVlanFilterMissingFailsClosed(t *testing.T) {
	root := withSysClassNet(t)
	writeFilter(t, root, "vmbr0", "") // file vlan_filtering absen
	m := &Manager{CommandRunner: func(ctx context.Context, name string, args ...string) (string, error) {
		return "", nil
	}}
	err := m.ensureTapVlan(context.Background(), "vmbr0", "tapv100i0", 10)
	if err == nil {
		t.Fatal("filter absen harus fail-closed")
	}
	if !strings.Contains(err.Error(), "vlan_filtering") {
		t.Fatalf("error harus menyebut vlan_filtering: %v", err)
	}
}

func TestEnsureTapVlanDelErrorTolerated(t *testing.T) {
	root := withSysClassNet(t)
	writeFilter(t, root, "vmbr0", "1")
	var added bool
	m := &Manager{CommandRunner: func(ctx context.Context, name string, args ...string) (string, error) {
		joined := strings.Join(args, " ")
		if joined == "vlan del dev tapv100i0 vid 10" {
			return "RTNETLINK answers: No such file", errors.New("RTNETLINK answers: No such file")
		}
		if joined == "vlan add dev tapv100i0 vid 10 pvid untagged" {
			added = true
		}
		return "", nil
	}}
	if err := m.ensureTapVlan(context.Background(), "vmbr0", "tapv100i0", 10); err != nil {
		t.Fatalf("del error (belum ada) harus ditoleransi: %v", err)
	}
	if !added {
		t.Fatal("add harus tetap dijalankan meski del error")
	}
}

func TestVlanUplinkWarningPresentWhenOnlyTap(t *testing.T) {
	m := &Manager{CommandRunner: func(ctx context.Context, name string, args ...string) (string, error) {
		return `{"vlan":{"tapv100i0":{"10":{"flags":["pvid","untagged"]}}}}`, nil
	}}
	w := m.vlanUplinkWarning(context.Background(), "vmbr0", "tapv100i0", 10)
	if w == "" || !strings.Contains(w, "trunk uplink") || !strings.Contains(w, "10") {
		t.Fatalf("warning harus ada + menyebut trunk uplink & vid: %q", w)
	}
}

func TestVlanUplinkWarningAbsentWhenUplinkTagged(t *testing.T) {
	m := &Manager{CommandRunner: func(ctx context.Context, name string, args ...string) (string, error) {
		return `{"vlan":{"eno1":{"10":{}},"tapv100i0":{"10":{"flags":["pvid","untagged"]}}}}`, nil
	}}
	if w := m.vlanUplinkWarning(context.Background(), "vmbr0", "tapv100i0", 10); w != "" {
		t.Fatalf("uplink ter-tag → tidak boleh warning: %q", w)
	}
}

func TestVlanUplinkWarningSkipsOnErrorOrJunk(t *testing.T) {
	errRunner := &Manager{CommandRunner: func(ctx context.Context, name string, args ...string) (string, error) {
		return "", errors.New("command not found")
	}}
	if w := errRunner.vlanUplinkWarning(context.Background(), "vmbr0", "tapv100i0", 10); w != "" {
		t.Fatalf("runner error → skip diam-diam: %q", w)
	}
	junkRunner := &Manager{CommandRunner: func(ctx context.Context, name string, args ...string) (string, error) {
		return "not json at all", nil
	}}
	if w := junkRunner.vlanUplinkWarning(context.Background(), "vmbr0", "tapv100i0", 10); w != "" {
		t.Fatalf("parse gagal → skip diam-diam: %q", w)
	}
}

func TestVlanWarningsTapModeSilent(t *testing.T) {
	if w := vlanWarnings([]db.VMNIC{{Bridge: "vmbr0", VLANTag: ptrInt(10)}}, "tap"); len(w) != 0 {
		t.Fatalf("mode tap harus sunyi (ditegakkan di jalur ensure): %v", w)
	}
}

func TestVlanWarningsBridgeHelperWarns(t *testing.T) {
	w := vlanWarnings([]db.VMNIC{{Bridge: "vmbr0", VLANTag: ptrInt(10)}}, "bridge")
	if len(w) != 1 || !strings.Contains(w[0], "bridge-helper") || !strings.Contains(w[0], "10") {
		t.Fatalf("warning bridge-helper (regresi celah silent): %v", w)
	}
}

func TestVlanWarningsUserModeKeepsExistingText(t *testing.T) {
	w := vlanWarnings([]db.VMNIC{{Bridge: "vmbr0", VLANTag: ptrInt(10)}}, "user")
	if len(w) != 1 || !strings.Contains(w[0], "diabaikan pada mode user") || !strings.Contains(w[0], "10") {
		t.Fatalf("teks warning user existing dipertahankan: %v", w)
	}
}

func TestVlanWarningsNilZeroNoWarning(t *testing.T) {
	for _, mode := range []string{"tap", "bridge", "user", "none"} {
		for _, n := range []db.VMNIC{{Bridge: "vmbr0"}, {Bridge: "vmbr0", VLANTag: ptrInt(0)}} {
			if w := vlanWarnings([]db.VMNIC{n}, mode); len(w) != 0 {
				t.Fatalf("mode %s tag nil/0 harus sunyi: %v", mode, w)
			}
		}
	}
}
