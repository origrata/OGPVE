package db

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
)

func TestOpenMigrateIdempotentAndUpsert(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "test.db") // folder induk belum ada: Open harus membuat
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Migrasi kedua kali harus no-op (idempotent).
	if err := store.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate ulang: %v", err)
	}

	if err := store.UpsertNode(context.Background(), "node-1", "http://127.0.0.1:8081", `{"hostname":"node-1"}`); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertNode(context.Background(), "node-1", "http://127.0.0.1:8081", `{"hostname":"node-1","cpu":{}}`); err != nil {
		t.Fatal(err)
	}

	var n int
	if err := store.DB.QueryRow(`SELECT COUNT(*) FROM nodes WHERE hostname='node-1'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("baris nodes = %d, harap 1 (upsert)", n)
	}
}

// API+agent start bersamaan membuka DB yang sama (kasus nyata M5 live test):
// semua Open konkuren harus akhirnya berhasil (retry), tidak ada yang exit.
func TestOpenConcurrentSameFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "race.db")
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			store, err := Open(path)
			if err != nil {
				errs <- err
				return
			}
			_ = store.Close()
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("Open konkuren gagal: %v", err)
	}
}
