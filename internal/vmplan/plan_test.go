package vmplan

import (
	"testing"

	"ogpve/internal/db"
)

// TestBuildPassesHostFwdToNIC mengunci plumbing hostfwd dari db.VMNIC ke
// qemu.NIC saat perakitan config (tanpa ini, field tak pernah sampai ke generator).
func TestBuildPassesHostFwdToNIC(t *testing.T) {
	detail := db.VMDetail{
		VM:   db.VM{VMID: 100, Name: "fwd", Cores: 1, MemoryMB: 512},
		NICs: []db.VMNIC{{Model: "virtio-net-pci", Bridge: "vmbr0", HostFwd: "2222:22,8006:80"}},
	}
	cfg, err := Build(detail, map[int64]db.Storage{}, Options{NetMode: "user"})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.NICs) != 1 || cfg.NICs[0].HostFwd != "2222:22,8006:80" {
		t.Fatalf("HostFwd tidak diteruskan ke qemu.NIC: %+v", cfg.NICs)
	}
}
