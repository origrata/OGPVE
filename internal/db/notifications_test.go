package db

import (
	"context"
	"path/filepath"
	"testing"
)

func TestClaimFinishedTasksOnce(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "notify.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	if err := store.CreateTask(ctx, Task{ID: "UPID:n:1", Type: "vm.backup"}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateTask(ctx, Task{ID: "UPID:n:2", Type: "vm.start"}); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishTask(ctx, "UPID:n:1", TaskSuccess, ""); err != nil {
		t.Fatal(err)
	}
	// UPID:n:2 tetap queued — tidak boleh ter-claim.

	claimed, err := store.ClaimFinishedTasks(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(claimed) != 1 || claimed[0].ID != "UPID:n:1" || claimed[0].NotifiedAt == nil {
		t.Fatalf("claimed: %+v", claimed)
	}
	again, err := store.ClaimFinishedTasks(ctx, 10)
	if err != nil || len(again) != 0 {
		t.Fatalf("claim kedua harus kosong: %+v err=%v", again, err)
	}
}
