package hypervisor

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"ogpve/internal/db"
	"ogpve/internal/task"
)

type fakeBlockQMP struct {
	mu       sync.Mutex
	filename string
	vsize    int64
	resizes  []map[string]any
	failNext int // jumlah block_resize berikutnya yang gagal
}

func startFakeBlockQMP(t *testing.T, sock string, fx *fakeBlockQMP) {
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
			fx.mu.Lock()
			switch req.Execute {
			case "query-block":
				resp := map[string]any{"return": []any{
					map[string]any{
						"device": "drive-virtio0", "locked": false, "removable": false, "type": "unknown",
						"qdev": "/machine/peripheral-anon/device[0]/virtio-backend",
						"inserted": map[string]any{
							"image": map[string]any{"filename": fx.filename, "virtual-size": fx.vsize},
						},
					},
				}}
				b, _ := json.Marshal(resp)
				fx.mu.Unlock()
				_, _ = conn.Write(append(b, '\n'))
			case "block_resize":
				fx.resizes = append(fx.resizes, req.Arguments)
				if fx.failNext > 0 {
					fx.failNext--
					fx.mu.Unlock()
					_, _ = conn.Write([]byte(`{"error":{"class":"GenericError","desc":"gagal resize (uji)"}}` + "\n"))
				} else {
					if sz, ok := req.Arguments["size"].(float64); ok {
						fx.vsize = int64(sz)
					}
					fx.mu.Unlock()
					_, _ = conn.Write([]byte(`{"return":{}}` + "\n"))
				}
			default:
				fx.mu.Unlock()
				_, _ = conn.Write([]byte(`{"return":{}}` + "\n"))
			}
		}
	}()
}

func setupResizeTest(t *testing.T, dbSizeGB int, actualBytes int64, filenameMismatch bool) (*Manager, *db.Store, db.VMDetail, *fakeBlockQMP, context.CancelFunc) {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "resize.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	storagePath := t.TempDir()
	st, err := store.CreateStorage(ctx, "local", "dir", storagePath)
	if err != nil {
		t.Fatal(err)
	}
	vm, err := store.CreateVM(ctx, db.NewVM{
		Name: "vm-resize", Cores: 1, MemoryMB: 512,
		Disks: []db.NewDisk{{StorageID: st.ID, Bus: "virtio", SizeGB: dbSizeGB, Format: "qcow2"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetVMStatus(ctx, vm.VM.VMID, "running"); err != nil {
		t.Fatal(err)
	}
	runDir := t.TempDir()
	diskFile := filepath.Join(storagePath, "images", "100", "disk-virtio0.qcow2")
	fx := &fakeBlockQMP{filename: diskFile, vsize: actualBytes}
	if filenameMismatch {
		fx.filename = filepath.Join(storagePath, "images", "100", "disk-lain.qcow2")
	}
	startFakeBlockQMP(t, filepath.Join(runDir, "100.qmp"), fx)
	mgr := &Manager{Store: store, RunDir: runDir}
	workerCtx, cancel := context.WithCancel(context.Background())
	worker := &task.Worker{Store: store, Handlers: mgr.Handlers(), PollInterval: 20 * time.Millisecond}
	go worker.Run(workerCtx)
	return mgr, store, vm, fx, cancel
}

func runResizeTask(t *testing.T, store *db.Store, vm db.VMDetail, sizeGB int) db.Task {
	t.Helper()
	params, _ := json.Marshal(map[string]any{"vmid": vm.VM.VMID, "disk_id": vm.Disks[0].ID, "size_gb": sizeGB})
	if err := store.CreateTask(context.Background(), db.Task{
		ID: task.NewID("test", "vm.disk.resize"), Type: "vm.disk.resize", ParamsJSON: string(params),
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		tasks, err := store.ListTasks(context.Background(), "", 10, 0)
		if err == nil {
			for _, tk := range tasks {
				if tk.Type == "vm.disk.resize" && (tk.Status == "success" || tk.Status == "error" || tk.Status == "cancelled") {
					return tk
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("task resize tidak selesai dalam 20 dtk")
	return db.Task{}
}

func TestDiskResizeOnlineSuccess(t *testing.T) {
	_, store, vm, fx, cancel := setupResizeTest(t, 10, 10<<30, false)
	defer cancel()
	tk := runResizeTask(t, store, vm, 15)
	if tk.Status != "success" {
		t.Fatalf("task = %s err=%v", tk.Status, tk.Error)
	}
	detail, _ := store.GetVM(context.Background(), vm.VM.VMID)
	if detail.Disks[0].SizeGB != 15 {
		t.Fatalf("DB size = %d, harap 15", detail.Disks[0].SizeGB)
	}
	fx.mu.Lock()
	defer fx.mu.Unlock()
	if len(fx.resizes) != 1 || fx.resizes[0]["device"] != "drive-virtio0" || int64(fx.resizes[0]["size"].(float64)) != 15<<30 {
		t.Fatalf("block_resize args salah: %v", fx.resizes)
	}
}

func TestDiskResizeOnlineDeviceMissing(t *testing.T) {
	_, store, vm, fx, cancel := setupResizeTest(t, 10, 10<<30, true)
	defer cancel()
	tk := runResizeTask(t, store, vm, 15)
	if tk.Status != "error" {
		t.Fatalf("task = %s, harap error", tk.Status)
	}
	detail, _ := store.GetVM(context.Background(), vm.VM.VMID)
	if detail.Disks[0].SizeGB != 10 {
		t.Fatalf("DB berubah padahal device tak ditemukan: %d", detail.Disks[0].SizeGB)
	}
	fx.mu.Lock()
	defer fx.mu.Unlock()
	if len(fx.resizes) != 0 {
		t.Fatalf("block_resize terpanggil padahal device tak ditemukan: %v", fx.resizes)
	}
}

func TestDiskResizeOnlineShrinkVsActualAndHeal(t *testing.T) {
	// DB 10G, aktual 20G (drift), target 15G -> heal DB ke 20 lalu tolak shrink.
	_, store, vm, fx, cancel := setupResizeTest(t, 10, 20<<30, false)
	defer cancel()
	tk := runResizeTask(t, store, vm, 15)
	if tk.Status != "error" {
		t.Fatalf("task = %s, harap error (shrink vs aktual)", tk.Status)
	}
	detail, _ := store.GetVM(context.Background(), vm.VM.VMID)
	if detail.Disks[0].SizeGB != 20 {
		t.Fatalf("DB tidak di-heal ke aktual: %d, harap 20", detail.Disks[0].SizeGB)
	}
	fx.mu.Lock()
	defer fx.mu.Unlock()
	if len(fx.resizes) != 0 {
		t.Fatalf("block_resize terpanggil untuk shrink: %v", fx.resizes)
	}
}

func TestApplyOnlineResizeRollbackAndAlign(t *testing.T) {
	type call struct {
		cmd  string
		size int64
	}
	mkExec := func(failAt map[int]bool, calls *[]call) func(string, map[string]any) (json.RawMessage, error) {
		n := 0
		return func(cmd string, args map[string]any) (json.RawMessage, error) {
			n++
			sz, _ := args["size"].(int64)
			*calls = append(*calls, call{cmd, sz})
			if failAt[n] {
				return nil, errors.New("qmp gagal (uji)")
			}
			return json.RawMessage(`{}`), nil
		}
	}
	dbOK := func(expectedOldGB, newGB int) error { return nil }

	// DB gagal sekali -> rollback resize ke lama, error.
	var calls []call
	dbCalls := 0
	err := applyOnlineResize(context.Background(), mkExec(nil, &calls), "drive-virtio0", 15<<30, 10,
		func(expectedOldGB, newGB int) error {
			dbCalls++
			if dbCalls == 1 {
				return errors.New("db gagal (uji)")
			}
			return nil
		})
	if err == nil {
		t.Fatal("harus error saat DB gagal")
	}
	if len(calls) != 2 || calls[0].size != 15<<30 || calls[1].size != 10<<30 {
		t.Fatalf("urutan resize salah: %v", calls)
	}

	// DB gagal + rollback gagal -> align DB ke target, tetap error berpesan selaras.
	calls = nil
	dbCalls = 0
	err = applyOnlineResize(context.Background(), mkExec(map[int]bool{2: true}, &calls), "drive-virtio0", 15<<30, 10,
		func(expectedOldGB, newGB int) error {
			dbCalls++
			if dbCalls == 1 {
				return errors.New("db gagal (uji)")
			}
			return nil
		})
	if err == nil {
		t.Fatal("harus error saat rollback gagal")
	}
	if dbCalls != 2 {
		t.Fatalf("align DB tidak dicoba: dbCalls=%d", dbCalls)
	}
	_ = dbOK
}
