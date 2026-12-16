package hypervisor

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"strconv"

	"ogpve/internal/db"
	"ogpve/internal/lxcdrv"
	"ogpve/internal/task"
)

// ContainerManager menjalankan lifecycle LXC container sebagai task agent.
type ContainerManager struct {
	Store  *db.Store
	Logger *slog.Logger
	Driver *lxcdrv.Driver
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
	}
}

type ctCreateParams struct {
	Name         string `json:"name"`
	Distro       string `json:"distro,omitempty"`
	Release      string `json:"release,omitempty"`
	Arch         string `json:"arch,omitempty"`
	StorageID    *int64 `json:"storage_id,omitempty"`
	Cores        int    `json:"cores,omitempty"`
	MemoryMB     int    `json:"memory_mb,omitempty"`
	Bridge       string `json:"bridge,omitempty"`
	Unprivileged *bool  `json:"unprivileged,omitempty"`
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
		Bridge: p.Bridge, Unprivileged: p.Unprivileged, UserID: userID,
	})
	if err != nil {
		return fmt.Errorf("buat definisi container: %w", err)
	}
	_ = cm.Store.SetContainerStatus(ctx, c.CTID, "creating")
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
	name := lxcdrv.NameFor(c.CTID)
	rootfs := cm.rootfsPath(ctx, c)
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
