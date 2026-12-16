package db

import (
	"context"
	"path/filepath"
	"testing"
)

func TestFirewallRulesLifecycle(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "fw.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	vm, err := store.CreateVM(ctx, NewVM{Name: "vm-fw", Cores: 1, MemoryMB: 512})
	if err != nil {
		t.Fatal(err)
	}
	r1, err := store.CreateFirewallRule(ctx, vm.VM.VMID, NewFirewallRule{
		Direction: "in", Action: "accept", Protocol: "tcp", DestPort: "22",
	})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := store.CreateFirewallRule(ctx, vm.VM.VMID, NewFirewallRule{
		Direction: "in", Action: "accept", Protocol: "tcp", DestPort: "443",
	})
	if err != nil {
		t.Fatal(err)
	}
	if r2.Position <= r1.Position {
		t.Fatalf("position tidak urut: %d -> %d", r1.Position, r2.Position)
	}
	if r1.VMID != vm.VM.VMID {
		t.Fatalf("VMID publik salah: %d", r1.VMID)
	}

	updated, err := store.UpdateFirewallRule(ctx, vm.VM.VMID, r1.ID, NewFirewallRule{
		Direction: "in", Action: "drop", Protocol: "tcp", DestPort: "22", Enabled: boolPtr(false),
	})
	if err != nil || updated.Action != "drop" || updated.Enabled {
		t.Fatalf("update: %+v err=%v", updated, err)
	}

	detail, err := store.SetVMFirewallEnabled(ctx, vm.VM.VMID, true)
	if err != nil || !detail.VM.FirewallEnabled {
		t.Fatalf("set enabled: %+v err=%v", detail.VM, err)
	}

	if err := store.DeleteFirewallRule(ctx, vm.VM.VMID, r1.ID); err != nil {
		t.Fatal(err)
	}
	rules, err := store.ListFirewallRules(ctx, vm.VM.VMID)
	if err != nil || len(rules) != 1 || rules[0].ID != r2.ID {
		t.Fatalf("list sesudah hapus: %+v err=%v", rules, err)
	}
}

func boolPtr(b bool) *bool { return &b }
