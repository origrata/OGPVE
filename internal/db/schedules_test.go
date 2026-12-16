package db

import (
	"context"
	"path/filepath"
	"testing"
)

func TestBackupScheduleLifecycle(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "sched.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	st, err := store.CreateStorage(ctx, "local", "dir", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	vm, err := store.CreateVM(ctx, NewVM{Name: "vm-jadwal", Cores: 1, MemoryMB: 512})
	if err != nil {
		t.Fatal(err)
	}

	sched, err := store.CreateBackupSchedule(ctx, NewSchedule{
		VMID: vm.VM.VMID, StorageID: st.ID, CronExpr: "0 3 * * *", Keep: 3, Enabled: true,
		NextRunAt: "2000-01-01T00:00:00Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	if sched.VMID != vm.VM.VMID {
		t.Fatalf("VMID publik salah: %d != %d", sched.VMID, vm.VM.VMID)
	}

	due, err := store.ListDueSchedules(ctx, "2026-12-16T12:00:00Z")
	if err != nil || len(due) != 1 {
		t.Fatalf("due: %+v err=%v", due, err)
	}
	if err := store.UpdateBackupScheduleRun(ctx, sched.ID, "2026-12-16T12:00:00Z", "2026-12-17T03:00:00Z"); err != nil {
		t.Fatal(err)
	}
	due, _ = store.ListDueSchedules(ctx, "2026-12-16T12:00:00Z")
	if len(due) != 0 {
		t.Fatalf("jadwal tidak boleh due lagi: %+v", due)
	}

	list, err := store.ListSchedulesByVM(ctx, vm.VM.VMID)
	if err != nil || len(list) != 1 || list[0].NextRunAt == nil || *list[0].NextRunAt != "2026-12-17T03:00:00Z" {
		t.Fatalf("list: %+v err=%v", list, err)
	}
	// Hapus jadwal yang masih direferensikan arsip: arsip tetap ada, schedule_id NULL.
	backupRow, err := store.CreateBackupRow(ctx, Backup{
		ID: "vzdump-100-uji", VMID: vm.VM.VMID, VMName: vm.VM.Name, StorageID: st.ID, ScheduleID: &sched.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteBackupSchedule(ctx, sched.ID); err != nil {
		t.Fatal(err)
	}
	orphan, err := store.GetBackup(ctx, backupRow.ID)
	if err != nil || orphan.ScheduleID != nil {
		t.Fatalf("arsip sesudah jadwal dihapus: %+v err=%v", orphan, err)
	}
	if _, err := store.GetBackupSchedule(ctx, sched.ID); err == nil {
		t.Fatal("jadwal terhapus harus ErrNotFound")
	}
}
