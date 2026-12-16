package db

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestTaskClaimFinishAndLogs(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	res := "node:local:inventory"

	if err := store.CreateTask(ctx, Task{ID: "UPID:a:1", Type: "node.inventory.refresh", ResourceKey: &res}); err != nil {
		t.Fatal(err)
	}
	// Kunci resource: task aktif kedua untuk resource yang sama harus ditolak.
	err := store.CreateTask(ctx, Task{ID: "UPID:a:2", Type: "node.inventory.refresh", ResourceKey: &res})
	if !errors.Is(err, ErrTaskLocked) {
		t.Fatalf("kunci resource: err=%v, harap ErrTaskLocked", err)
	}

	task, ok, err := store.ClaimNextTask(ctx, "node-1")
	if err != nil || !ok || task.ID != "UPID:a:1" || task.Status != TaskRunning {
		t.Fatalf("claim: %+v ok=%v err=%v", task, ok, err)
	}
	// Antrean kosong sekarang.
	if _, ok, _ := store.ClaimNextTask(ctx, "node-1"); ok {
		t.Fatal("claim kedua harus kosong")
	}

	if err := store.AppendTaskLog(ctx, task.ID, "info", "halo"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateTaskProgress(ctx, task.ID, 50); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishTask(ctx, task.ID, TaskSuccess, ""); err != nil {
		t.Fatal(err)
	}

	got, err := store.GetTask(ctx, task.ID)
	if err != nil || got.Status != TaskSuccess || got.ProgressPct != 100 || got.FinishedAt == nil {
		t.Fatalf("sesudah finish: %+v err=%v", got, err)
	}
	logs, err := store.TaskLogs(ctx, task.ID, 0)
	if err != nil || len(logs) != 1 || logs[0].Message != "halo" {
		t.Fatalf("logs: %+v err=%v", logs, err)
	}

	// Sesudah terminal, resource bebas lagi.
	if err := store.CreateTask(ctx, Task{ID: "UPID:a:3", Type: "node.inventory.refresh", ResourceKey: &res}); err != nil {
		t.Fatalf("resource harus bebas setelah terminal: %v", err)
	}
}

func TestFailStaleRunningTasksScopedToNode(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	other := "node-lain"
	for _, tc := range []dbTaskRow{
		{"UPID:s:1", "", "running"},
		{"UPID:s:2", other, "running"},
		{"UPID:s:3", "", "queued"},
	} {
		var nodeID *string
		if tc.node != "" {
			nodeID = &tc.node
		}
		if err := store.CreateTask(ctx, Task{ID: tc.id, Type: "uji", Status: tc.status, NodeID: nodeID}); err != nil {
			t.Fatal(err)
		}
	}
	n, err := store.FailStaleRunningTasks(ctx, "node-ini")
	if err != nil || n != 1 {
		t.Fatalf("stale = %d err=%v, harap 1 (hanya running tanpa node_id)", n, err)
	}
	got, _ := store.GetTask(ctx, "UPID:s:1")
	if got.Status != TaskError || got.FinishedAt == nil {
		t.Fatalf("task basi: %+v", got)
	}
	got2, _ := store.GetTask(ctx, "UPID:s:2")
	if got2.Status != TaskRunning {
		t.Fatalf("task node lain tidak boleh disentuh: %+v", got2)
	}
}

type dbTaskRow struct {
	id, node, status string
}

func TestRequestCancelQueuedIsImmediate(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	if err := store.CreateTask(ctx, Task{ID: "UPID:b:1", Type: "uji"}); err != nil {
		t.Fatal(err)
	}
	got, err := store.RequestCancel(ctx, "UPID:b:1")
	if err != nil || got.Status != TaskCancelled {
		t.Fatalf("cancel queued: %+v err=%v", got, err)
	}
	if _, ok, _ := store.ClaimNextTask(ctx, ""); ok {
		t.Fatal("task cancelled tidak boleh ter-claim")
	}
	if _, err := store.RequestCancel(ctx, "UPID:b:1"); !errors.Is(err, ErrTaskTerminal) {
		t.Fatalf("cancel terminal: err=%v harap ErrTaskTerminal", err)
	}
}
