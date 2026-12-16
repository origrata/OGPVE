package hypervisor

import (
	"context"
	"path/filepath"
	"testing"

	"ogpve/internal/db"
)

// TestCollectorSkipsVMsOwnedByOtherNodes memastikan collector hanya memproses
// VM milik node lokal: VM yang node_id-nya berbeda (pidfile-nya di run-dir
// node lain) tidak boleh ditandai stopped oleh collector ini.
func TestCollectorSkipsVMsOwnedByOtherNodes(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	// VM milang node -> collector harus skip (status tetap "running").
	foreign, err := store.CreateVM(ctx, db.NewVM{Name: "vm-foreign", NodeID: "node-lain"})
	if err != nil {
		t.Fatal(err)
	}
	_ = store.SetVMStatus(ctx, foreign.VM.VMID, "running")

	// VM tanpa node_id -> diperlukan Manager (runDir) agar collectVM jalan;
	// pidfile tidak ada di runDir kosong -> status berubah ke stopped.
	local, err := store.CreateVM(ctx, db.NewVM{Name: "vm-local"})
	if err != nil {
		t.Fatal(err)
	}
	_ = store.SetVMStatus(ctx, local.VM.VMID, "running")

	c := &Collector{Store: store, Logger: nil, Manager: &Manager{Store: store, RunDir: t.TempDir()}}
	c.collectOnce(ctx)

	d, err := store.GetVM(ctx, foreign.VM.VMID)
	if err != nil {
		t.Fatal(err)
	}
	if d.VM.Status != "running" {
		t.Fatalf("VM milik node lain status = %q, harap tetap running", d.VM.Status)
	}
	d2, err := store.GetVM(ctx, local.VM.VMID)
	if err != nil {
		t.Fatal(err)
	}
	if d2.VM.Status != "stopped" {
		t.Fatalf("VM tanpa node_id status = %q, harap stopped (pidfile hilang)", d2.VM.Status)
	}
}
