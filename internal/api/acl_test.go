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

func TestACLGrantScopedToPath(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "acl-api.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	seed := func(username, role string) int64 {
		hash, _ := auth.HashPassword("sandi-" + username + "-123")
		id, err := store.CreateUser(ctx, username, hash, role)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	seed("admin", "administrator")
	viewerID := seed("viewer1", "viewer")
	st, err := store.CreateStorage(ctx, "local", "dir", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	vm100, err := store.CreateVM(ctx, db.NewVM{Name: "vm-100", Cores: 1, MemoryMB: 512,
		Disks: []db.NewDisk{{StorageID: st.ID, SizeGB: 1, Format: "raw"}}})
	if err != nil {
		t.Fatal(err)
	}
	vm101, err := store.CreateVM(ctx, db.NewVM{Name: "vm-101", Cores: 1, MemoryMB: 512,
		Disks: []db.NewDisk{{StorageID: st.ID, SizeGB: 1, Format: "raw"}}})
	if err != nil {
		t.Fatal(err)
	}

	h := NewServer(store, "http://127.0.0.1:9", nil, nil).Handler()
	admin := loginCookie(t, h, "admin", "sandi-admin-123")
	viewer := loginCookie(t, h, "viewer1", "sandi-viewer1-123")

	start100 := "/api/v1/vms/" + itoa64(int64(vm100.VM.VMID)) + "/actions/start"
	start101 := "/api/v1/vms/" + itoa64(int64(vm101.VM.VMID)) + "/actions/start"

	// Tanpa grant: viewer tidak bisa start VM mana pun.
	mustStatus(t, h, viewer, http.MethodPost, start100, "", http.StatusForbidden)

	// Admin beri grant operator HANYA di /vms/100.
	rec := mustStatus(t, h, admin, http.MethodPost, "/api/v1/acl",
		`{"subject_id":`+itoa64(viewerID)+`,"path":"/vms/`+itoa64(int64(vm100.VM.VMID))+`","role":"operator"}`,
		http.StatusCreated)
	var grant db.ACLGrant
	_ = json.Unmarshal(rec.Body.Bytes(), &grant)
	if grant.ID == 0 {
		t.Fatalf("grant respons: %s", rec.Body.String())
	}
	// Duplikat -> 409; path buruk -> 400.
	mustStatus(t, h, admin, http.MethodPost, "/api/v1/acl",
		`{"subject_id":`+itoa64(viewerID)+`,"path":"/vms/`+itoa64(int64(vm100.VM.VMID))+`","role":"operator"}`,
		http.StatusConflict)
	mustStatus(t, h, admin, http.MethodPost, "/api/v1/acl",
		`{"subject_id":`+itoa64(viewerID)+`,"path":"vms-tanpa-slash","role":"operator"}`,
		http.StatusBadRequest)

	// Viewer kini bisa start VM100 (PowerMgmt via grant) tetapi BUKAN VM101,
	// dan tetap tidak bisa menghapus VM100 (operator tidak punya VM.Delete).
	mustStatus(t, h, viewer, http.MethodPost, start100, "", http.StatusAccepted)
	mustStatus(t, h, viewer, http.MethodPost, start101, "", http.StatusForbidden)
	mustStatus(t, h, viewer, http.MethodDelete, "/api/v1/vms/"+itoa64(int64(vm100.VM.VMID)), "", http.StatusForbidden)

	// Hapus grant: akses start VM100 tertutup lagi — tapi task start yang tadi
	// masih queued memegang kunci resource vm:100, jadi enqueue harus 409 locked
	// bila lolos privilege... privilege ditolak duluan (403) sebelum lock.
	mustStatus(t, h, admin, http.MethodDelete, "/api/v1/acl/"+itoa64(grant.ID), "", http.StatusOK)
	mustStatus(t, h, viewer, http.MethodPost, start100, "", http.StatusForbidden)
}
