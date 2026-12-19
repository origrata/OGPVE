package hypervisor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"time"

	"ogpve/internal/db"
	"ogpve/internal/task"
)

type diskResizeParams struct {
	VMID   int   `json:"vmid"`
	DiskID int64 `json:"disk_id"`
	SizeGB int   `json:"size_gb"`
}

type qmpExecFunc func(command string, args map[string]any) (json.RawMessage, error)

// applyOnlineResize menumbuhkan disk yang sedang dipakai lewat QMP
// block_resize, lalu memperbarui DB. Bila update DB gagal sesudah QMP
// sukses, ukuran dikembalikan; bila rollback ikut gagal, DB diselaraskan
// ke ukuran aktual (target) dan error tetap dikembalikan agar terlihat.
func applyOnlineResize(ctx context.Context, exec qmpExecFunc, device string, targetBytes int64, oldGB int, dbUpdate func(expectedOldGB, newGB int) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	newGB := int(targetBytes >> 30)
	if _, err := exec("block_resize", map[string]any{"device": device, "size": targetBytes}); err != nil {
		return fmt.Errorf("block_resize gagal: %w", err)
	}
	if err := dbUpdate(oldGB, newGB); err != nil {
		if _, rbErr := exec("block_resize", map[string]any{"device": device, "size": int64(oldGB) << 30}); rbErr != nil {
			if aErr := dbUpdate(oldGB, newGB); aErr == nil {
				return fmt.Errorf("update DB gagal (%v) dan rollback gagal (%v); DB diselaraskan ke ukuran aktual %dG", err, rbErr, newGB)
			} else {
				return fmt.Errorf("update DB gagal (%v), rollback gagal (%v), penyelarasan DB juga gagal: %w", err, rbErr, aErr)
			}
		}
		return fmt.Errorf("update DB gagal setelah resize QMP (ukuran dikembalikan): %w", err)
	}
	return nil
}

type qblockEntry struct {
	Device   string `json:"device"`
	Inserted *struct {
		File  string `json:"file"`
		Image *struct {
			Filename    string `json:"filename"`
			VirtualSize int64  `json:"virtual-size"`
		} `json:"image"`
	} `json:"inserted"`
}

// handleDiskResize mengeksekusi task vm.disk.resize: menumbuhkan disk VM
// yang sedang berjalan lewat QMP block_resize dan memperbarui DB.
func (m *Manager) handleDiskResize(tc *task.Context) error {
	ctx := tc.Ctx()
	var p diskResizeParams
	if err := json.Unmarshal([]byte(tc.Task().ParamsJSON), &p); err != nil || p.VMID <= 0 || p.DiskID <= 0 || p.SizeGB <= 0 || p.SizeGB > 4096 {
		return fmt.Errorf("params resize tidak valid")
	}
	detail, err := m.Store.GetVM(ctx, p.VMID)
	if err != nil {
		return fmt.Errorf("VM %d tidak ditemukan: %w", p.VMID, err)
	}
	var disk *db.VMDisk
	for i := range detail.Disks {
		if detail.Disks[i].ID == p.DiskID {
			disk = &detail.Disks[i]
		}
	}
	if disk == nil {
		return fmt.Errorf("disk %d tidak ada pada VM %d", p.DiskID, p.VMID)
	}
	if disk.Readonly {
		return errors.New("disk readonly tidak bisa diubah ukurannya")
	}
	if detail.VM.Status != "running" && detail.VM.Status != "paused" {
		return fmt.Errorf("VM %d tidak sedang berjalan (status %s)", p.VMID, detail.VM.Status)
	}
	st, err := m.Store.GetStorage(ctx, disk.StorageID)
	if err != nil {
		return fmt.Errorf("storage disk tidak ditemukan: %w", err)
	}
	absPath := filepath.Join(st.Path, "images", strconv.Itoa(p.VMID), disk.Filename)

	client, err := DialQMP(m.SocketPath(p.VMID))
	if err != nil {
		return fmt.Errorf("tidak terhubung ke QMP VM %d: %w", p.VMID, err)
	}
	defer client.Close()
	// Operasi QMP di handler ini cepat dan merupakan titik commit: sengaja
	// memakai context tanpa cancel agar pembatalan task di tengah resize
	// tidak meninggalkan berkas ter-resize dengan DB lama (drift).
	execFn := func(command string, args map[string]any) (json.RawMessage, error) {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		return client.Execute(cctx, command, args)
	}

	tc.Progress(10)
	raw, err := execFn("query-block", nil)
	if err != nil {
		return fmt.Errorf("query-block gagal: %w", err)
	}
	var blocks []qblockEntry
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return fmt.Errorf("parse query-block gagal: %w", err)
	}
	var device string
	var actualBytes int64
	for _, b := range blocks {
		if b.Inserted == nil {
			continue
		}
		fn := ""
		var vs int64
		if b.Inserted.Image != nil {
			fn = b.Inserted.Image.Filename
			vs = b.Inserted.Image.VirtualSize
		}
		if fn == "" {
			fn = b.Inserted.File
		}
		if fn != "" && filepath.Clean(fn) == filepath.Clean(absPath) {
			device = b.Device
			actualBytes = vs
			break
		}
	}
	if device == "" {
		return fmt.Errorf("disk %s tidak terpasang di QEMU VM %d", disk.Filename, p.VMID)
	}

	currentGB := disk.SizeGB
	if actualBytes > 0 {
		actualGB := int((actualBytes + (1<<30 - 1)) >> 30)
		if actualGB != currentGB {
			if _, err := m.Store.UpdateDiskSize(ctx, p.VMID, p.DiskID, currentGB, actualGB); err == nil {
				tc.Log("ukuran disk diselaraskan ke aktual %dG (DB sebelumnya %dG)", actualGB, currentGB)
				currentGB = actualGB
			} else {
				// Tanpa penyelarasan, cek shrink berikutnya memakai nilai basi
				// dan dapat men-shrink disk yang sedang dipakai. Batalkan.
				return fmt.Errorf("penyelarasan ukuran disk ke aktual %dG gagal: %w", actualGB, err)
			}
		}
	}
	if p.SizeGB < currentGB {
		return fmt.Errorf("ukuran baru harus lebih besar dari ukuran saat ini (%d GB)", currentGB)
	}
	if p.SizeGB == currentGB {
		tc.Progress(100)
		return nil
	}

	tc.Log("resize online disk %s (device %s) ke %dG", disk.Filename, device, p.SizeGB)
	err = applyOnlineResize(ctx, execFn, device, int64(p.SizeGB)<<30, currentGB,
		func(expectedOldGB, newGB int) error {
			// Titik commit sesudah QMP sukses: jangan mati oleh cancel task.
			_, e := m.Store.UpdateDiskSize(context.WithoutCancel(ctx), p.VMID, p.DiskID, expectedOldGB, newGB)
			return e
		})
	if err != nil {
		return err
	}
	// Verifikasi pasca-resize: ukuran aktual QEMU harus sama dengan target;
	// bila meleset, selaraskan DB ke aktual dan laporkan sebagai error.
	if raw2, qerr := execFn("query-block", nil); qerr == nil {
		var blocks2 []qblockEntry
		if json.Unmarshal(raw2, &blocks2) == nil {
			for _, b := range blocks2 {
				if b.Device == device && b.Inserted != nil && b.Inserted.Image != nil {
					gotGB := int((b.Inserted.Image.VirtualSize + (1<<30 - 1)) >> 30)
					if gotGB != p.SizeGB {
						if _, herr := m.Store.UpdateDiskSize(context.WithoutCancel(ctx), p.VMID, p.DiskID, p.SizeGB, gotGB); herr != nil {
							tc.Log("penyelarasan pasca-resize gagal: %v", herr)
						}
						return fmt.Errorf("ukuran aktual QEMU %dG tidak sama dengan target %dG; DB diselaraskan ke aktual", gotGB, p.SizeGB)
					}
				}
			}
		}
	} else {
		tc.Log("verifikasi query-block pasca-resize gagal (diabaikan): %v", qerr)
	}
	tc.Progress(100)
	tc.Log("resize online selesai: disk %s sekarang %dG", disk.Filename, p.SizeGB)
	return nil
}
