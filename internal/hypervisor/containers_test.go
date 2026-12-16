package hypervisor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ogpve/internal/db"
	"ogpve/internal/lxcdrv"
	"ogpve/internal/task"
)

// fakeLXC adalah Runner palsu untuk lxc-snapshot/-copy/-destroy/-info yang
// meniru efek filesystem di home semu: snap di <home>/.local/share/lxc/<nama>/snaps.
type fakeLXC struct {
	home     string
	snaps    map[string][]string
	failCopy bool
}

func (f *fakeLXC) cdir(name string) string {
	return filepath.Join(f.home, ".local", "share", "lxc", name)
}

func lxcArg(args []string, flag string) string {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func lxcHas(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}

func (f *fakeLXC) Run(ctx context.Context, name string, args ...string) (string, error) {
	if f.snaps == nil {
		f.snaps = map[string][]string{}
	}
	switch name {
	case "lxc-info":
		return "Name: x\nState:          STOPPED\n", nil
	case "lxc-snapshot":
		ctName := lxcArg(args, "-n")
		switch {
		case lxcHas(args, "-L"):
			list := f.snaps[ctName]
			if len(list) == 0 {
				return "No snapshots\n", nil
			}
			out := ""
			for _, s := range list {
				out += fmt.Sprintf("%s (%s) (null)\n", s, filepath.Join(f.cdir(ctName), "snaps"))
			}
			return out, nil
		case lxcHas(args, "-d"):
			snap := lxcArg(args, "-d")
			kept := []string{}
			for _, s := range f.snaps[ctName] {
				if s != snap {
					kept = append(kept, s)
				}
			}
			f.snaps[ctName] = kept
			_ = os.RemoveAll(filepath.Join(f.cdir(ctName), "snaps", snap))
			return "", nil
		case lxcHas(args, "-r"):
			snap := lxcArg(args, "-r")
			// restore in-place: snap lain hilang, rootfs bawaan terisi hasil restore
			f.snaps[ctName] = []string{snap}
			rootfs := filepath.Join(f.cdir(ctName), "rootfs")
			_ = os.MkdirAll(filepath.Join(rootfs, "etc"), 0o755)
			_ = os.WriteFile(filepath.Join(rootfs, "etc", "os-release"), []byte("restored\n"), 0o644)
			return "", nil
		default:
			snap := fmt.Sprintf("snap%d", len(f.snaps[ctName]))
			f.snaps[ctName] = append(f.snaps[ctName], snap)
			rootfs := filepath.Join(f.cdir(ctName), "snaps", snap, "rootfs", "etc")
			_ = os.MkdirAll(rootfs, 0o755)
			_ = os.WriteFile(filepath.Join(rootfs, "os-release"), []byte("snap\n"), 0o644)
			return "", nil
		}
	case "lxc-copy":
		if f.failCopy {
			return "copy gagal disengaja", errors.New("copy gagal")
		}
		src, dst := lxcArg(args, "-n"), lxcArg(args, "-N")
		_ = os.MkdirAll(f.cdir(dst), 0o755)
		_ = os.WriteFile(filepath.Join(f.cdir(dst), "config"),
			[]byte("lxc.uts.name = "+src+"\nlxc.rootfs.path = dir:/pool/"+src+"/rootfs\n"), 0o644)
		_ = os.MkdirAll(filepath.Join(f.cdir(dst), "rootfs", "etc"), 0o755)
		_ = os.WriteFile(filepath.Join(f.cdir(dst), "rootfs", "etc", "os-release"), []byte("clone\n"), 0o644)
		return "", nil
	case "lxc-destroy":
		_ = os.RemoveAll(f.cdir(lxcArg(args, "-n")))
		return "", nil
	}
	return "", nil
}

func runCTTask(t *testing.T, store *db.Store, taskType, params, resource string) db.Task {
	t.Helper()
	ctx := context.Background()
	id := task.NewID("uji", taskType)
	rk := resource
	if err := store.CreateTask(ctx, db.Task{ID: id, Type: taskType, ParamsJSON: params, ResourceKey: &rk}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		got, err := store.GetTask(ctx, id)
		if err == nil && got.IsTerminal() {
			return got
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("task %s tidak selesai dalam 30 dtk", taskType)
	return db.Task{}
}

func TestCTSnapshotCloneLifecycleFake(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "ct-mgr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	home := t.TempDir()
	fake := &fakeLXC{home: home}
	drv := &lxcdrv.Driver{Run: fake, EUID: 1000, HomeDir: home, Username: "uji",
		BridgeExists: func(string) bool { return false }}
	cm := &ContainerManager{Store: store, Driver: drv}

	wctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	worker := &task.Worker{Store: store, Handlers: cm.Handlers(), PollInterval: 20 * time.Millisecond}
	go worker.Run(wctx)

	ct, err := store.CreateContainer(ctx, db.NewContainer{Name: "ct-one", Distro: "alpine", Cores: 1, MemoryMB: 512})
	if err != nil {
		t.Fatal(err)
	}
	_ = store.SetContainerStatus(ctx, ct.CTID, "stopped")
	resKey := func(ctid int) string { return fmt.Sprintf("ct:%d", ctid) }

	// Snapshot pertama & kedua.
	for _, nm := range []string{"pertama", "kedua"} {
		got := runCTTask(t, store, "ct.snapshot.create",
			fmt.Sprintf(`{"ctid":%d,"name":%q,"description":"uji"}`, ct.CTID, nm), resKey(ct.CTID))
		if got.Status != db.TaskSuccess {
			t.Fatalf("snapshot %s: status %s err=%q", nm, got.Status, got.Error)
		}
	}
	snaps, _ := store.ListCTSnapshots(ctx, ct.CTID)
	if len(snaps) != 2 {
		t.Fatalf("harus 2 snapshot di DB: %+v", snaps)
	}

	// Nama ganda: driver membuat snap lalu DB menolak -> snap dibersihkan, task error.
	got := runCTTask(t, store, "ct.snapshot.create",
		fmt.Sprintf(`{"ctid":%d,"name":"pertama"}`, ct.CTID), resKey(ct.CTID))
	if got.Status != db.TaskError {
		t.Fatalf("snapshot nama ganda harus error, dapat %s", got.Status)
	}
	if len(fake.snaps[lxcdrv.NameFor(ct.CTID)]) != 2 {
		t.Fatalf("snap yatim harus dibersihkan: %v", fake.snaps)
	}

	// Rollback ke "pertama": snap lain ikut hilang di LXC palsu -> baris DB diselaraskan.
	got = runCTTask(t, store, "ct.snapshot.rollback",
		fmt.Sprintf(`{"ctid":%d,"name":"pertama"}`, ct.CTID), resKey(ct.CTID))
	if got.Status != db.TaskSuccess {
		t.Fatalf("rollback: %s err=%q", got.Status, got.Error)
	}
	snaps, _ = store.ListCTSnapshots(ctx, ct.CTID)
	if len(snaps) != 1 || snaps[0].Name != "pertama" {
		t.Fatalf("DB sesudah rollback harus sinkron dengan LXC: %+v", snaps)
	}

	// Clone sukses.
	got = runCTTask(t, store, "ct.clone",
		fmt.Sprintf(`{"ctid":%d,"name":"ct-one-copy"}`, ct.CTID), resKey(ct.CTID))
	if got.Status != db.TaskSuccess {
		t.Fatalf("clone: %s err=%q", got.Status, got.Error)
	}
	var cloneCTID int
	for _, c := range func() []db.Container { l, _ := store.ListContainers(ctx); return l }() {
		if c.Name == "ct-one-copy" {
			cloneCTID = c.CTID
			if c.Status != "stopped" {
				t.Fatalf("status clone = %q", c.Status)
			}
		}
	}
	if cloneCTID == 0 {
		t.Fatal("container clone tidak ditemukan di DB")
	}
	cfg, err := os.ReadFile(filepath.Join(home, ".local", "share", "lxc", lxcdrv.NameFor(cloneCTID), "config"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfg), "lxc.uts.name = "+lxcdrv.NameFor(cloneCTID)) || strings.Contains(string(cfg), "rootfs.path") {
		t.Fatalf("config clone tidak diperbaiki:\n%s", cfg)
	}

	// Clone gagal (lxc-copy error): tidak ada baris DB yatim.
	fake.failCopy = true
	got = runCTTask(t, store, "ct.clone",
		fmt.Sprintf(`{"ctid":%d,"name":"ct-gagal"}`, ct.CTID), resKey(ct.CTID))
	if got.Status != db.TaskError {
		t.Fatalf("clone gagal harus error, dapat %s", got.Status)
	}
	fake.failCopy = false
	for _, c := range func() []db.Container { l, _ := store.ListContainers(ctx); return l }() {
		if c.Name == "ct-gagal" {
			t.Fatal("baris DB clone gagal harus terhapus")
		}
	}

	// Container running tidak boleh snapshot.
	_ = store.SetContainerStatus(ctx, ct.CTID, "running")
	got = runCTTask(t, store, "ct.snapshot.create",
		fmt.Sprintf(`{"ctid":%d,"name":"saat-running"}`, ct.CTID), resKey(ct.CTID))
	if got.Status != db.TaskError || !strings.Contains(got.Error, "stopped") {
		t.Fatalf("snapshot saat running harus ditolak: %s err=%q", got.Status, got.Error)
	}
	_ = store.SetContainerStatus(ctx, ct.CTID, "stopped")

	// Pool rootfs: rollback memindahkan rootfs hasil restore kembali ke pool.
	poolDir := t.TempDir()
	st, err := store.CreateStorage(ctx, "local", "dir", poolDir)
	if err != nil {
		t.Fatal(err)
	}
	ctPool, err := store.CreateContainer(ctx, db.NewContainer{Name: "ct-pool", Distro: "alpine", StorageID: &st.ID})
	if err != nil {
		t.Fatal(err)
	}
	_ = store.SetContainerStatus(ctx, ctPool.CTID, "stopped")
	poolRootfs := filepath.Join(poolDir, "containers", fmt.Sprint(ctPool.CTID), "rootfs")
	_ = os.MkdirAll(filepath.Join(poolRootfs, "etc"), 0o755)
	_ = os.WriteFile(filepath.Join(poolRootfs, "etc", "os-release"), []byte("lama\n"), 0o644)
	poolName := lxcdrv.NameFor(ctPool.CTID)
	_ = os.MkdirAll(filepath.Join(home, ".local", "share", "lxc", poolName), 0o755)
	_ = os.WriteFile(filepath.Join(home, ".local", "share", "lxc", poolName, "config"),
		[]byte("lxc.uts.name = "+poolName+"\nlxc.rootfs.path = dir:"+poolRootfs+"\n"), 0o644)

	got = runCTTask(t, store, "ct.snapshot.create",
		fmt.Sprintf(`{"ctid":%d,"name":"p1"}`, ctPool.CTID), resKey(ctPool.CTID))
	if got.Status != db.TaskSuccess {
		t.Fatalf("snapshot pool: %s err=%q", got.Status, got.Error)
	}
	got = runCTTask(t, store, "ct.snapshot.rollback",
		fmt.Sprintf(`{"ctid":%d,"name":"p1"}`, ctPool.CTID), resKey(ctPool.CTID))
	if got.Status != db.TaskSuccess {
		t.Fatalf("rollback pool: %s err=%q", got.Status, got.Error)
	}
	content, err := os.ReadFile(filepath.Join(poolRootfs, "etc", "os-release"))
	if err != nil || string(content) != "restored\n" {
		t.Fatalf("rootfs pool sesudah rollback = %q err=%v (harap restored)", content, err)
	}

	// Destroy container pool: snapshot dibersihkan dulu, definisi & rootfs hilang.
	got = runCTTask(t, store, "ct.destroy", fmt.Sprintf(`{"ctid":%d}`, ctPool.CTID), resKey(ctPool.CTID))
	if got.Status != db.TaskSuccess {
		t.Fatalf("destroy pool: %s err=%q", got.Status, got.Error)
	}
	if _, err := store.GetContainer(ctx, ctPool.CTID); err == nil {
		t.Fatal("container pool harus hilang dari DB sesudah destroy")
	}
	if _, err := os.Stat(poolRootfs); !os.IsNotExist(err) {
		t.Fatalf("rootfs pool harus terhapus, stat err=%v", err)
	}
}
