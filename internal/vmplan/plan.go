// Package vmplan merakit db.VMDetail + data storage menjadi qemu.Config.
// Satu sumber perakitan untuk pratinjau API (M4) dan runtime agent (M5).
package vmplan

import (
	"fmt"
	"path/filepath"
	"strconv"

	"ogpve/internal/db"
	"ogpve/internal/qemu"
)

// Options melengkapi hal yang hanya diketahui runtime/preview.
type Options struct {
	NetMode      string         // "bridge" (default) | "tap" | "user" | "none"
	TapNames     map[int]string // nama tap deterministik per indeks NIC (mode tap)
	RunDir       string
	VNCPort      int // port TCP VNC; 0 = none
	Daemonize    bool
	OVMFCode     string
	UEFIVarsPath string
	CloudInitISO string
}

// DiskPath adalah path absolut berkas satu disk pada storage-nya.
func DiskPath(storagePath string, vmid int, filename string) string {
	return filepath.Join(storagePath, "images", strconv.Itoa(vmid), filepath.Base(filename))
}

// DiskPathForDisk adalah path runtime satu disk: CD-ROM (ide readonly) berada
// di folder iso/ storage pemiliknya (berkas dipakai bersama, tidak disalin);
// disk data biasa di images/<vmid>/.
func DiskPathForDisk(storagePath string, vmid int, d db.VMDisk) string {
	if d.Readonly && d.Bus == "ide" {
		return filepath.Join(storagePath, "iso", filepath.Base(d.Filename))
	}
	return DiskPath(storagePath, vmid, d.Filename)
}

// Build mengubah detail VM menjadi qemu.Config. storages memetakan storage_id -> Storage.
func Build(detail db.VMDetail, storages map[int64]db.Storage, opts Options) (qemu.Config, error) {
	cfg := qemu.Config{
		VMID: detail.VM.VMID, Name: detail.VM.Name, Arch: "x86_64",
		Cores: detail.VM.Cores, MemoryMB: detail.VM.MemoryMB,
		MachineType: detail.VM.MachineType, BIOS: detail.VM.BIOS, BootOrder: detail.VM.BootOrder,
		NetMode: opts.NetMode, RunDir: opts.RunDir, VNCPort: opts.VNCPort, Daemonize: opts.Daemonize,
		OVMFCodePath: opts.OVMFCode, UEFIVarsPath: opts.UEFIVarsPath, CloudInitISO: opts.CloudInitISO,
		GuestAgent: true,
	}
	for _, d := range detail.Disks {
		st, ok := storages[d.StorageID]
		if !ok {
			return qemu.Config{}, fmt.Errorf("storage untuk disk %d tidak ditemukan", d.ID)
		}
		cfg.Disks = append(cfg.Disks, qemu.Disk{
			Bus: d.Bus, Position: d.Position, Path: DiskPathForDisk(st.Path, detail.VM.VMID, d),
			Format: d.Format, Cache: d.Cache, Readonly: d.Readonly,
		})
	}
	for i, n := range detail.NICs {
		cfg.NICs = append(cfg.NICs, qemu.NIC{
			Model: n.Model, Bridge: n.Bridge, VLANTag: n.VLANTag, MAC: n.MAC,
			IfName: opts.TapNames[i], HostFwd: n.HostFwd,
		})
	}
	return cfg, nil
}
