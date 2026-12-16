package task

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"ogpve/internal/db"
)

func testStore(t *testing.T) *db.Store {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "worker.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func waitStatus(t *testing.T, store *db.Store, id string, want string) db.Task {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		got, err := store.GetTask(context.Background(), id)
		if err == nil && got.Status == want {
			return got
		}
		time.Sleep(50 * time.Millisecond)
	}
	got, _ := store.GetTask(context.Background(), id)
	t.Fatalf("status task = %q, harap %q", got.Status, want)
	return got
}

func TestWorkerCompletesTaskWithLogs(t *testing.T) {
	store := testStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	worker := &Worker{
		Store: store,
		Handlers: map[string]Handler{
			"uji.sukses": func(tc *Context) error {
				tc.Log("langkah satu")
				tc.Progress(50)
				tc.Log("langkah dua")
				tc.Progress(100)
				return nil
			},
		},
		PollInterval: 20 * time.Millisecond,
	}
	go worker.Run(ctx)

	id := NewID("uji", "uji.sukses")
	if err := store.CreateTask(ctx, db.Task{ID: id, Type: "uji.sukses"}); err != nil {
		t.Fatal(err)
	}
	got := waitStatus(t, store, id, db.TaskSuccess)
	if got.ProgressPct != 100 {
		t.Fatalf("progress = %d", got.ProgressPct)
	}
	logs, _ := store.TaskLogs(context.Background(), id, 0)
	if len(logs) != 2 {
		t.Fatalf("logs = %+v", logs)
	}
}

func TestWorkerHandlerError(t *testing.T) {
	store := testStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	worker := &Worker{
		Store:        store,
		PollInterval: 20 * time.Millisecond,
		Handlers: map[string]Handler{
			"uji.gagal": func(tc *Context) error { return errors.New("meledak disengaja") },
		},
	}
	go worker.Run(ctx)

	id := NewID("uji", "uji.gagal")
	if err := store.CreateTask(ctx, db.Task{ID: id, Type: "uji.gagal"}); err != nil {
		t.Fatal(err)
	}
	got := waitStatus(t, store, id, db.TaskError)
	if got.Error != "meledak disengaja" {
		t.Fatalf("error = %q", got.Error)
	}
}

func TestWorkerCooperativeCancel(t *testing.T) {
	store := testStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	started := make(chan struct{})
	worker := &Worker{
		Store:        store,
		PollInterval: 20 * time.Millisecond,
		Handlers: map[string]Handler{
			"uji.lambat": func(tc *Context) error {
				close(started)
				<-tc.Ctx().Done()
				return tc.Ctx().Err()
			},
		},
	}
	go worker.Run(ctx)

	id := NewID("uji", "uji.lambat")
	if err := store.CreateTask(ctx, db.Task{ID: id, Type: "uji.lambat"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("handler tidak mulai")
	}
	if _, err := store.RequestCancel(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, store, id, db.TaskCancelled)
}

func TestWorkerUnknownTypeBecomesError(t *testing.T) {
	store := testStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	worker := &Worker{Store: store, PollInterval: 20 * time.Millisecond, Handlers: map[string]Handler{}}
	go worker.Run(ctx)

	id := NewID("uji", "tipe.tidak.ada")
	if err := store.CreateTask(ctx, db.Task{ID: id, Type: "tipe.tidak.ada"}); err != nil {
		t.Fatal(err)
	}
	got := waitStatus(t, store, id, db.TaskError)
	if got.Error == "" {
		t.Fatal("error untuk tipe tak dikenal harus terisi")
	}
}
