package hypervisor

import (
	"encoding/json"
	"testing"
)

func TestParseProcPidCPU(t *testing.T) {
	// comm dengan spasi di dalam kurung tetap bisa di-parse dari ')'
	content := "1234 (qemu-system-x86_64) S 1 2 3 4 5 6 7 8 9 10 11 150 50 0 0"
	// field setelah comm: state=S(0) ... utime ada di index 11, stime 12
	// Susun eksplisit: state + 10 kolom abu + utime(150) + stime(50)
	content = "1234 (qemu system) S 0 0 0 0 0 0 0 0 0 0 150 50 0 0"
	got, err := parseProcPidCPU(content)
	if err != nil {
		t.Fatal(err)
	}
	if got != 200 {
		t.Fatalf("cpu ticks = %d, harap 200 (150+50)", got)
	}
}

func TestParseVmRSS(t *testing.T) {
	if got := parseVmRSS("VmRSS:\t   2048 kB\nVmSize:\t99999 kB\n"); got != 2048*1024 {
		t.Fatalf("rss = %d", got)
	}
}

func TestCPUPercentAndByteRates(t *testing.T) {
	// 2 detik, 2 core: 300 ticks = 3 dtk CPU -> 3/(2*2)=75%
	if got := CPUPercent(1000, 1300, 2.0, 2); got != 75.0 {
		t.Fatalf("cpu%% = %v, harap 75", got)
	}
	r, w := ByteRates(1000, 3000, 500, 500, 2.0)
	if r != 1000 || w != 0 {
		t.Fatalf("rates r=%v w=%v", r, w)
	}
	// counter reset (restart) -> 0, bukan negatif
	r2, _ := ByteRates(3000, 100, 0, 100, 1.0)
	if r2 != 0 {
		t.Fatalf("reset rate = %v", r2)
	}
}

func TestParseBalloonMBForms(t *testing.T) {
	if got := ParseBalloonMB(json.RawMessage(`2048`)); got != 2048 {
		t.Fatalf("bentuk angka: %d", got)
	}
	if got := ParseBalloonMB(json.RawMessage(`{"actual":1024}`)); got != 1024 {
		t.Fatalf("bentuk objek: %d", got)
	}
	if got := ParseBalloonMB(json.RawMessage(`bukan-json`)); got != 0 {
		t.Fatalf("sampah harus 0: %d", got)
	}
}

func TestSumBlockStatsFiltersOwnDrives(t *testing.T) {
	raw, _ := json.Marshal([]map[string]any{
		{"device": "drive-virtio0", "stats": map[string]any{"rd_bytes": 1000, "wr_bytes": 500}},
		{"device": "drive-scsi0", "stats": map[string]any{"rd_bytes": 200, "wr_bytes": 100}},
		{"device": "cloudinit", "stats": map[string]any{"rd_bytes": 9999, "wr_bytes": 9999}},
	})
	r, w := SumBlockStats(raw)
	if r != 1200 || w != 600 {
		t.Fatalf("sum r=%d w=%d, harap 1200/600", r, w)
	}
}
