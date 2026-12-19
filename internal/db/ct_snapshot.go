package db

import (
	"context"
	"database/sql"
	"errors"
)

// CTSnapshot adalah satu snapshot LXC milik container.
// Name adalah nama publik pilihan user; LXCName adalah nama snap dari
// lxc-snapshot (snap0, snap1, ...) di bawah <container>/snaps/.
type CTSnapshot struct {
	ID          int64  `json:"id"`
	CTID        int    `json:"ctid"`
	Name        string `json:"name"`
	LXCName     string `json:"lxc_name"`
	Description string `json:"description"`
	CreatedAt   string `json:"created_at"`
}

func scanCTSnapshot(row interface{ Scan(dest ...any) error }) (CTSnapshot, error) {
	var s CTSnapshot
	err := row.Scan(&s.ID, &s.CTID, &s.Name, &s.LXCName, &s.Description, &s.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return CTSnapshot{}, ErrNotFound
	}
	return s, err
}

const ctSnapshotColumns = `s.id, c.ctid, s.name, s.lxc_name, s.description, s.created_at`

const ctSnapshotJoin = `ct_snapshots s JOIN containers c ON c.id = s.ct_id`

// CreateCTSnapshot mendaftarkan snapshot baru untuk container (berdasarkan CTID publik).
func (s *Store) CreateCTSnapshot(ctx context.Context, ctid int, name, lxcName, description string) (CTSnapshot, error) {
	ct, err := s.GetContainer(ctx, ctid)
	if err != nil {
		return CTSnapshot{}, err
	}
	res, err := s.DB.ExecContext(ctx,
		`INSERT INTO ct_snapshots(ct_id, name, lxc_name, description) VALUES (?, ?, ?, ?)`,
		ct.ID, name, lxcName, description)
	if err != nil {
		return CTSnapshot{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return CTSnapshot{}, err
	}
	return scanCTSnapshot(s.DB.QueryRowContext(ctx,
		`SELECT `+ctSnapshotColumns+` FROM `+ctSnapshotJoin+` WHERE s.id = ?`, id))
}

// ListCTSnapshots memuat snapshot satu container urut terbaru dulu.
func (s *Store) ListCTSnapshots(ctx context.Context, ctid int) ([]CTSnapshot, error) {
	ct, err := s.GetContainer(ctx, ctid)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx,
		`SELECT `+ctSnapshotColumns+` FROM `+ctSnapshotJoin+` WHERE s.ct_id = ? ORDER BY s.created_at DESC, s.id DESC`, ct.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CTSnapshot{}
	for rows.Next() {
		snap, err := scanCTSnapshot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, snap)
	}
	return out, rows.Err()
}

// GetCTSnapshot mengambil satu snapshot berdasarkan nama publik pada container.
func (s *Store) GetCTSnapshot(ctx context.Context, ctid int, name string) (CTSnapshot, error) {
	ct, err := s.GetContainer(ctx, ctid)
	if err != nil {
		return CTSnapshot{}, err
	}
	return scanCTSnapshot(s.DB.QueryRowContext(ctx,
		`SELECT `+ctSnapshotColumns+` FROM `+ctSnapshotJoin+` WHERE s.ct_id = ? AND s.name = ?`, ct.ID, name))
}

// DeleteCTSnapshotRow menghapus baris snapshot (pemanggil menghapus snap LXC-nya).
func (s *Store) DeleteCTSnapshotRow(ctx context.Context, ctid int, name string) error {
	snap, err := s.GetCTSnapshot(ctx, ctid, name)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `DELETE FROM ct_snapshots WHERE id = ?`, snap.ID)
	return err
}

// CloneContainer membuat salinan definisi container sumber dengan nama baru.
// targetStorageID>0 memaksa rootfs ke storage itu; 0 = storage asal.
// Berkas rootfs disalin oleh pemanggil (agent via lxc-copy) setelah baris ini tercipta.
func (s *Store) CloneContainer(ctx context.Context, sourceCTID int, newName string, targetStorageID int64, userID *int64) (Container, error) {
	src, err := s.GetContainer(ctx, sourceCTID)
	if err != nil {
		return Container{}, err
	}
	storageID := src.StorageID
	if targetStorageID > 0 {
		storageID = &targetStorageID
	}
	owner := src.UserID
	if userID != nil {
		owner = userID
	}
	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO containers(ctid, name, node_id, distro, release, arch, storage_id, cores, memory_mb, bridge, unprivileged, user_id, runtime, runtime_id, docker_image, docker_command, docker_env, docker_ports, docker_restart)
		VALUES ((SELECT COALESCE(MAX(ctid), 199) + 1 FROM containers), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		newName, src.NodeID, src.Distro, src.Release, src.Arch, storageID, src.Cores, src.MemoryMB, src.Bridge, boolToInt(src.Unprivileged), owner,
		src.Runtime, "", src.DockerImage, src.DockerCommand, src.DockerEnv, src.DockerPorts, src.DockerRestart)
	if err != nil {
		return Container{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Container{}, err
	}
	return scanContainer(s.DB.QueryRowContext(ctx, `SELECT `+containerColumns+` FROM containers WHERE id = ?`, id))
}
