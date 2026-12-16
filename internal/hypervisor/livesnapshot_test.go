package hypervisor

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"ogpve/internal/db"
	"ogpve/internal/task"
)

// Server QMP palsu yang merekam perintah dan menjawab snapshot-save.
func startFakeQMP(t *testing.T, sock string, mu *sync.Mutex, cmds *[]string, snapArgs *map[string]any) {
	t.Helper()
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)
		_, _ = conn.Write([]byte(`{"QMP":{"version":{"qemu":{"major":8}},"capabilities":[]}}` + "\n"))
		for {
			line, err := r.ReadBytes('\n')
			if err != nil {
				return
			}
			var req struct {
				Execute   string         `json:"execute"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(line, &req)
			mu.Lock()
			*cmds = append(*cmds, req.Execute)
			mu.Unlock()
			if req.Execute == "blockdev-snapshot-internal-sync" {
				mu.Lock()
				*snapArgs = req.Arguments
				mu.Unlock()
			}
			_, _ = conn.Write([]byte(`{"return":{}}` + "\n"))
		}
	}()
}

// Server QGA palsu yang merekam urutan perintah freeze/thaw.
func startFakeQGA(t *testing.T, sock string, mu *sync.Mutex, cmds *[]string) {
	t.Helper()
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				r := bufio.NewReader(conn)
				for {
					line, err := r.ReadBytes('\n')
					if err != nil {
						return
					}
					var req struct {
						Execute string `json:"execute"`
					}
					_ = json.Unmarshal(line, &req)
					mu.Lock()
					*cmds = append(*cmds, req.Execute)
					mu.Unlock()
					_, _ = conn.Write([]byte(`{"return":1}` + "\n"))
				}
			}(conn)
		}
	}()
}

func TestLiveSnapshotViaFakeQMPAndQGA(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "live-snap.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	st, err := store.CreateStorage(ctx, "local", "dir", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	vm, err := store.CreateVM(ctx, db.NewVM{
		Name: "vm-live", Cores: 1, MemoryMB: 512,
		Disks: []db.NewDisk{{StorageID: st.ID, Bus: "virtio", SizeGB: 1, Format: "qcow2"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetVMStatus(ctx, vm.VM.VMID, "running"); err != nil {
		t.Fatal(err)
	}

	runDir := t.TempDir()
	var mu sync.Mutex
	var qmpCmds, qgaCmds []string
	var snapArgs map[string]any
	startFakeQMP(t, filepath.Join(runDir, "100.qmp"), &mu, &qmpCmds, &snapArgs)
	startFakeQGA(t, filepath.Join(runDir, "100.qga.sock"), &mu, &qgaCmds)

	mgr := &Manager{Store: store, RunDir: runDir}
	workerCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	worker := &task.Worker{
		Store: store, Handlers: mgr.Handlers(), PollInterval: 20 * time.Millisecond,
	}
	go worker.Run(workerCtx)

	params, _ := json.Marshal(map[string]any{"vmid": vm.VM.VMID, "name": "live1"})
	if err := store.CreateTask(ctx, db.Task{
		ID: task.NewID("test", "vm.snapshot.create"), Type: "vm.snapshot.create",
		ParamsJSON: string(params),
	}); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(15 * time.Second)
	var got db.Task
	for time.Now().Before(deadline) {
		tasks, _ := store.ListTasks(ctx, "", 5, 0)
		if len(tasks) > 0 {
			got = tasks[0]
			if got.Status == "success" || got.Status == "error" {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got.Status != "success" {
		t.Fatalf("task snapshot live: %+v", got)
	}
	snaps, err := store.ListSnapshots(ctx, vm.VM.VMID)
	if err != nil || len(snaps) != 1 || snaps[0].Name != "live1" {
		t.Fatalf("snapshot rows: %+v err=%v", snaps, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if snapArgs["device"] != "drive-virtio0" || snapArgs["name"] != "live1" {
		t.Fatalf("argumen blockdev-snapshot-internal-sync: %v", snapArgs)
	}
	joined := strings.Join(qgaCmds, ",")
	if !strings.Contains(joined, "guest-fsfreeze") || !strings.Contains(joined, "guest-thaw") ||
		strings.Index(joined, "guest-fsfreeze") > strings.Index(joined, "guest-thaw") {
		t.Fatalf("urutan freeze/thaw salah: %s", joined)
	}
}

func TestFreezeGuestUnavailableIsNotError(t *testing.T) {
	mgr := &Manager{RunDir: t.TempDir()}
	thaw, frozen, err := mgr.freezeGuest(context.Background(), 999)
	if err != nil || frozen {
		t.Fatalf("tanpa socket: frozen=%v err=%v", frozen, err)
	}
	thaw() // tidak boleh panic
}
