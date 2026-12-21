package api

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"ogpve/internal/auth"
	"ogpve/internal/db"
)

// TestDeleteVMRefusesRunning mengunci bug: DELETE VM yang masih hidup (running/
// paused) harus 409 — mencegah proses QEMU yatim memegang port/disk setelah
// baris DB & berkas dihapus. VM stopped boleh dihapus (200).
func TestDeleteVMRefusesRunning(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	hash, err := auth.HashPassword("benar")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateUser(context.Background(), "admin", hash, "administrator"); err != nil {
		t.Fatal(err)
	}
	h := NewServer(store, "http://127.0.0.1:9", nil, nil).Handler()
	cookie := loginCookie(t, h, "admin", "benar")

	storagePath := filepath.Join(t.TempDir(), "pool")
	rec := doJSON(t, h, cookie, http.MethodPost, "/api/v1/storages",
		`{"name":"local","type":"dir","path":"`+storagePath+`"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("buat storage -> %d %s", rec.Code, rec.Body.String())
	}
	var st db.Storage
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms",
		`{"name":"vm-del","cores":1,"memory_mb":512,"disks":[{"storage_id":`+itoa64(st.ID)+`,"bus":"virtio","size_gb":1,"format":"raw"}]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create VM -> %d %s", rec.Code, rec.Body.String())
	}
	var detail db.VMDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	vmid := detail.VM.VMID
	del := func() int {
		return doJSON(t, h, cookie, http.MethodDelete, "/api/v1/vms/"+itoa64(int64(vmid)), "").Code
	}

	// running -> 409 (VM masih punya proses QEMU; jangan yatim-kan).
	if err := store.SetVMStatus(context.Background(), vmid, "running"); err != nil {
		t.Fatal(err)
	}
	if code := del(); code != http.StatusConflict {
		t.Fatalf("DELETE VM running -> %d, harap 409", code)
	}
	// paused juga masih hidup -> 409.
	if err := store.SetVMStatus(context.Background(), vmid, "paused"); err != nil {
		t.Fatal(err)
	}
	if code := del(); code != http.StatusConflict {
		t.Fatalf("DELETE VM paused -> %d, harap 409", code)
	}
	// stopped -> 200.
	if err := store.SetVMStatus(context.Background(), vmid, "stopped"); err != nil {
		t.Fatal(err)
	}
	if code := del(); code != http.StatusOK {
		t.Fatalf("DELETE VM stopped -> %d, harap 200", code)
	}
}
