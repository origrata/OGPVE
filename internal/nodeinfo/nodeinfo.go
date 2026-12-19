// Package nodeinfo mengumpulkan informasi node secara read-only dari sistem Linux
// (procfs, /dev/kvm, dpkg). Tidak ada mutasi apa pun di paket ini.
package nodeinfo

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"ogpve/internal/dockdrv"
)

// KVMInfo hasil pemeriksaan kesiapan virtualisasi host.
type KVMInfo struct {
	Available         bool   `json:"available"`
	Device            string `json:"device"`
	DeviceExists      bool   `json:"device_exists"`
	DeviceAccessible  bool   `json:"device_accessible"`
	CPUVirtualization string `json:"cpu_virtualization,omitempty"` // "vmx", "svm", atau ""
	Detail            string `json:"detail"`
}

// CPUInfo ringkasan prosesor host.
type CPUInfo struct {
	Model              string  `json:"model"`
	LogicalCores       int     `json:"logical_cores"`
	UtilizationPercent float64 `json:"utilization_percent"`
}

// MemoryInfo dari /proc/meminfo (satuan byte).
type MemoryInfo struct {
	TotalBytes     uint64 `json:"total_bytes"`
	AvailableBytes uint64 `json:"available_bytes"`
	UsedBytes      uint64 `json:"used_bytes"`
	SwapTotalBytes uint64 `json:"swap_total_bytes"`
	SwapFreeBytes  uint64 `json:"swap_free_bytes"`
}

// DiskInfo kapasitas filesystem tempat path berada.
type DiskInfo struct {
	Path       string `json:"path"`
	TotalBytes uint64 `json:"total_bytes"`
	FreeBytes  uint64 `json:"free_bytes"`
	UsedBytes  uint64 `json:"used_bytes"`
}

// PackageVersion satu baris versi paket terpasang (binary) dari dpkg.
type PackageVersion struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// Info adalah snapshot lengkap satu node.
type Info struct {
	Hostname        string           `json:"hostname"`
	OSName          string           `json:"os_name,omitempty"`
	OSID            string           `json:"os_id,omitempty"`
	OSVersionID     string           `json:"os_version_id,omitempty"`
	OSVersion       string           `json:"os_version,omitempty"`
	KernelRelease   string           `json:"kernel_release,omitempty"`
	KernelVersion   string           `json:"kernel_version,omitempty"`
	Architecture    string           `json:"architecture,omitempty"`
	UptimeSeconds   float64          `json:"uptime_seconds"`
	BootTime        string           `json:"boot_time,omitempty"`
	CPU             CPUInfo          `json:"cpu"`
	Memory          MemoryInfo       `json:"memory"`
	Disk            DiskInfo         `json:"disk"`
	KVM             KVMInfo          `json:"kvm"`
	DockerAvailable bool             `json:"docker_available"`
	DockerVersion   string           `json:"docker_version,omitempty"`
	Packages        []PackageVersion `json:"packages,omitempty"`
	Warnings        []string         `json:"warnings,omitempty"`
	CollectedAt     string           `json:"collected_at"`
}

// Options untuk Collect.
type Options struct {
	DiskPath        string
	ScopeFile       string        // file ogpve-packages.txt untuk daftar paket CVE; boleh kosong
	CPUSampleWindow time.Duration // 0 = 250ms
}

// Collect membaca seluruh info node. Kegagalan sub-bagian dicatat di Warnings, bukan fatal.
func Collect(opts Options) Info {
	if opts.DiskPath == "" {
		opts.DiskPath = "/"
	}
	if opts.CPUSampleWindow <= 0 {
		opts.CPUSampleWindow = 250 * time.Millisecond
	}
	var warnings []string
	warn := func(format string, args ...any) {
		warnings = append(warnings, fmt.Sprintf(format, args...))
	}

	hostname, _ := os.Hostname()
	info := Info{Hostname: hostname}

	if kv, err := parseOSRelease(readFile("/etc/os-release")); err == nil {
		info.OSName = kv["NAME"]
		info.OSID = kv["ID"]
		info.OSVersionID = kv["VERSION_ID"]
		info.OSVersion = kv["VERSION"]
	} else {
		warn("os-release: %v", err)
	}

	if uts, err := syscallUname(); err == nil {
		info.KernelRelease = uts.Release
		info.KernelVersion = uts.Version
		info.Architecture = uts.Machine
	} else {
		warn("uname: %v", err)
	}

	if seconds, err := parseUptime(readFile("/proc/uptime")); err == nil {
		info.UptimeSeconds = seconds
		info.BootTime = time.Now().Add(-time.Duration(seconds * float64(time.Second))).UTC().Format(time.RFC3339)
	} else {
		warn("uptime: %v", err)
	}

	info.CPU = collectCPU(opts.CPUSampleWindow, &warnings)
	if mem, err := parseMeminfo(readFile("/proc/meminfo")); err == nil {
		info.Memory = mem
	} else {
		warn("meminfo: %v", err)
	}
	if disk, err := collectDisk(opts.DiskPath); err == nil {
		info.Disk = disk
	} else {
		warn("disk %s: %v", opts.DiskPath, err)
	}

	info.KVM = collectKVM()
	dctx, dcancel := context.WithTimeout(context.Background(), 2*time.Second)
	info.DockerAvailable, info.DockerVersion, _ = dockdrv.NewClient("").Available(dctx)
	dcancel()
	info.Packages = collectPackages(opts.ScopeFile, &warnings)

	info.Warnings = warnings
	info.CollectedAt = time.Now().UTC().Format(time.RFC3339)
	return info
}

func readFile(path string) string {
	b, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return ""
	}
	return string(b)
}

// --- parser murni (diuji di nodeinfo_test.go) ---

func parseOSRelease(content string) (map[string]string, error) {
	out := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		out[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), "\"")
	}
	if len(out) == 0 {
		return out, fmt.Errorf("kosong")
	}
	return out, nil
}

func parseUptime(content string) (float64, error) {
	fields := strings.Fields(content)
	if len(fields) == 0 {
		return 0, fmt.Errorf("kosong")
	}
	return strconv.ParseFloat(fields[0], 64)
}

func parseMeminfo(content string) (MemoryInfo, error) {
	vals := map[string]uint64{}
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		key := strings.TrimSuffix(fields[0], ":")
		n, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		vals[key] = n * 1024 // kB -> byte
	}
	if vals["MemTotal"] == 0 {
		return MemoryInfo{}, fmt.Errorf("MemTotal tidak ada")
	}
	return MemoryInfo{
		TotalBytes:     vals["MemTotal"],
		AvailableBytes: vals["MemAvailable"],
		UsedBytes:      vals["MemTotal"] - vals["MemAvailable"],
		SwapTotalBytes: vals["SwapTotal"],
		SwapFreeBytes:  vals["SwapFree"],
	}, nil
}

// cpuTimes adalah verdana kolom /proc/stat: total dan idle (termasuk iowait).
type cpuTimes struct{ idle, total uint64 }

func parseProcStatCPU(content string) (cpuTimes, error) {
	for _, line := range strings.Split(content, "\n") {
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			return cpuTimes{}, fmt.Errorf("kolom cpu kurang")
		}
		var t cpuTimes
		for i, f := range fields[1:] {
			n, err := strconv.ParseUint(f, 10, 64)
			if err != nil {
				return cpuTimes{}, err
			}
			t.total += n
			if i == 3 || i == 4 { // idle, iowait
				t.idle += n
			}
		}
		return t, nil
	}
	return cpuTimes{}, fmt.Errorf("baris cpu tidak ditemukan")
}

func utilizationPercent(a, b cpuTimes) float64 {
	totalDiff := float64(b.total - a.total)
	idleDiff := float64(b.idle - a.idle)
	if totalDiff <= 0 {
		return 0
	}
	pct := 100 * (1 - idleDiff/totalDiff)
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}

func parseCPUModel(content string) string {
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(line, "model name") {
			if _, v, ok := strings.Cut(line, ":"); ok {
				return strings.TrimSpace(v)
			}
		}
	}
	return ""
}

func countLogicalCores(content string) int {
	n := 0
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(line, "processor") {
			n++
		}
	}
	if n > 0 {
		return n
	}
	return 0
}

func cpuVirtualizationFlag(content string) string {
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(line, "flags") {
			if strings.Contains(line, " vmx") {
				return "vmx"
			}
			if strings.Contains(line, " svm") {
				return "svm"
			}
			return ""
		}
	}
	return ""
}

// parseScopePackages membaca format scripts/cve/ogpve-packages.txt: "source | bin1,bin2".
func parseScopePackages(content string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, line := range strings.Split(content, "\n") {
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		src, bins, _ := strings.Cut(line, "|")
		add(src)
		for _, b := range strings.Split(bins, ",") {
			add(b)
		}
	}
	return out
}

func parseDpkgOutput(content string) []PackageVersion {
	var out []PackageVersion
	for _, line := range strings.Split(strings.TrimSpace(content), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			out = append(out, PackageVersion{Name: fields[0], Version: fields[1]})
		}
	}
	return out
}

// --- kolektor sistem ---

func syscallUname() (struct{ Release, Version, Machine string }, error) {
	var u syscall.Utsname
	if err := syscall.Uname(&u); err != nil {
		return struct {
			Release, Version, Machine string
		}{}, err
	}
	toStr := func(b [65]int8) string {
		var bs []byte
		for _, c := range b {
			if c == 0 {
				break
			}
			bs = append(bs, byte(c))
		}
		return string(bs)
	}
	return struct{ Release, Version, Machine string }{toStr(u.Release), toStr(u.Version), toStr(u.Machine)}, nil
}

func collectCPU(window time.Duration, warnings *[]string) CPUInfo {
	cpuinfo := readFile("/proc/cpuinfo")
	cores := countLogicalCores(cpuinfo)
	if cores == 0 {
		cores = 1
	}
	first, err1 := parseProcStatCPU(readFile("/proc/stat"))
	time.Sleep(window)
	second, err2 := parseProcStatCPU(readFile("/proc/stat"))
	util := 0.0
	if err1 == nil && err2 == nil {
		util = utilizationPercent(first, second)
	} else {
		*warnings = append(*warnings, "cpu utilization: sampel /proc/stat tidak terbaca")
	}
	return CPUInfo{Model: parseCPUModel(cpuinfo), LogicalCores: cores, UtilizationPercent: util}
}

func collectDisk(path string) (DiskInfo, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return DiskInfo{}, err
	}
	bsize := uint64(st.Bsize)
	total := st.Blocks * bsize
	free := st.Bfree * bsize
	used := total - free
	return DiskInfo{Path: path, TotalBytes: total, FreeBytes: free, UsedBytes: used}, nil
}

func collectKVM() KVMInfo {
	kvm := KVMInfo{Device: "/dev/kvm"}
	info, err := os.Stat(kvm.Device)
	kvm.DeviceExists = err == nil && info != nil
	kvm.CPUVirtualization = cpuVirtualizationFlag(readFile("/proc/cpuinfo"))

	accessible := false
	if kvm.DeviceExists {
		f, err := os.OpenFile(kvm.Device, os.O_RDWR, 0)
		if err == nil {
			accessible = true
			_ = f.Close()
		}
	}
	kvm.DeviceAccessible = accessible
	kvm.Available = kvm.DeviceExists && accessible && kvm.CPUVirtualization != ""

	switch {
	case kvm.Available:
		kvm.Detail = "KVM siap (" + kvm.CPUVirtualization + ")"
	case !kvm.DeviceExists:
		kvm.Detail = "/dev/kvm tidak ada; modul kvm belum dimuat atau virtualisasi nonaktif di firmware"
	case kvm.CPUVirtualization == "":
		kvm.Detail = "flag vmx/svm tidak ditemukan di CPU"
	default:
		kvm.Detail = "/dev/kvm ada tetapi tidak bisa dibuka RDWR oleh proses agent (grup kvm / izin)"
	}
	return kvm
}

// defaultPackageProbe dipakai bila file scope tidak ditemukan (instalasi biner mandiri).
var defaultPackageProbe = []string{
	"qemu-kvm", "qemu-utils", "ovmf", "seabios", "linux-image-generic",
	"openssl", "libssl3t64", "sudo", "systemd", "dbus", "openssh-server",
	"curl", "wget", "tar", "lvm2", "nfs-common", "open-iscsi",
}

func collectPackages(scopeFile string, warnings *[]string) []PackageVersion {
	names := defaultPackageProbe
	if scopeFile != "" {
		if b, err := os.ReadFile(filepath.Clean(scopeFile)); err == nil {
			if parsed := parseScopePackages(string(b)); len(parsed) > 0 {
				names = parsed
			}
		} else {
			*warnings = append(*warnings, fmt.Sprintf("scope file %s tidak terbaca, memakai daftar bawaan: %v", scopeFile, err))
		}
	}
	if _, err := exec.LookPath("dpkg-query"); err != nil {
		*warnings = append(*warnings, "dpkg-query tidak ditemukan; versi paket dilewati")
		return nil
	}
	args := append([]string{"-W", "-f=${Package}\t${Version}\n"}, names...)
	out, _ := exec.Command("dpkg-query", args...).Output() // exit!=0 bila sebagian tak terpasang; output tetap dipakai
	return parseDpkgOutput(string(out))
}
