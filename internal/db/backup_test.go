package db

import (
	"context"
	"path/filepath"
	"testing"
)

func TestBackupLifecycle(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "backup.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	st, err := store.CreateStorage(ctx, "local", "dir", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	vm, err := store.CreateVM(ctx, NewVM{Name: "vm-backup", Cores: 1, MemoryMB: 512})
	if err != nil {
		t.Fatal(err)
	}

	b, err := store.CreateBackupRow(ctx, Backup{
		ID: "vzdump-100-20261216-abc123", VMID: vm.VM.VMID, VMName: vm.VM.Name, StorageID: st.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if b.Status != "running" {
		t.Fatalf("status awal = %s", b.Status)
	}
	if err := store.FinishBackup(ctx, b.ID, "success", "", 12345); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetBackup(ctx, b.ID)
	if err != nil || got.Status != "success" || got.SizeBytes != 12345 || got.FinishedAt == nil {
		t.Fatalf("sesudah finish: %+v err=%v", got, err)
	}
	list, err := store.ListBackupsByVM(ctx, vm.VM.VMID)
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %+v err=%v", list, err)
	}
	if err := store.DeleteBackupRow(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetBackup(ctx, b.ID); err == nil {
		t.Fatal("backup terhapus harus ErrNotFound")
	}
}
