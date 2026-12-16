package db

import (
	"context"
	"path/filepath"
	"testing"
)

func TestCreateVMAllocatesVMIDAndDetail(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "vm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	st, err := store.CreateStorage(ctx, "local", "dir", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	vlan := 10
	first, err := store.CreateVM(ctx, NewVM{
		Name: "vm-satu", Cores: 2, MemoryMB: 1024,
		Disks: []NewDisk{{StorageID: st.ID, Bus: "virtio", SizeGB: 5, Format: "qcow2"}},
		NICs:  []NewNIC{{Bridge: "vmbr0", VLANTag: &vlan}},
		CloudInit: &VMCloudInit{
			User: "debian", IPConfig: "ip=dhcp",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.VM.VMID != 100 || len(first.Disks) != 1 || first.Disks[0].Filename != "disk-virtio0.qcow2" {
		t.Fatalf("vm pertama tidak sesuai: %+v disks=%+v", first.VM, first.Disks)
	}
	if first.CloudInit == nil || first.CloudInit.User != "debian" {
		t.Fatalf("cloudinit hilang: %+v", first.CloudInit)
	}

	second, err := store.CreateVM(ctx, NewVM{Name: "vm-dua", Cores: 1, MemoryMB: 512})
	if err != nil {
		t.Fatal(err)
	}
	if second.VM.VMID != 101 {
		t.Fatalf("vmid kedua = %d, harap 101", second.VM.VMID)
	}

	// Update konfigurasi dasar.
	updated, err := store.UpdateVMConfig(ctx, 100, NewVM{
		Name: "vm-satu", Cores: 4, MemoryMB: 2048, MachineType: "q35", BIOS: "seabios", BootOrder: "disk",
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.VM.Cores != 4 || updated.VM.MemoryMB != 2048 {
		t.Fatalf("update tidak diterapkan: %+v", updated.VM)
	}

	// Tambah disk kedua (posisi virtio berikutnya = 1), lalu hapus VM -> cascade.
	disk, err := store.AddDisk(ctx, 100, NewDisk{StorageID: st.ID, Bus: "virtio", SizeGB: 2, Format: "raw"})
	if err != nil {
		t.Fatal(err)
	}
	if disk.Position != 1 || disk.Filename != "disk-virtio1.raw" {
		t.Fatalf("disk kedua: %+v", disk)
	}
	if _, err := store.DeleteVM(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetVM(ctx, 100); err == nil {
		t.Fatal("VM terhapus harus ErrNotFound")
	}
	remaining, err := store.ListVMs(ctx)
	if err != nil || len(remaining) != 1 {
		t.Fatalf("sisa VM: %+v err=%v", remaining, err)
	}
}
