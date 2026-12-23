package db

import (
	"context"
	"path/filepath"
	"testing"
)

func TestGuestInfoUpsertGet(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "guest.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	if _, err := store.GetGuestInfo(ctx, 100); err == nil {
		t.Fatal("sebelum terisi harus ErrNotFound")
	}
	err = store.UpsertGuestInfo(ctx, GuestInfo{
		VMID: 100, Hostname: "vm-uji", OSName: "Ubuntu 26.04",
		Interfaces: []GuestInterface{{Name: "eth0", MAC: "52:54:00:12:34:56", IPs: []string{"10.0.2.15"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// upsert kedua menimpa (bukan duplikat)
	err = store.UpsertGuestInfo(ctx, GuestInfo{
		VMID: 100, Hostname: "vm-uji-2",
		Interfaces: []GuestInterface{{Name: "eth0", IPs: []string{"10.0.2.15", "fd00::2"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.GetGuestInfo(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if got.Hostname != "vm-uji-2" || len(got.Interfaces) != 1 || len(got.Interfaces[0].IPs) != 2 || got.UpdatedAt == "" {
		t.Fatalf("guest info: %+v", got)
	}
}

// vm_guest_info dan vm_metrics berkunci vmid langsung (tanpa FK ke vms),
// jadi DeleteVM wajib membersihkannya eksplisit — kalau tidak, VMID
// hasil pakai ulang mewarisi IP/metrik basi milik VM lama.
func TestDeleteVMClearsGuestInfoAndMetrics(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "guest-del.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	vm, err := store.CreateVM(ctx, NewVM{Name: "vm-hapus", Cores: 1, MemoryMB: 512})
	if err != nil {
		t.Fatal(err)
	}
	vmid := vm.VM.VMID
	if err := store.UpsertGuestInfo(ctx, GuestInfo{VMID: vmid, Hostname: "vm-hapus",
		Interfaces: []GuestInterface{{Name: "eth0", IPs: []string{"10.9.9.9"}}}}); err != nil {
		t.Fatal(err)
	}
	if err := store.InsertMetric(ctx, Metric{VMID: vmid, CPUPercent: 12}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DeleteVM(ctx, vmid); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetGuestInfo(ctx, vmid); err == nil {
		t.Fatal("guest info VM terhapus harus ikut hilang")
	}
	metrics, err := store.ListMetrics(ctx, vmid, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(metrics) != 0 {
		t.Fatalf("metrik VM terhapus harus ikut hilang: %+v", metrics)
	}
}
