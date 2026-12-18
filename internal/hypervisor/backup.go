package hypervisor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"ogpve/internal/db"
	"ogpve/internal/task"
	"ogpve/internal/vmimg"
)

// Format arsip backup v1: satu direktori berisi metadata.json + disk-*.qcow2.
// Disk sumber selalu dikonversi ke qcow2 di arsip (format asli dicatat di
// metadata dan dipakai kembali saat restore).

type backupDiskMeta struct {
	Bus      string `json:"bus"`
	Position int    `json:"position"`
	SizeGB   int    `json:"size_gb"`
	Format   string `json:"format"`             // format tujuan restore (asli VM sumber)
	File     string `json:"file"`               // nama berkas di dalam arsip (selalu .qcow2); kosong khusus CD-ROM
	ISOName  string `json:"iso_name,omitempty"` // nama berkas ISO untuk CD-ROM (dirujuk, tidak diarsipkan)
	Readonly bool   `json:"readonly,omitempty"`
}

type backupMetadata struct {
	FormatVersion int              `json:"format_version"`
	BackupID      string           `json:"backup_id"`
	CreatedAt     string           `json:"created_at"`
	VMName        string           `json:"vm_name"`
	Cores         int              `json:"cores"`
	MemoryMB      int              `json:"memory_mb"`
	MachineType   string           `json:"machine_type"`
	BIOS          string           `json:"bios"`
	BootOrder     string           `json:"boot_order"`
	Disks         []backupDiskMeta `json:"disks"`
	NICs          []db.NewNIC      `json:"nics,omitempty"`
	CloudInit     *db.VMCloudInit  `json:"cloudinit,omitempty"`
}

func backupDir(storagePath string, vmid int, backupID string) string {
	return filepath.Join(storagePath, "backups", strconv.Itoa(vmid), backupID)
}

func newBackupID(vmid int) string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return fmt.Sprintf("vzdump-%d-%s-%s", vmid, time.Now().Format("20060102150405"), hex.EncodeToString(b))
}

type backupParams struct {
	VMID            int    `json:"vmid"`
	StorageID       int64  `json:"storage_id"`
	BackupID        string `json:"backup_id,omitempty"`
	Name            string `json:"name,omitempty"`
	TargetStorageID int64  `json:"target_storage_id,omitempty"`
	ScheduleID      int64  `json:"schedule_id,omitempty"`
	Keep            int    `json:"keep,omitempty"` // retensi per jadwal; 0 = pertahankan semua
}

func (m *Manager) handleBackup(tc *task.Context) error {
	ctx := tc.Ctx()
	var p backupParams
	if err := json.Unmarshal([]byte(tc.Task().ParamsJSON), &p); err != nil || p.VMID <= 0 || p.StorageID <= 0 {
		return fmt.Errorf("params backup tidak valid")
	}
	detail, err := m.Store.GetVM(ctx, p.VMID)
	if err != nil {
		return fmt.Errorf("VM %d tidak ditemukan: %w", p.VMID, err)
	}
	if err := m.requireStopped(ctx, detail, "backup"); err != nil {
		return err
	}
	storage, err := m.Store.GetStorage(ctx, p.StorageID)
	if err != nil {
		return fmt.Errorf("storage backup tidak ditemukan: %w", err)
	}
	srcPaths, _, err := m.diskPaths(ctx, detail)
	if err != nil {
		return err
	}

	backupID := newBackupID(p.VMID)
	dir := backupDir(storage.Path, p.VMID, backupID)
	var scheduleID *int64
	if p.ScheduleID > 0 {
		scheduleID = &p.ScheduleID
	}
	if _, err := m.Store.CreateBackupRow(ctx, db.Backup{
		ID: backupID, VMID: p.VMID, VMName: detail.VM.Name, StorageID: p.StorageID, ScheduleID: scheduleID,
	}); err != nil {
		return fmt.Errorf("daftar backup: %w", err)
	}
	fail := func(err error) error {
		_ = os.RemoveAll(dir)
		_ = m.Store.FinishBackup(context.Background(), backupID, "error", err.Error(), 0)
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fail(err)
	}
	tc.Log("backup VM %d (%s) -> %s id=%s", p.VMID, detail.VM.Name, dir, backupID)
	tc.Progress(5)

	meta := backupMetadata{
		FormatVersion: 1, BackupID: backupID, CreatedAt: time.Now().UTC().Format(time.RFC3339),
		VMName: detail.VM.Name, Cores: detail.VM.Cores, MemoryMB: detail.VM.MemoryMB,
		MachineType: detail.VM.MachineType, BIOS: detail.VM.BIOS, BootOrder: detail.VM.BootOrder,
		CloudInit: detail.CloudInit,
	}
	var totalSize int64
	for i, d := range detail.Disks {
		if d.Readonly && d.Bus == "ide" {
			// CD-ROM adalah referensi ISO bersama di storage, bukan data VM.
			meta.Disks = append(meta.Disks, backupDiskMeta{
				Bus: d.Bus, Position: d.Position, SizeGB: 1, Format: "raw", ISOName: d.Filename, Readonly: true,
			})
			tc.Log("CD-ROM %s tidak diarsipkan (referensi ISO di storage)", d.Filename)
			tc.Progress(10 + (i+1)*80/max(len(detail.Disks), 1))
			continue
		}
		archivedName := fmt.Sprintf("disk-%s%d.qcow2", d.Bus, d.Position)
		destPath := filepath.Join(dir, archivedName)
		if err := vmimg.Convert(srcPaths[d.ID], destPath, d.Format, "qcow2"); err != nil {
			return fail(fmt.Errorf("arsip disk %s gagal: %w", d.Filename, err))
		}
		if info, err := os.Stat(destPath); err == nil {
			totalSize += info.Size()
		}
		meta.Disks = append(meta.Disks, backupDiskMeta{
			Bus: d.Bus, Position: d.Position, SizeGB: d.SizeGB, Format: d.Format, File: archivedName,
		})
		tc.Log("disk %s diarsipkan sebagai %s", d.Filename, archivedName)
		tc.Progress(10 + (i+1)*80/max(len(detail.Disks), 1))
	}
	for _, n := range detail.NICs {
		meta.NICs = append(meta.NICs, db.NewNIC{Model: n.Model, Bridge: n.Bridge, VLANTag: n.VLANTag, MAC: n.MAC})
	}
	metaBytes, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return fail(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "metadata.json"), metaBytes, 0o644); err != nil {
		return fail(err)
	}
	if err := m.Store.FinishBackup(ctx, backupID, "success", "", totalSize); err != nil {
		return err
	}
	tc.Log("backup selesai id=%s ukuran total %d byte", backupID, totalSize)
	m.pruneScheduleBackups(tc, detail.VM.VMID, p)
	tc.Progress(100)
	return nil
}

// pruneScheduleBackups menghapus arsip sukses tertua milik jadwal ini yang
// melebihi keep. Kegagalan prune hanya dicatat (backup utamanya sudah sukses).
func (m *Manager) pruneScheduleBackups(tc *task.Context, vmid int, p backupParams) {
	if p.ScheduleID <= 0 || p.Keep <= 0 {
		return
	}
	ctx := tc.Ctx()
	all, err := m.Store.ListBackupsByVM(ctx, vmid)
	if err != nil {
		tc.LogLevel("warn", "retensi: gagal membaca daftar backup: %v", err)
		return
	}
	kept := 0
	for _, b := range all { // terbaru dulu
		if b.ScheduleID == nil || *b.ScheduleID != p.ScheduleID || b.Status != "success" {
			continue
		}
		kept++
		if kept <= p.Keep {
			continue
		}
		st, err := m.Store.GetStorage(ctx, b.StorageID)
		if err != nil {
			tc.LogLevel("warn", "retensi: storage arsip %s hilang, baris tetap dihapus tanpa berkas", b.ID)
		} else {
			dir := backupDir(st.Path, b.VMID, b.ID)
			if err := os.RemoveAll(dir); err != nil {
				tc.LogLevel("warn", "retensi: hapus direktori %s gagal: %v", dir, err)
				continue
			}
		}
		if err := m.Store.DeleteBackupRow(ctx, b.ID); err != nil {
			tc.LogLevel("warn", "retensi: hapus baris %s gagal: %v", b.ID, err)
			continue
		}
		tc.Log("retensi: arsip lama %s dihapus (keep=%d)", b.ID, p.Keep)
	}
}

func (m *Manager) handleRestore(tc *task.Context) error {
	ctx := tc.Ctx()
	var p backupParams
	if err := json.Unmarshal([]byte(tc.Task().ParamsJSON), &p); err != nil || p.BackupID == "" || p.Name == "" {
		return fmt.Errorf("params restore tidak valid")
	}
	backup, err := m.Store.GetBackup(ctx, p.BackupID)
	if err != nil {
		return fmt.Errorf("backup tidak ditemukan: %w", err)
	}
	if backup.Status != "success" {
		return fmt.Errorf("backup %s berstatus %s dan tidak bisa di-restore", p.BackupID, backup.Status)
	}
	srcStorage, err := m.Store.GetStorage(ctx, backup.StorageID)
	if err != nil {
		return fmt.Errorf("storage asal backup hilang: %w", err)
	}
	targetStorageID := p.TargetStorageID
	if targetStorageID <= 0 {
		targetStorageID = backup.StorageID
	}
	targetStorage, err := m.Store.GetStorage(ctx, targetStorageID)
	if err != nil {
		return fmt.Errorf("storage tujuan tidak ditemukan: %w", err)
	}
	metaBytes, err := os.ReadFile(filepath.Join(backupDir(srcStorage.Path, backup.VMID, backup.ID), "metadata.json"))
	if err != nil {
		return fmt.Errorf("metadata backup tidak terbaca: %w", err)
	}
	var meta backupMetadata
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		return fmt.Errorf("metadata backup rusak: %w", err)
	}
	if meta.FormatVersion != 1 {
		return fmt.Errorf("format backup tidak didukung: v%d", meta.FormatVersion)
	}
	if existing, _ := m.Store.ListVMs(ctx); existing != nil {
		for _, v := range existing {
			if v.Name == p.Name {
				return fmt.Errorf("nama VM %q sudah dipakai", p.Name)
			}
		}
	}

	newVM := db.NewVM{
		Name: p.Name, Cores: meta.Cores, MemoryMB: meta.MemoryMB,
		MachineType: meta.MachineType, BIOS: meta.BIOS, BootOrder: meta.BootOrder,
		NICs: meta.NICs, CloudInit: meta.CloudInit,
	}
	for _, d := range meta.Disks {
		nd := db.NewDisk{StorageID: targetStorageID, Bus: d.Bus, SizeGB: d.SizeGB, Format: d.Format}
		if d.ISOName != "" {
			nd.Readonly = true
			nd.Format = "raw"
			nd.SizeGB = 1
			nd.Filename = d.ISOName
		}
		newVM.Disks = append(newVM.Disks, nd)
	}
	detail, err := m.Store.CreateVM(ctx, newVM)
	if err != nil {
		return fmt.Errorf("buat definisi VM restore: %w", err)
	}
	tc.Log("restore backup %s -> VMID %d (%s)", p.BackupID, detail.VM.VMID, p.Name)

	dstPaths, _, err := m.diskPaths(ctx, detail)
	if err != nil {
		_ = deleteVMQuiet(m.Store, detail.VM.VMID)
		return err
	}
	made := []string{}
	for i, dst := range detail.Disks {
		srcMeta := meta.Disks[i]
		if srcMeta.ISOName != "" {
			tc.LogLevel("warn", "CD-ROM %s dirujuk ulang; pastikan berkas ISO ada di folder iso/ storage tujuan", srcMeta.ISOName)
			tc.Progress(10 + (i+1)*85/max(len(detail.Disks), 1))
			continue
		}
		srcPath := filepath.Join(backupDir(srcStorage.Path, backup.VMID, backup.ID), srcMeta.File)
		if err := vmimg.Convert(srcPath, dstPaths[dst.ID], "qcow2", dst.Format); err != nil {
			for _, madePath := range made {
				_ = vmimg.Delete(madePath)
			}
			_ = deleteVMQuiet(m.Store, detail.VM.VMID)
			return fmt.Errorf("restore disk %s gagal (restore dibatalkan): %w", dst.Filename, err)
		}
		made = append(made, dstPaths[dst.ID])
		tc.Log("disk %s direstore -> %s", srcMeta.File, dst.Filename)
		tc.Progress(10 + (i+1)*85/max(len(detail.Disks), 1))
	}
	_ = targetStorage
	tc.Log("restore selesai: VMID %d", detail.VM.VMID)
	tc.Progress(100)
	return nil
}
