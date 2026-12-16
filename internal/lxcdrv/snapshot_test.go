package lxcdrv

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseSnapshotList(t *testing.T) {
	if got := ParseSnapshotList("No snapshots\n"); len(got) != 0 {
		t.Fatalf("No snapshots harus kosong: %+v", got)
	}
	got := ParseSnapshotList("snap0 (/var/lib/lxc/ogpve-200/snaps) (komentar dengan spasi)\nsnap1 (/var/lib/lxc/ogpve-200/snaps) (null)\n")
	if len(got) != 2 {
		t.Fatalf("harus 2 entri: %+v", got)
	}
	if got[0].Name != "snap0" || got[0].Comment != "komentar dengan spasi" || !strings.HasSuffix(got[0].Path, "/snaps") {
		t.Fatalf("entri 0 salah: %+v", got[0])
	}
	if got[1].Name != "snap1" || got[1].Comment != "" {
		t.Fatalf("entri 1 salah: %+v", got[1])
	}
}

func TestSnapshotLifecycleFake(t *testing.T) {
	home := t.TempDir()
	fr := &fakeRunner{home: home, state: "STOPPED"}
	d := &Driver{Run: fr, EUID: 1000, HomeDir: home, Username: "uji"}
	ctx := context.Background()

	snap, err := d.CreateSnapshot(ctx, "ogpve-200", "komentar uji")
	if err != nil {
		t.Fatal(err)
	}
	if snap != "snap0" {
		t.Fatalf("snap pertama = %s", snap)
	}
	if !dirHasEntries(d.SnapshotRootfsPath("ogpve-200", "snap0")) {
		t.Fatal("rootfs snap0 harus berisi berkas")
	}

	snap, err = d.CreateSnapshot(ctx, "ogpve-200", "")
	if err != nil || snap != "snap1" {
		t.Fatalf("snap kedua = %s err=%v", snap, err)
	}

	list, err := d.ListSnapshots(ctx, "ogpve-200")
	if err != nil || len(list) != 2 || list[0].Comment != "komentar uji" {
		t.Fatalf("list: %+v err=%v", list, err)
	}

	if err := d.RestoreSnapshot(ctx, "ogpve-200", "snap1"); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(fr.calls, "\n")
	if !strings.Contains(joined, "lxc-snapshot -n ogpve-200 -r snap1 -N ogpve-200") {
		t.Fatalf("argv restore salah:\n%s", joined)
	}

	if err := d.DeleteSnapshot(ctx, "ogpve-200", "snap0"); err != nil {
		t.Fatal(err)
	}
	list, _ = d.ListSnapshots(ctx, "ogpve-200")
	if len(list) != 1 || list[0].Name != "snap1" {
		t.Fatalf("list sesudah hapus: %+v", list)
	}
}

func TestCreateSnapshotEmptyRootfsRejectedAndCleaned(t *testing.T) {
	home := t.TempDir()
	fr := &fakeRunner{home: home, state: "STOPPED", snapEmpty: true}
	d := &Driver{Run: fr, EUID: 1000, HomeDir: home, Username: "uji"}

	_, err := d.CreateSnapshot(context.Background(), "ogpve-200", "")
	if err == nil || !strings.Contains(err.Error(), "kosong") {
		t.Fatalf("err harus menyebut rootfs kosong: %v", err)
	}
	list, _ := d.ListSnapshots(context.Background(), "ogpve-200")
	if len(list) != 0 {
		t.Fatalf("snapshot parsial harus dibersihkan: %+v", list)
	}
}

func TestCopyContainerFixConfigAndReplacePool(t *testing.T) {
	home := t.TempDir()
	pool := filepath.Join(t.TempDir(), "containers", "201", "rootfs")
	fr := &fakeRunner{home: home, state: "STOPPED"}
	d := &Driver{Run: fr, EUID: 1000, HomeDir: home, Username: "uji"}
	ctx := context.Background()

	if err := d.CopyContainer(ctx, "ogpve-200", "ogpve-201"); err != nil {
		t.Fatal(err)
	}
	if err := d.ReplaceCustomRootfs("ogpve-201", pool); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(pool, "etc", "os-release")); err != nil {
		t.Fatalf("rootfs clone tidak pindah ke pool: %v", err)
	}
	if _, err := os.Stat(d.DefaultRootfsPath("ogpve-201")); !os.IsNotExist(err) {
		t.Fatalf("rootfs bawaan harus sudah berpindah, stat err=%v", err)
	}
	cfg, err := os.ReadFile(d.ConfigPath("ogpve-201"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(cfg)
	if !strings.Contains(s, "lxc.uts.name = ogpve-201") || strings.Contains(s, "ogpve-200") {
		t.Fatalf("uts.name clone tidak diperbaiki:\n%s", s)
	}
	if !strings.Contains(s, "lxc.rootfs.path = dir:"+pool) {
		t.Fatalf("rootfs.path clone tidak menunjuk pool:\n%s", s)
	}
}

func TestCopyContainerEmptyRejectedAndCleaned(t *testing.T) {
	home := t.TempDir()
	fr := &fakeRunner{home: home, state: "STOPPED", copyEmpty: true}
	d := &Driver{Run: fr, EUID: 1000, HomeDir: home, Username: "uji"}

	err := d.CopyContainer(context.Background(), "ogpve-200", "ogpve-201")
	if err == nil || !strings.Contains(err.Error(), "kosong") {
		t.Fatalf("err harus menyebut rootfs kosong: %v", err)
	}
	if _, err := os.Stat(d.ContainerDir("ogpve-201")); !os.IsNotExist(err) {
		t.Fatalf("container hasil clone parsial harus dibersihkan, stat err=%v", err)
	}
}
