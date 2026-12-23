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

func TestSnapshotCloneTemplate(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "snap.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	st, err := store.CreateStorage(ctx, "local", "dir", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	src, err := store.CreateVM(ctx, NewVM{
		Name: "sumber", Cores: 2, MemoryMB: 1024,
		Disks: []NewDisk{{StorageID: st.ID, Bus: "virtio", SizeGB: 4, Format: "qcow2"}},
		NICs:  []NewNIC{{Bridge: "vmbr0"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Snapshot: buat, list, duplikat ditolak UNIQUE, hapus.
	if _, err := store.CreateSnapshot(ctx, src.VM.VMID, "base", "awal"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateSnapshot(ctx, src.VM.VMID, "base", "duplikat"); err == nil {
		t.Fatal("snapshot duplikat harus gagal")
	}
	snaps, err := store.ListSnapshots(ctx, src.VM.VMID)
	if err != nil || len(snaps) != 1 || snaps[0].Name != "base" {
		t.Fatalf("list snapshot: %+v err=%v", snaps, err)
	}
	if err := store.DeleteSnapshotRow(ctx, src.VM.VMID, "base"); err != nil {
		t.Fatal(err)
	}

	// Clone: VMID baru, disk & NIC tersalin, template flag awal false.
	clone, err := store.CloneVM(ctx, src.VM.VMID, "klon", 0)
	if err != nil {
		t.Fatal(err)
	}
	if clone.VM.VMID != src.VM.VMID+1 || len(clone.Disks) != 1 || len(clone.NICs) != 1 || clone.VM.Template {
		t.Fatalf("clone tidak sesuai: %+v disks=%+v nics=%+v", clone.VM, clone.Disks, clone.NICs)
	}

	// Template: set true lalu false.
	tmpl, err := store.SetVMTemplate(ctx, clone.VM.VMID, true)
	if err != nil || !tmpl.VM.Template {
		t.Fatalf("set template: %+v err=%v", tmpl.VM, err)
	}
	back, err := store.SetVMTemplate(ctx, clone.VM.VMID, false)
	if err != nil || back.VM.Template {
		t.Fatalf("convert balik: %+v err=%v", back.VM, err)
	}
}

func TestVMCloudInitPasswordDNSRoundtrip(t *testing.T) {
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

	detail, err := store.CreateVM(ctx, NewVM{
		Name: "vm-cloudinit", Cores: 1, MemoryMB: 512, BIOS: "seabios", BootOrder: "disk",
		Disks: []NewDisk{{StorageID: st.ID, Bus: "virtio", SizeGB: 1, Format: "qcow2"}},
		CloudInit: &VMCloudInit{
			User: "ubuntu", SSHKeys: "ssh-ed25519 AAAA kunci", IPConfig: "ip=10.0.0.5/24,gw=10.0.0.1",
			Nameserver: "1.1.1.1", DNSDomain: "example.local", Password: "rahasia123", Packages: "htop",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	got, err := store.GetVM(ctx, detail.VM.VMID)
	if err != nil {
		t.Fatal(err)
	}
	if got.CloudInit == nil || got.CloudInit.Password != "rahasia123" || got.CloudInit.DNSDomain != "example.local" {
		t.Fatalf("cloud-init roundtrip meleset: %+v", got.CloudInit)
	}
	if got.CloudInit.User != "ubuntu" || got.CloudInit.IPConfig != "ip=10.0.0.5/24,gw=10.0.0.1" || got.CloudInit.Nameserver != "1.1.1.1" {
		t.Fatalf("field cloud-init lain berubah: %+v", got.CloudInit)
	}
}

func TestListVMNICUsage(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "nic.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	st, err := store.CreateStorage(ctx, "local", "dir", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mk := func(name string, nics []NewNIC) {
		if _, err := store.CreateVM(ctx, NewVM{
			Name: name, Cores: 1, MemoryMB: 512,
			Disks: []NewDisk{{StorageID: st.ID, Bus: "virtio", SizeGB: 1, Format: "qcow2"}},
			NICs:  nics,
		}); err != nil {
			t.Fatal(err)
		}
	}
	mk("vm-a", []NewNIC{{Bridge: "vmbr0"}, {Bridge: "vmbr1"}})
	mk("vm-b", []NewNIC{{Bridge: "vmbr0"}})
	mk("vm-c", nil) // tanpa NIC → absen dari hasil

	got, err := store.ListVMNICUsage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []VMNICUsage{
		{VMID: 100, Name: "vm-a", Bridge: "vmbr0"},
		{VMID: 101, Name: "vm-b", Bridge: "vmbr0"},
		{VMID: 100, Name: "vm-a", Bridge: "vmbr1"},
	}
	if len(got) != len(want) {
		t.Fatalf("jumlah baris %d, harap %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("baris %d: %+v, harap %+v", i, got[i], want[i])
		}
	}
}

// VM dari image impor (source_file_id pada disk non-ISO) harus mendapat
// cloud-init default berpaket qemu-guest-agent bila pemanggil tidak
// mengirim cloud-init — tanpa itu guest-agent tidak pernah terpasang
// dan info IP/hostname/OS guest selalu kosong (kasus nyata VM 103).
func TestCreateVMImportedImageDefaultsGuestAgent(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "vm-agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	st, err := store.CreateStorage(ctx, "local", "dir", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srcFile, err := store.AddStorageFile(ctx, StorageFile{StorageID: st.ID, Kind: "import", Filename: "cloud.img", SizeBytes: 123, SHA256: "uji"})
	if err != nil {
		t.Fatal(err)
	}
	srcID := srcFile.ID

	// Tanpa cloud-init sama sekali → default terisi.
	vm, err := store.CreateVM(ctx, NewVM{
		Name: "vm-impor", Cores: 1, MemoryMB: 512,
		Disks: []NewDisk{{StorageID: st.ID, Bus: "virtio", SizeGB: 4, Format: "qcow2", SourceFileID: srcID}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if vm.CloudInit == nil || vm.CloudInit.Packages != "qemu-guest-agent" || vm.CloudInit.IPConfig != "dhcp" {
		t.Fatalf("cloud-init default image impor: %+v", vm.CloudInit)
	}

	// Cloud-init eksplisit tanpa paket itu → ditambahi, field lain utuh.
	vm2, err := store.CreateVM(ctx, NewVM{
		Name: "vm-impor-2", Cores: 1, MemoryMB: 512,
		Disks:     []NewDisk{{StorageID: st.ID, Bus: "virtio", SizeGB: 4, Format: "qcow2", SourceFileID: srcID}},
		CloudInit: &VMCloudInit{User: "ubuntu"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if vm2.CloudInit == nil || vm2.CloudInit.User != "ubuntu" || vm2.CloudInit.Packages != "qemu-guest-agent" {
		t.Fatalf("cloud-init eksplisit harus ditambahi paket: %+v", vm2.CloudInit)
	}

	// Disk kosong baru (bukan impor) tanpa cloud-init → tetap tanpa baris
	// cloud-init (alur install ISO tidak diganggu).
	vm3, err := store.CreateVM(ctx, NewVM{
		Name: "vm-baru", Cores: 1, MemoryMB: 512,
		Disks: []NewDisk{{StorageID: st.ID, Bus: "virtio", SizeGB: 4, Format: "qcow2"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if vm3.CloudInit != nil {
		t.Fatalf("disk baru tanpa cloud-init harus tetap nil: %+v", vm3.CloudInit)
	}

	// ISO CD-ROM (bus ide, readonly) bukan image impor boot → tidak berubah.
	vm4, err := store.CreateVM(ctx, NewVM{
		Name: "vm-iso", Cores: 1, MemoryMB: 512,
		Disks: []NewDisk{{StorageID: st.ID, Bus: "ide", SizeGB: 1, Format: "raw", Readonly: true, SourceFileID: srcID}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if vm4.CloudInit != nil {
		t.Fatalf("CD-ROM ISO tidak boleh mendapat cloud-init default: %+v", vm4.CloudInit)
	}
}
