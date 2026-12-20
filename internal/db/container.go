package db

import (
	"context"
	"database/sql"
	"errors"
)

// Container adalah definisi satu container (driver: internal/lxcdrv untuk
// runtime lxc, internal/dockdrv untuk runtime docker).
type Container struct {
	ID           int64  `json:"id"`
	CTID         int    `json:"ctid"`
	Name         string `json:"name"`
	NodeID       string `json:"node_id"`
	Status       string `json:"status"`
	Distro       string `json:"distro"`
	Release      string `json:"release"`
	Arch         string `json:"arch"`
	StorageID    *int64 `json:"storage_id,omitempty"`
	Cores        int    `json:"cores"`
	MemoryMB     int    `json:"memory_mb"`
	Bridge       string `json:"bridge"`
	Unprivileged bool   `json:"unprivileged"`
	// Runtime docker: kosong/diabaikan untuk runtime lxc.
	Runtime       string `json:"runtime"`
	RuntimeID     string `json:"runtime_id,omitempty"`
	DockerImage   string `json:"docker_image,omitempty"`
	DockerCommand string `json:"docker_command,omitempty"` // JSON array string
	DockerEnv     string `json:"docker_env,omitempty"`     // baris KEY=VALUE
	DockerPorts   string `json:"docker_ports,omitempty"`   // baris host:container[/proto]
	DockerRestart string `json:"docker_restart,omitempty"`
	DockerVolumes string `json:"docker_volumes,omitempty"` // baris host:container[:ro|rw]
	UserID        *int64 `json:"user_id,omitempty"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

// NewContainer adalah input pembuatan container (CTID dialokasikan DB mulai 200).
type NewContainer struct {
	Name          string `json:"name"`
	NodeID        string `json:"node_id,omitempty"` // hostname node tujuan; kosong = lokal/tanpa penargetan
	Distro        string `json:"distro,omitempty"`
	Release       string `json:"release,omitempty"`
	Arch          string `json:"arch,omitempty"`
	StorageID     *int64 `json:"storage_id,omitempty"`
	Cores         int    `json:"cores,omitempty"`
	MemoryMB      int    `json:"memory_mb,omitempty"`
	Bridge        string `json:"bridge,omitempty"`
	Unprivileged  *bool  `json:"unprivileged,omitempty"`
	Runtime       string `json:"runtime,omitempty"` // "", "lxc", atau "docker"
	DockerImage   string `json:"docker_image,omitempty"`
	DockerCommand string `json:"docker_command,omitempty"`
	DockerEnv     string `json:"docker_env,omitempty"`
	DockerPorts   string `json:"docker_ports,omitempty"`
	DockerRestart string `json:"docker_restart,omitempty"`
	DockerVolumes string `json:"docker_volumes,omitempty"`
	UserID        *int64 `json:"-"`
}

const containerColumns = `id, ctid, name, node_id, status, distro, release, arch, storage_id, cores, memory_mb, bridge, unprivileged, user_id, created_at, updated_at, runtime, runtime_id, docker_image, docker_command, docker_env, docker_ports, docker_restart, docker_volumes`

func scanContainer(row interface{ Scan(dest ...any) error }) (Container, error) {
	var c Container
	var unpriv int
	err := row.Scan(&c.ID, &c.CTID, &c.Name, &c.NodeID, &c.Status, &c.Distro, &c.Release, &c.Arch,
		&c.StorageID, &c.Cores, &c.MemoryMB, &c.Bridge, &unpriv, &c.UserID, &c.CreatedAt, &c.UpdatedAt,
		&c.Runtime, &c.RuntimeID, &c.DockerImage, &c.DockerCommand, &c.DockerEnv, &c.DockerPorts, &c.DockerRestart, &c.DockerVolumes)
	if errors.Is(err, sql.ErrNoRows) {
		return Container{}, ErrNotFound
	}
	c.Unprivileged = unpriv != 0
	return c, err
}

// CreateContainer membuat baris container dengan CTID baru (mulai 200).
func (s *Store) CreateContainer(ctx context.Context, in NewContainer) (Container, error) {
	distro := in.Distro
	if distro == "" {
		distro = "ubuntu"
	}
	arch := in.Arch
	if arch == "" {
		arch = "amd64"
	}
	cores := in.Cores
	if cores <= 0 {
		cores = 1
	}
	unpriv := 1
	if in.Unprivileged != nil && !*in.Unprivileged {
		unpriv = 0
	}
	runtime := in.Runtime
	if runtime == "" {
		runtime = "lxc"
	}
	restart := in.DockerRestart
	if restart == "" {
		restart = "no"
	}
	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO containers(ctid, name, node_id, distro, release, arch, storage_id, cores, memory_mb, bridge, unprivileged, user_id, runtime, docker_image, docker_command, docker_env, docker_ports, docker_restart, docker_volumes)
		VALUES ((SELECT COALESCE(MAX(ctid), 199) + 1 FROM containers), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.Name, in.NodeID, distro, in.Release, arch, in.StorageID, cores, in.MemoryMB, in.Bridge, unpriv, in.UserID,
		runtime, in.DockerImage, in.DockerCommand, in.DockerEnv, in.DockerPorts, restart, in.DockerVolumes)
	if err != nil {
		return Container{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Container{}, err
	}
	return scanContainer(s.DB.QueryRowContext(ctx, `SELECT `+containerColumns+` FROM containers WHERE id = ?`, id))
}

// ListContainers memuat semua container urut CTID.
func (s *Store) ListContainers(ctx context.Context) ([]Container, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+containerColumns+` FROM containers ORDER BY ctid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Container{}
	for rows.Next() {
		c, err := scanContainer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetContainer mengambil satu container berdasarkan CTID publik.
func (s *Store) GetContainer(ctx context.Context, ctid int) (Container, error) {
	return scanContainer(s.DB.QueryRowContext(ctx, `SELECT `+containerColumns+` FROM containers WHERE ctid = ?`, ctid))
}

// SetContainerNodeID mencatat node pemilik container (agent mencap container legacy saat start).
func (s *Store) SetContainerNodeID(ctx context.Context, ctid int, nodeID string) error {
	_, err := s.DB.ExecContext(ctx,
		`UPDATE containers SET node_id = ?, updated_at = datetime('now') WHERE ctid = ?`, nodeID, ctid)
	return err
}

// SetContainerStatus memperbarui status container.
func (s *Store) SetContainerStatus(ctx context.Context, ctid int, status string) error {
	res, err := s.DB.ExecContext(ctx,
		`UPDATE containers SET status = ?, updated_at = datetime('now') WHERE ctid = ?`, status, ctid)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetContainerRuntimeID mencatat ID runtime eksternal container (ID Docker).
func (s *Store) SetContainerRuntimeID(ctx context.Context, ctid int, runtimeID string) error {
	res, err := s.DB.ExecContext(ctx,
		`UPDATE containers SET runtime_id = ?, updated_at = datetime('now') WHERE ctid = ?`, runtimeID, ctid)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteContainer menghapus baris container (pemanggil membersihkan rootfs/LXC-nya).
func (s *Store) DeleteContainer(ctx context.Context, ctid int) (Container, error) {
	c, err := s.GetContainer(ctx, ctid)
	if err != nil {
		return Container{}, err
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM containers WHERE ctid = ?`, ctid); err != nil {
		return Container{}, err
	}
	return c, nil
}
