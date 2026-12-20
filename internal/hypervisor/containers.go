package hypervisor

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"strconv"

	"ogpve/internal/db"
	"ogpve/internal/dockdrv"
	"ogpve/internal/lxcdrv"
	"ogpve/internal/task"
)

// ContainerManager menjalankan lifecycle LXC container sebagai task agent.
type ContainerManager struct {
	Store  *db.Store
	Logger *slog.Logger
	Driver *lxcdrv.Driver
	// Docker adalah klien Docker Engine API; nil = buat dari socket default.
	Docker *dockdrv.Client
}

func (cm *ContainerManager) logger() *slog.Logger {
	if cm.Logger != nil {
		return cm.Logger
	}
	return slog.Default()
}

// Handlers memetakan tipe task container ke fungsi manager.
func (cm *ContainerManager) Handlers() map[string]task.Handler {
	return map[string]task.Handler{
		"ct.create":   cm.handleCreate,
		"ct.start":    cm.handleStart,
		"ct.stop":     func(tc *task.Context) error { return cm.lifecycle(tc, "stop") },
		"ct.shutdown": func(tc *task.Context) error { return cm.lifecycle(tc, "stop") },
		"ct.freeze":   func(tc *task.Context) error { return cm.lifecycle(tc, "freeze") },
		"ct.unfreeze": func(tc *task.Context) error { return cm.lifecycle(tc, "unfreeze") },
		"ct.destroy":  cm.handleDestroy,

		"ct.snapshot.create":   cm.handleSnapshotCreate,
		"ct.snapshot.rollback": cm.handleSnapshotRollback,
		"ct.snapshot.delete":   cm.handleSnapshotDelete,
		"ct.clone":             cm.handleClone,
	}
}

type ctCreateParams struct {
	Name          string `json:"name"`
	Distro        string `json:"distro,omitempty"`
	Release       string `json:"release,omitempty"`
	Arch          string `json:"arch,omitempty"`
	StorageID     *int64 `json:"storage_id,omitempty"`
	Cores         int    `json:"cores,omitempty"`
	MemoryMB      int    `json:"memory_mb,omitempty"`
	Bridge        string `json:"bridge,omitempty"`
	Unprivileged  *bool  `json:"unprivileged,omitempty"`
	NodeID        string `json:"node_id,omitempty"` // hostname node tujuan; kosong = lokal
	Runtime       string `json:"runtime,omitempty"`
	DockerImage   string `json:"docker_image,omitempty"`
	DockerCommand string `json:"docker_command,omitempty"`
	DockerEnv     string `json:"docker_env,omitempty"`
	DockerPorts   string `json:"docker_ports,omitempty"`
	DockerRestart string `json:"docker_restart,omitempty"`
	DockerVolumes string `json:"docker_volumes,omitempty"`
}

type ctParams struct {
	CTID int `json:"ctid"`
}

func (cm *ContainerManager) rootfsPath(ctx context.Context, c db.Container) string {
	if c.StorageID == nil {
		return ""
	}
	st, err := cm.Store.GetStorage(ctx, *c.StorageID)
	if err != nil {
		return ""
	}
	return filepath.Join(st.Path, "containers", strconv.Itoa(c.CTID), "rootfs")
}

func (cm *ContainerManager) handleCreate(tc *task.Context) error {
	ctx := tc.Ctx()
	var p ctCreateParams
	if err := json.Unmarshal([]byte(tc.Task().ParamsJSON), &p); err != nil || p.Name == "" {
		return fmt.Errorf("params ct.create tidak valid")
	}
	var userID *int64
	if tc.Task().UserID != nil {
		userID = tc.Task().UserID
	}
	c, err := cm.Store.CreateContainer(ctx, db.NewContainer{
		Name: p.Name, Distro: p.Distro, Release: p.Release, Arch: p.Arch,
		StorageID: p.StorageID, Cores: p.Cores, MemoryMB: p.MemoryMB,
		Bridge: p.Bridge, Unprivileged: p.Unprivileged, UserID: userID, NodeID: p.NodeID,
		Runtime: p.Runtime, DockerImage: p.DockerImage, DockerCommand: p.DockerCommand,
		DockerEnv: p.DockerEnv, DockerPorts: p.DockerPorts, DockerRestart: p.DockerRestart,
		DockerVolumes: p.DockerVolumes,
	})
	if err != nil {
		return fmt.Errorf("buat definisi container: %w", err)
	}
	_ = cm.Store.SetContainerStatus(ctx, c.CTID, "creating")
	if c.Runtime == "docker" {
		return cm.dockerCreate(tc, c)
	}
	fail := func(err error) error {
		// container LXC mungkin sempat tercipta sebelum kegagalan (mis. pasca-create):
		// hancurkan sisanya agar tidak ada container yatim di luar DB.
		_ = cm.Driver.Destroy(ctx, lxcdrv.NameFor(c.CTID), cm.rootfsPath(ctx, c))
		_, _ = cm.Store.DeleteContainer(ctx, c.CTID)
		return err
	}
	rootfsPath := cm.rootfsPath(ctx, c)
	tc.Log("create container %s (ctid %d, distro %s/%s unprivileged=%v)", c.Name, c.CTID, c.Distro, c.Release, c.Unprivileged)
	if c.Unprivileged && !cm.Driver.IsRootMode() {
		tc.LogLevel("warn", "mode unprivileged di kernel ini memakai lxc.apparmor.profile=unconfined (trade-off ADR-0001)")
	}
	tc.Progress(10)
	err = cm.Driver.Create(ctx, lxcdrv.CreateConfig{
		CTID: c.CTID, Distro: c.Distro, Release: c.Release, Arch: c.Arch,
		RootfsPath: rootfsPath, Bridge: c.Bridge, Cores: c.Cores,
		MemoryMB: c.MemoryMB, Unprivileged: c.Unprivileged,
	})
	if err != nil {
		return fail(err)
	}
	tc.Progress(90)
	tc.Log("rootfs siap di %s", rootfsPath)
	_ = cm.Store.SetContainerStatus(ctx, c.CTID, "stopped")
	tc.Progress(100)
	return nil
}

func (cm *ContainerManager) load(tc *task.Context) (db.Container, context.Context, error) {
	ctx := tc.Ctx()
	var p ctParams
	if err := json.Unmarshal([]byte(tc.Task().ParamsJSON), &p); err != nil || p.CTID <= 0 {
		return db.Container{}, ctx, fmt.Errorf("params container tidak valid")
	}
	c, err := cm.Store.GetContainer(ctx, p.CTID)
	if err != nil {
		return db.Container{}, ctx, fmt.Errorf("container %d tidak ditemukan: %w", p.CTID, err)
	}
	return c, ctx, nil
}

func (cm *ContainerManager) handleStart(tc *task.Context) error {
	c, ctx, err := cm.load(tc)
	if err != nil {
		return err
	}
	if c.Runtime == "docker" {
		return cm.dockerStart(tc, c)
	}
	if c.Status == "running" {
		return fmt.Errorf("container %d sudah berjalan", c.CTID)
	}
	name := lxcdrv.NameFor(c.CTID)
	tc.Log("start container %d (%s) lxcname=%s", c.CTID, c.Name, name)
	tc.Progress(10)
	if err := cm.Driver.Start(ctx, name); err != nil {
		return err
	}
	_ = cm.Store.SetContainerStatus(ctx, c.CTID, "running")
	tc.Log("container running")
	tc.Progress(100)
	return nil
}

func (cm *ContainerManager) lifecycle(tc *task.Context, action string) error {
	c, ctx, err := cm.load(tc)
	if err != nil {
		return err
	}
	if c.Runtime == "docker" {
		return cm.dockerLifecycle(tc, c, action)
	}
	name := lxcdrv.NameFor(c.CTID)
	tc.Log("aksi %s pada container %d (%s)", action, c.CTID, c.Name)
	switch action {
	case "stop":
		if err := cm.Driver.Stop(ctx, name); err != nil {
			return err
		}
		_ = cm.Store.SetContainerStatus(ctx, c.CTID, "stopped")
	case "freeze":
		if err := cm.Driver.Freeze(ctx, name); err != nil {
			return err
		}
		_ = cm.Store.SetContainerStatus(ctx, c.CTID, "frozen")
	case "unfreeze":
		if err := cm.Driver.Unfreeze(ctx, name); err != nil {
			return err
		}
		_ = cm.Store.SetContainerStatus(ctx, c.CTID, "running")
	}
	tc.Progress(100)
	return nil
}

func (cm *ContainerManager) handleDestroy(tc *task.Context) error {
	c, ctx, err := cm.load(tc)
	if err != nil {
		return err
	}
	if c.Runtime == "docker" {
		return cm.dockerDestroy(tc, c)
	}
	name := lxcdrv.NameFor(c.CTID)
	rootfs := cm.rootfsPath(ctx, c)
	// lxc-destroy menolak container yang masih punya snapshot: hapus dulu
	// semua snap LXC-nya (baris DB ikut cascade saat definisi dihapus).
	if snaps, err := cm.Driver.ListSnapshots(ctx, name); err == nil && len(snaps) > 0 {
		tc.Log("menghapus %d snapshot container sebelum destroy", len(snaps))
		for _, s := range snaps {
			if err := cm.Driver.DeleteSnapshot(ctx, name, s.Name); err != nil {
				tc.LogLevel("warn", "hapus snapshot %s gagal (destroy tetap dilanjutkan): %v", s.Name, err)
			}
		}
	}
	tc.Log("destroy container %d (%s)", c.CTID, c.Name)
	tc.Progress(10)
	if err := cm.Driver.Destroy(ctx, name, rootfs); err != nil {
		return err
	}
	tc.Progress(80)
	if _, err := cm.Store.DeleteContainer(ctx, c.CTID); err != nil {
		return fmt.Errorf("hapus definisi container: %w", err)
	}
	tc.Log("container terhapus")
	tc.Progress(100)
	return nil
}

// --- Snapshot & clone container (paritas VM, snapshot v1 hanya saat stopped) ---

type ctSnapshotParams struct {
	CTID        int    `json:"ctid"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type ctCloneParams struct {
	CTID            int    `json:"ctid"`
	Name            string `json:"name"`
	TargetStorageID int64  `json:"target_storage_id,omitempty"`
	NodeID          string `json:"node_id,omitempty"` // hostname node tujuan clone; kosong = node sumber
}

func (cm *ContainerManager) loadSnapshotRow(tc *task.Context, p ctSnapshotParams) (db.Container, db.CTSnapshot, context.Context, error) {
	ctx := tc.Ctx()
	c, err := cm.Store.GetContainer(ctx, p.CTID)
	if err != nil {
		return db.Container{}, db.CTSnapshot{}, ctx, fmt.Errorf("container %d tidak ditemukan: %w", p.CTID, err)
	}
	if c.Runtime == "docker" {
		return c, db.CTSnapshot{}, ctx, errDockerUnsupported("snapshot container")
	}
	row, err := cm.Store.GetCTSnapshot(ctx, p.CTID, p.Name)
	if err != nil {
		return c, db.CTSnapshot{}, ctx, fmt.Errorf("snapshot %q pada container %d tidak ditemukan: %w", p.Name, p.CTID, err)
	}
	return c, row, ctx, nil
}

func requireCTStopped(c db.Container) error {
	if c.Status != "stopped" {
		return fmt.Errorf("container %d berstatus %q — snapshot/clone/rollback container v1 hanya saat stopped", c.CTID, c.Status)
	}
	return nil
}

func (cm *ContainerManager) handleSnapshotCreate(tc *task.Context) error {
	ctx := tc.Ctx()
	var p ctSnapshotParams
	if err := json.Unmarshal([]byte(tc.Task().ParamsJSON), &p); err != nil || p.CTID <= 0 || p.Name == "" {
		return fmt.Errorf("params ct.snapshot.create tidak valid")
	}
	c, err := cm.Store.GetContainer(ctx, p.CTID)
	if err != nil {
		return fmt.Errorf("container %d tidak ditemukan: %w", p.CTID, err)
	}
	if c.Runtime == "docker" {
		return errDockerUnsupported("snapshot container")
	}
	if err := requireCTStopped(c); err != nil {
		return err
	}
	name := lxcdrv.NameFor(c.CTID)
	tc.Log("snapshot container %d (%s) sebagai %q", c.CTID, c.Name, p.Name)
	tc.Progress(10)
	snap, err := cm.Driver.CreateSnapshot(ctx, name, p.Description)
	if err != nil {
		return err
	}
	tc.Progress(80)
	if _, err := cm.Store.CreateCTSnapshot(ctx, c.CTID, p.Name, snap, p.Description); err != nil {
		_ = cm.Driver.DeleteSnapshot(ctx, name, snap)
		return fmt.Errorf("daftar snapshot di database: %w", err)
	}
	tc.Log("snapshot %q dibuat (lxc: %s)", p.Name, snap)
	tc.Progress(100)
	return nil
}

func (cm *ContainerManager) handleSnapshotRollback(tc *task.Context) error {
	var p ctSnapshotParams
	if err := json.Unmarshal([]byte(tc.Task().ParamsJSON), &p); err != nil || p.CTID <= 0 || p.Name == "" {
		return fmt.Errorf("params ct.snapshot.rollback tidak valid")
	}
	c, row, ctx, err := cm.loadSnapshotRow(tc, p)
	if err != nil {
		return err
	}
	if err := requireCTStopped(c); err != nil {
		return err
	}
	name := lxcdrv.NameFor(c.CTID)
	tc.Log("rollback container %d ke snapshot %q (lxc: %s)", c.CTID, p.Name, row.LXCName)
	tc.Progress(10)
	if err := cm.Driver.RestoreSnapshot(ctx, name, row.LXCName); err != nil {
		return err
	}
	tc.Progress(70)
	// Restore in-place LXC menghasilkan rootfs di lokasi bawaan; bila container
	// memakai rootfs pool, pindahkan kembali agar storage_id di DB tetap benar.
	if err := cm.Driver.ReplaceCustomRootfs(name, cm.rootfsPath(ctx, c)); err != nil {
		tc.LogLevel("warn", "rootfs hasil restore tidak bisa dipindah ke storage pool (%v) — container tetap memakai rootfs hasil restore; periksa storage_id container ini", err)
	}
	// Restore in-place dapat menghilangkan snap lain (snap tinggal di direktori
	// container asli): selaraskan baris DB dengan kenyataan di LXC.
	if snaps, err := cm.Driver.ListSnapshots(ctx, name); err == nil {
		keep := map[string]bool{}
		for _, s := range snaps {
			keep[s.Name] = true
		}
		rows, err := cm.Store.ListCTSnapshots(ctx, c.CTID)
		if err == nil {
			for _, r := range rows {
				if !keep[r.LXCName] {
					_ = cm.Store.DeleteCTSnapshotRow(ctx, c.CTID, r.Name)
					tc.LogLevel("warn", "snapshot %q tidak ada lagi di LXC sesudah rollback — barisnya dihapus dari daftar", r.Name)
				}
			}
		}
	} else {
		tc.LogLevel("warn", "tidak bisa memverifikasi daftar snapshot sesudah rollback: %v", err)
	}
	_ = cm.Store.SetContainerStatus(ctx, c.CTID, "stopped")
	tc.Progress(100)
	return nil
}

func (cm *ContainerManager) handleSnapshotDelete(tc *task.Context) error {
	var p ctSnapshotParams
	if err := json.Unmarshal([]byte(tc.Task().ParamsJSON), &p); err != nil || p.CTID <= 0 || p.Name == "" {
		return fmt.Errorf("params ct.snapshot.delete tidak valid")
	}
	c, row, ctx, err := cm.loadSnapshotRow(tc, p)
	if err != nil {
		return err
	}
	name := lxcdrv.NameFor(c.CTID)
	tc.Log("hapus snapshot container %d %q (lxc: %s)", c.CTID, p.Name, row.LXCName)
	tc.Progress(10)
	exists := true
	if snaps, err := cm.Driver.ListSnapshots(ctx, name); err == nil {
		exists = false
		for _, s := range snaps {
			if s.Name == row.LXCName {
				exists = true
			}
		}
	}
	if exists {
		if err := cm.Driver.DeleteSnapshot(ctx, name, row.LXCName); err != nil {
			return err
		}
	} else {
		tc.LogLevel("warn", "snapshot %s tidak ditemukan di LXC — hanya baris DB yang dibersihkan", row.LXCName)
	}
	if err := cm.Store.DeleteCTSnapshotRow(ctx, c.CTID, p.Name); err != nil {
		return fmt.Errorf("hapus baris snapshot: %w", err)
	}
	tc.Progress(100)
	return nil
}

func (cm *ContainerManager) handleClone(tc *task.Context) error {
	ctx := tc.Ctx()
	var p ctCloneParams
	if err := json.Unmarshal([]byte(tc.Task().ParamsJSON), &p); err != nil || p.CTID <= 0 || p.Name == "" {
		return fmt.Errorf("params ct.clone tidak valid")
	}
	src, err := cm.Store.GetContainer(ctx, p.CTID)
	if err != nil {
		return fmt.Errorf("container %d tidak ditemukan: %w", p.CTID, err)
	}
	if src.Runtime == "docker" {
		return errDockerUnsupported("clone container")
	}
	if err := requireCTStopped(src); err != nil {
		return err
	}
	dst, err := cm.Store.CloneContainer(ctx, src.CTID, p.Name, p.TargetStorageID, tc.Task().UserID)
	if err != nil {
		return fmt.Errorf("buat definisi clone: %w", err)
	}
	if p.NodeID != "" {
		if err := cm.Store.SetContainerNodeID(ctx, dst.CTID, p.NodeID); err != nil {
			return fmt.Errorf("tetapkan node pada clone container: %w", err)
		}
	}
	_ = cm.Store.SetContainerStatus(ctx, dst.CTID, "creating")
	dstCustom := cm.rootfsPath(ctx, dst)
	fail := func(err error) error {
		_ = cm.Driver.Destroy(ctx, lxcdrv.NameFor(dst.CTID), dstCustom)
		_, _ = cm.Store.DeleteContainer(ctx, dst.CTID)
		return err
	}
	tc.Log("clone container %d (%s) -> %s (ctid %d)", src.CTID, src.Name, dst.Name, dst.CTID)
	tc.Progress(10)
	if err := cm.Driver.CopyContainer(ctx, lxcdrv.NameFor(src.CTID), lxcdrv.NameFor(dst.CTID)); err != nil {
		return fail(err)
	}
	tc.Progress(80)
	if err := cm.Driver.ReplaceCustomRootfs(lxcdrv.NameFor(dst.CTID), dstCustom); err != nil {
		return fail(err)
	}
	_ = cm.Store.SetContainerStatus(ctx, dst.CTID, "stopped")
	tc.Log("clone container %d (%s) selesai", dst.CTID, dst.Name)
	tc.Progress(100)
	return nil
}
