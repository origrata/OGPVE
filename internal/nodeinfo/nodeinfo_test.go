package nodeinfo

import "testing"

func TestParseOSRelease(t *testing.T) {
	kv, err := parseOSRelease("NAME=\"Ubuntu\"\nID=ubuntu\nVERSION_ID=\"26.04\"\nVERSION=\"26.04 LTS (Resolute Raccoon)\"\n# komentar\n")
	if err != nil {
		t.Fatal(err)
	}
	if kv["ID"] != "ubuntu" || kv["VERSION_ID"] != "26.04" {
		t.Fatalf("hasil tidak sesuai: %v", kv)
	}
}

func TestParseMeminfo(t *testing.T) {
	mem, err := parseMeminfo("MemTotal:       16384000 kB\nMemAvailable:    8192000 kB\nSwapTotal:       2097152 kB\nSwapFree:        1048576 kB\n")
	if err != nil {
		t.Fatal(err)
	}
	if mem.TotalBytes != 16384000*1024 || mem.UsedBytes != (16384000-8192000)*1024 {
		t.Fatalf("mem tidak sesuai: %+v", mem)
	}
}

func TestUtilizationPercent(t *testing.T) {
	a := cpuTimes{idle: 100, total: 200}
	b := cpuTimes{idle: 150, total: 400} // separuh waktu idle pada interval
	if got := utilizationPercent(a, b); got != 75.0 {
		t.Fatalf("utilisasi = %v, harap 75", got)
	}
}

func TestParseScopePackages(t *testing.T) {
	got := parseScopePackages("# komentar\nqemu | qemu-kvm, qemu-utils\nlinux | linux-image-generic # catatan\n")
	want := []string{"qemu", "qemu-kvm", "qemu-utils", "linux", "linux-image-generic"}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

func TestCPUVirtualizationFlag(t *testing.T) {
	if got := cpuVirtualizationFlag("flags\t\t: fpu vmx ss\n"); got != "vmx" {
		t.Fatalf("vmx: %q", got)
	}
	if got := cpuVirtualizationFlag("flags\t\t: fpu de\n"); got != "" {
		t.Fatalf("kosong: %q", got)
	}
}
