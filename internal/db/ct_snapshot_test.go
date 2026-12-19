package db

import (
	"context"
	"path/filepath"
	"testing"
)

func TestCTSnapshotLifecycleAndCloneContainer(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "ct-snap.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	ct, err := store.CreateContainer(ctx, NewContainer{Name: "ct-app", Distro: "alpine", Cores: 2, MemoryMB: 512})
	if err != nil {
		t.Fatal(err)
	}
	s1, err := store.CreateCTSnapshot(ctx, ct.CTID, "sebelum-upgrade", "snap0", "sebelum upgrade")
	if err != nil {
		t.Fatal(err)
	}
	if s1.CTID != ct.CTID || s1.LXCName != "snap0" {
		t.Fatalf("snapshot salah: %+v", s1)
	}
	if _, err := store.CreateCTSnapshot(ctx, ct.CTID, "sebelum-upgrade", "snap1", ""); err == nil {
		t.Fatal("nama snapshot ganda harus ditolak")
	}

	list, err := store.ListCTSnapshots(ctx, ct.CTID)
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %+v err=%v", list, err)
	}
	got, err := store.GetCTSnapshot(ctx, ct.CTID, "sebelum-upgrade")
	if err != nil || got.LXCName != "snap0" {
		t.Fatalf("get: %+v err=%v", got, err)
	}
	if err := store.DeleteCTSnapshotRow(ctx, ct.CTID, "sebelum-upgrade"); err != nil {
		t.Fatal(err)
	}
	list, _ = store.ListCTSnapshots(ctx, ct.CTID)
	if len(list) != 0 {
		t.Fatalf("list sesudah hapus: %+v", list)
	}

	// Clone definisi: CTID baru, field tersalin.
	clone, err := store.CloneContainer(ctx, ct.CTID, "ct-app-copy", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if clone.CTID <= ct.CTID || clone.Name != "ct-app-copy" || clone.Distro != "alpine" || clone.Cores != 2 {
		t.Fatalf("clone salah: %+v", clone)
	}

	// Hapus container induk membersihkan snapshot-nya (cascade).
	if _, err := store.CreateCTSnapshot(ctx, clone.CTID, "s1", "snap0", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DeleteContainer(ctx, clone.CTID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ct_snapshots WHERE name = 's1'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("snapshot clone ikut terhapus diharapkan 0, dapat %d", n)
	}
}

func TestContainerDockerFieldsRoundTrip(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	c, err := store.CreateContainer(ctx, NewContainer{
		Name: "ct-docker", Runtime: "docker", DockerImage: "busybox:latest",
		DockerCommand: `["sleep","infinity"]`, DockerEnv: "UJI=ok", DockerPorts: "8080:80/tcp", DockerRestart: "unless-stopped",
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.Runtime != "docker" || c.DockerImage != "busybox:latest" || c.DockerRestart != "unless-stopped" {
		t.Fatalf("docker fields tidak tersimpan: %+v", c)
	}
	got, err := store.GetContainer(ctx, c.CTID)
	if err != nil {
		t.Fatal(err)
	}
	if got.DockerCommand != `["sleep","infinity"]` || got.DockerEnv != "UJI=ok" || got.DockerPorts != "8080:80/tcp" {
		t.Fatalf("round-trip salah: %+v", got)
	}
	if err := store.SetContainerRuntimeID(ctx, c.CTID, "abc123"); err != nil {
		t.Fatal(err)
	}
	got, _ = store.GetContainer(ctx, c.CTID)
	if got.RuntimeID != "abc123" {
		t.Fatalf("runtime_id = %q", got.RuntimeID)
	}
	plain, err := store.CreateContainer(ctx, NewContainer{Name: "ct-lxc"})
	if err != nil {
		t.Fatal(err)
	}
	if plain.Runtime != "lxc" || plain.DockerRestart != "no" {
		t.Fatalf("default salah: runtime=%q restart=%q", plain.Runtime, plain.DockerRestart)
	}
}
