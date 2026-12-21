package db

import (
	"context"
	"database/sql"
	"errors"
)

// VMSnapshot adalah satu snapshot internal qcow2 milik VM.
type VMSnapshot struct {
	ID          int64  `json:"id"`
	VMID        int64  `json:"vm_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	CreatedAt   string `json:"created_at"`
}

func scanSnapshot(row interface{ Scan(dest ...any) error }) (VMSnapshot, error) {
	var s VMSnapshot
	err := row.Scan(&s.ID, &s.VMID, &s.Name, &s.Description, &s.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return VMSnapshot{}, ErrNotFound
	}
	return s, err
}

const snapshotColumns = `id, vm_id, name, description, created_at`

// CreateSnapshot mendaftarkan snapshot baru untuk VM (berdasarkan VMID publik).
func (s *Store) CreateSnapshot(ctx context.Context, vmid int, name, description string) (VMSnapshot, error) {
	detail, err := s.GetVM(ctx, vmid)
	if err != nil {
		return VMSnapshot{}, err
	}
	res, err := s.DB.ExecContext(ctx,
		`INSERT INTO vm_snapshots(vm_id, name, description) VALUES (?, ?, ?)`,
		detail.VM.ID, name, description)
	if err != nil {
		return VMSnapshot{}, err
	}
	if _, err := res.LastInsertId(); err != nil {
		return VMSnapshot{}, err
	}
	return s.GetSnapshot(ctx, vmid, name)
}

// ListSnapshots memuat snapshot satu VM urut terbaru dulu.
func (s *Store) ListSnapshots(ctx context.Context, vmid int) ([]VMSnapshot, error) {
	detail, err := s.GetVM(ctx, vmid)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx,
		`SELECT `+snapshotColumns+` FROM vm_snapshots WHERE vm_id = ? ORDER BY created_at DESC, id DESC`, detail.VM.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VMSnapshot{}
	for rows.Next() {
		snap, err := scanSnapshot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, snap)
	}
	return out, rows.Err()
}

// GetSnapshot mengambil satu snapshot berdasarkan nama pada VM.
func (s *Store) GetSnapshot(ctx context.Context, vmid int, name string) (VMSnapshot, error) {
	detail, err := s.GetVM(ctx, vmid)
	if err != nil {
		return VMSnapshot{}, err
	}
	return scanSnapshot(s.DB.QueryRowContext(ctx,
		`SELECT `+snapshotColumns+` FROM vm_snapshots WHERE vm_id = ? AND name = ?`, detail.VM.ID, name))
}

// DeleteSnapshotRow menghapus baris snapshot (pemanggil menghapus snapshot internalnya).
func (s *Store) DeleteSnapshotRow(ctx context.Context, vmid int, name string) error {
	snap, err := s.GetSnapshot(ctx, vmid, name)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `DELETE FROM vm_snapshots WHERE id = ?`, snap.ID)
	return err
}

// SetVMTemplate menandai/melepas VM sebagai template.
func (s *Store) SetVMTemplate(ctx context.Context, vmid int, template bool) (VMDetail, error) {
	detail, err := s.GetVM(ctx, vmid)
	if err != nil {
		return VMDetail{}, err
	}
	if _, err := s.DB.ExecContext(ctx,
		`UPDATE vms SET template = ?, updated_at = datetime('now') WHERE vmid = ?`, boolToInt(template), vmid); err != nil {
		return VMDetail{}, err
	}
	_ = detail
	return s.GetVM(ctx, vmid)
}

// CloneVM membuat salinan definisi VM sumber dengan nama baru.
// targetStorageID>0 memaksa semua disk ke storage itu; 0 = storage asal per disk.
// Berkas disk disalin oleh pemanggil (agent) setelah baris ini tercipta.
func (s *Store) CloneVM(ctx context.Context, sourceVMID int, newName string, targetStorageID int64) (VMDetail, error) {
	src, err := s.GetVM(ctx, sourceVMID)
	if err != nil {
		return VMDetail{}, err
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return VMDetail{}, err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx, `
		INSERT INTO vms(vmid, name, node_id, cores, memory_mb, machine_type, bios, boot_order, user_id, firewall_enabled)
		VALUES ((SELECT COALESCE(MAX(vmid), 99) + 1 FROM vms), ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		newName, src.VM.NodeID, src.VM.Cores, src.VM.MemoryMB, src.VM.MachineType, src.VM.BIOS, src.VM.BootOrder, src.VM.UserID, boolToInt(src.VM.FirewallEnabled))
	if err != nil {
		return VMDetail{}, err
	}
	newID, err := res.LastInsertId()
	if err != nil {
		return VMDetail{}, err
	}
	for _, d := range src.Disks {
		storageID := d.StorageID
		if targetStorageID > 0 {
			storageID = targetStorageID
		}
		var srcFile any
		if d.SourceFileID != nil {
			srcFile = *d.SourceFileID
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO vm_disks(vm_id, storage_id, bus, position, size_gb, format, filename, cache, readonly, source_file_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			newID, storageID, d.Bus, d.Position, d.SizeGB, d.Format, d.Filename, d.Cache, boolToInt(d.Readonly), srcFile); err != nil {
			return VMDetail{}, err
		}
	}
	for _, n := range src.NICs {
		if err := insertNIC(ctx, tx, newID, NewNIC{Model: n.Model, Bridge: n.Bridge, VLANTag: n.VLANTag, MAC: n.MAC, HostFwd: n.HostFwd}); err != nil {
			return VMDetail{}, err
		}
	}
	if src.CloudInit != nil {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO vm_cloudinit(vm_id, user, password, sshkeys, ipconfig, nameserver, dns_domain, packages, autoinstall) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			newID, src.CloudInit.User, src.CloudInit.Password, src.CloudInit.SSHKeys, src.CloudInit.IPConfig, src.CloudInit.Nameserver, src.CloudInit.DNSDomain, src.CloudInit.Packages, boolToInt(src.CloudInit.Autoinstall)); err != nil {
			return VMDetail{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return VMDetail{}, err
	}
	vm, err := scanVM(s.DB.QueryRowContext(ctx, `SELECT `+vmColumns+` FROM vms WHERE id = ?`, newID))
	if err != nil {
		return VMDetail{}, err
	}
	return s.vmDetail(ctx, vm)
}
