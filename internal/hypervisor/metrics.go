package hypervisor

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"ogpve/internal/db"
)

// Collector memungut metrik VM berjalan secara berkala:
//   - CPU%: delta utime+stime proses QEMU dari /proc/<pid>/stat terhadap vCPU teralokasi
//   - Memori: RSS proses host (/proc/<pid>/status) + memori guest dari virtio-balloon (QMP)
//   - Disk: counter rd/wr bytes QMP query-blockstats (device drive-*) + laju dari delta
//
// Interval default 10 detik; retensi mentah 7 hari (prune berkala).
type Collector struct {
	Store     *db.Store
	Manager   *Manager
	Logger    *slog.Logger
	Interval  time.Duration
	Retention time.Duration
	// LocalNodeID identitas node lokal (hostname); VM yang node_id-nya
	// berbeda tidak boleh diproses oleh collector ini (pidfile/QMP-nya
	// ada di run-dir node lain).
	LocalNodeID string

	mu    sync.Mutex
	last  map[int]sampleState
	cycle int
}

type sampleState struct {
	ts         time.Time
	cpuTicks   int64
	readBytes  int64
	writeBytes int64
}

func (c *Collector) logger() *slog.Logger {
	if c.Logger != nil {
		return c.Logger
	}
	return slog.Default()
}

func (c *Collector) interval() time.Duration {
	if c.Interval > 0 {
		return c.Interval
	}
	return 10 * time.Second
}

func (c *Collector) retention() time.Duration {
	if c.Retention > 0 {
		return c.Retention
	}
	return 7 * 24 * time.Hour
}

// Run berjalan sampai ctx dibatalkan.
func (c *Collector) Run(ctx context.Context) {
	c.mu.Lock()
	if c.last == nil {
		c.last = map[int]sampleState{}
	}
	c.mu.Unlock()
	c.logger().Info("metrics collector mulai", "interval", c.interval().String())
	ticker := time.NewTicker(c.interval())
	defer ticker.Stop()
	c.collectOnce(ctx)
	for {
		select {
		case <-ctx.Done():
			c.logger().Info("metrics collector berhenti")
			return
		case <-ticker.C:
			c.collectOnce(ctx)
		}
	}
}

func (c *Collector) collectOnce(ctx context.Context) {
	vms, err := c.Store.ListVMs(ctx)
	if err != nil {
		c.logger().Warn("metrics: list VM gagal", "error", err)
		return
	}
	now := time.Now()
	for _, vm := range vms {
		if !c.ownsVM(vm) {
			continue
		}
		if vm.Status != "running" && vm.Status != "paused" {
			// bersihkan state sampel VM yang berhenti agar laju berikutnya bersih
			c.mu.Lock()
			delete(c.last, vm.VMID)
			c.mu.Unlock()
			continue
		}
		c.collectVM(ctx, vm, now)
	}

	c.mu.Lock()
	c.cycle++
	due := c.cycle%360 == 0 // ~per jam pada interval 10 dtk
	c.mu.Unlock()
	if due {
		before := now.Add(-c.retention())
		if err := c.Store.PruneMetrics(ctx, before); err != nil {
			c.logger().Warn("metrics: prune gagal", "error", err)
		}
	}
}

// ownsVM melindungi collector agar hanya memproses VM milik node lokal.
// VM yang node_id-nya berbeda memiliki pidfile/QMP di run-dir node lain;
// memprosesnya di sini akan salah menandai status "stopped".
func (c *Collector) ownsVM(vm db.VM) bool {
	if vm.NodeID == "" || vm.NodeID == c.localNodeHostname() {
		return true
	}
	c.logger().Warn("metrics: skip VM milik node lain", "vmid", vm.VMID, "node_id", vm.NodeID)
	return false
}

func (c *Collector) localNodeHostname() string {
	if c.LocalNodeID != "" {
		return c.LocalNodeID
	}
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	return h
}

func (c *Collector) collectVM(ctx context.Context, vm db.VM, now time.Time) {
	if !c.ownsVM(vm) {
		return
	}
	pidPath := filepath.Join(c.Manager.runDir(), fmt.Sprintf("%d.pid", vm.VMID))
	pidBytes, err := os.ReadFile(pidPath)
	if err != nil {
		// Status DB bilang berjalan tetapi pidfile hilang (QEMU yang mati
		// membersihkannya; agent sebelumnya bisa mati sebelum menyinkronkan).
		if os.IsNotExist(err) {
			c.Manager.setStatus(ctx, vm.VMID, "stopped")
			c.mu.Lock()
			delete(c.last, vm.VMID)
			c.mu.Unlock()
		}
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
	if err != nil || pid <= 0 {
		return
	}
	if err := syscall.Kill(pid, 0); err != nil {
		// Proses mati tetapi status DB masih running: sinkronkan ke stopped.
		c.Manager.setStatus(ctx, vm.VMID, "stopped")
		c.mu.Lock()
		delete(c.last, vm.VMID)
		c.mu.Unlock()
		return
	}

	statContent, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return
	}
	cpuTicks, err := parseProcPidCPU(string(statContent))
	if err != nil {
		return
	}
	var memRSS int64
	if statusBytes, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid)); err == nil {
		memRSS = parseVmRSS(string(statusBytes))
	}

	// Disk + balloon lewat QMP (best-effort dalam satu koneksi).
	var readBytes, writeBytes, guestBytes int64
	client, err := DialQMP(c.Manager.SocketPath(vm.VMID))
	if err != nil {
		// Socket QMP hilang = proses QEMU sudah mati (agent sebelumnya mati
		// tanpa menyinkronkan status). Pidfile saja tidak dipercaya: pid bisa
		// dipakai ulang proses lain.
		if _, statErr := os.Stat(c.Manager.SocketPath(vm.VMID)); os.IsNotExist(statErr) {
			c.Manager.setStatus(ctx, vm.VMID, "stopped")
			c.mu.Lock()
			delete(c.last, vm.VMID)
			c.mu.Unlock()
		}
		return
	}
	qctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	if raw, err := client.QueryBlockStatsRaw(qctx); err == nil {
		readBytes, writeBytes = SumBlockStats(raw)
	}
	if actualMB, err := client.QueryBalloonMB(qctx); err == nil && actualMB > 0 {
		guestBytes = actualMB * 1024 * 1024
		// Driver balloon guest yang belum melapor bisa menghasilkan nilai raksasa
		// (placeholder); buang yang melebihi RAM VM yang dialokasikan.
		if guestBytes > int64(vm.MemoryMB)*1024*1024 {
			guestBytes = 0
		}
	}
	cancel()
	_ = client.Close()
	c.collectGuestInfo(ctx, vm)

	c.mu.Lock()
	prev, hadPrev := c.last[vm.VMID]
	c.last[vm.VMID] = sampleState{ts: now, cpuTicks: cpuTicks, readBytes: readBytes, writeBytes: writeBytes}
	c.mu.Unlock()

	var cpuPct, readBps, writeBps float64
	if hadPrev {
		elapsed := now.Sub(prev.ts).Seconds()
		if elapsed > 0 {
			cpuPct = CPUPercent(prev.cpuTicks, cpuTicks, elapsed, vm.Cores)
			readBps, writeBps = ByteRates(prev.readBytes, readBytes, prev.writeBytes, writeBytes, elapsed)
		}
	}

	metric := db.Metric{
		VMID: vm.VMID, TS: now.UTC().Format(dbMetricLayout),
		CPUPercent: cpuPct, MemRSSBytes: memRSS, MemGuestBytes: guestBytes,
		DiskReadBytes: readBytes, DiskWriteBytes: writeBytes,
		DiskReadBps: readBps, DiskWriteBps: writeBps,
	}
	if err := c.Store.InsertMetric(ctx, metric); err != nil {
		c.logger().Warn("metrics: simpan sampel gagal", "vmid", vm.VMID, "error", err)
	}
}

const dbMetricLayout = "2006-01-02 15:04:05"

// parseProcPidCPU membaca utime+stime (field 14+15) dari /proc/<pid>/stat.
// comm dalam kurung bisa berisi spasi, jadi parsing dimulai setelah ')' terakhir.
func parseProcPidCPU(content string) (int64, error) {
	idx := strings.LastIndex(content, ")")
	if idx < 0 {
		return 0, fmt.Errorf("format stat tidak dikenal")
	}
	fields := strings.Fields(content[idx+1:])
	// fields[0] = state (field 3); utime field 14 -> index 11, stime field 15 -> index 12
	if len(fields) < 13 {
		return 0, fmt.Errorf("kolom stat kurang")
	}
	utime, err := strconv.ParseInt(fields[11], 10, 64)
	if err != nil {
		return 0, err
	}
	stime, err := strconv.ParseInt(fields[12], 10, 64)
	if err != nil {
		return 0, err
	}
	return utime + stime, nil
}

// parseVmRSS membaca VmRSS dari /proc/<pid>/status (kB -> byte).
func parseVmRSS(content string) int64 {
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				if kb, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
					return kb * 1024
				}
			}
		}
	}
	return 0
}

// CPUPercent menghitung persentase terhadap total vCPU teralokasi
// (100% = semua vCPU sibuk penuh). Ticks memakai USER_HZ=100 Linux umum.
func CPUPercent(prevTicks, curTicks int64, elapsedSeconds float64, cores int) float64 {
	if cores <= 0 || elapsedSeconds <= 0 {
		return 0
	}
	delta := float64(curTicks - prevTicks)
	if delta < 0 {
		return 0
	}
	pct := delta / 100.0 / elapsedSeconds / float64(cores) * 100
	if pct < 0 {
		return 0
	}
	return pct
}

// ByteRates menghitung laju baca/tulis (byte/dtk) dari delta counter.
func ByteRates(prevRead, curRead, prevWrite, curWrite int64, elapsedSeconds float64) (float64, float64) {
	if elapsedSeconds <= 0 {
		return 0, 0
	}
	rate := func(prev, cur int64) float64 {
		d := cur - prev
		if d < 0 {
			return 0 // counter reset (VM restart)
		}
		return float64(d) / elapsedSeconds
	}
	return rate(prevRead, curRead), rate(prevWrite, curWrite)
}

// SumBlockStats menjumlahkan rd/wr bytes semua device milik drive-*
// (drive-virtio0, drive-scsi0, ...); device cloudinit/loop tidak termasuk.
func SumBlockStats(raw json.RawMessage) (readBytes, writeBytes int64) {
	var blocks []struct {
		Device string `json:"device"`
		Stats  struct {
			RdBytes int64 `json:"rd_bytes"`
			WrBytes int64 `json:"wr_bytes"`
		} `json:"stats"`
	}
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return 0, 0
	}
	for _, b := range blocks {
		if strings.HasPrefix(b.Device, "drive-") {
			readBytes += b.Stats.RdBytes
			writeBytes += b.Stats.WrBytes
		}
	}
	return readBytes, writeBytes
}
