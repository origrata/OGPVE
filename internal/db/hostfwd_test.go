package db

import (
	"context"
	"testing"
)

// TestVMNICHostFwdRoundTrip mengunci persistensi field hostfwd NIC:
// dibuat via CreateVM, harus kembali utuh baik dari hasil create maupun GetVM.
func TestVMNICHostFwdRoundTrip(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	st, err := store.CreateStorage(ctx, "local", "dir", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	detail, err := store.CreateVM(ctx, NewVM{
		Name: "vm-fwd", Cores: 1, MemoryMB: 512,
		Disks: []NewDisk{{StorageID: st.ID, Bus: "virtio", SizeGB: 5, Format: "qcow2"}},
		NICs:  []NewNIC{{Bridge: "vmbr0", HostFwd: "2222:22,8006:80"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.NICs) != 1 || detail.NICs[0].HostFwd != "2222:22,8006:80" {
		t.Fatalf("hostfwd tidak persist saat create: %+v", detail.NICs)
	}
	got, err := store.GetVM(ctx, detail.VM.VMID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.NICs) != 1 || got.NICs[0].HostFwd != "2222:22,8006:80" {
		t.Fatalf("GetVM hostfwd hilang: %+v", got.NICs)
	}
}
