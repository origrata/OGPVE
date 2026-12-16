package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"ogpve/internal/db"
)

func TestGroupACLFlow(t *testing.T) {
	h, store, _ := rbacServer(t)
	ctx := context.Background()

	admin := loginCookie(t, h, "admin", "sandi-admin-123")
	viewer := loginCookie(t, h, "viewer1", "sandi-viewer1-123")

	users, err := store.ListUsers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var viewerID int64
	for _, u := range users {
		if u.Username == "viewer1" {
			viewerID = u.ID
		}
	}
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

	// Viewer tidak boleh membuat group.
	mustStatus(t, h, viewer, http.MethodPost, "/api/v1/groups", `{"name":"ops"}`, http.StatusForbidden)

	// Admin buat group + jadikan viewer anggota.
	rec := mustStatus(t, h, admin, http.MethodPost, "/api/v1/groups", `{"name":"ops"}`, http.StatusCreated)
	var group struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &group)
	mustStatus(t, h, admin, http.MethodPost, "/api/v1/groups",
		`{"name":"ops"}`, http.StatusConflict)
	mustStatus(t, h, admin, http.MethodPost, "/api/v1/groups/"+itoa64(group.ID)+"/members",
		`{"user_id":`+itoa64(viewerID)+`}`, http.StatusCreated)
	mustStatus(t, h, admin, http.MethodPost, "/api/v1/groups/"+itoa64(group.ID)+"/members",
		`{"user_id":`+itoa64(viewerID)+`}`, http.StatusConflict)

	// Grant operator pada group untuk /vms/100 saja.
	mustStatus(t, h, admin, http.MethodPost, "/api/v1/acl",
		`{"subject_type":"group","subject_id":`+itoa64(group.ID)+`,"path":"/vms/`+itoa64(int64(vm100.VM.VMID))+`","role":"operator"}`,
		http.StatusCreated)

	start := func(vmid int) int {
		rec := doJSON(t, h, viewer, http.MethodPost, "/api/v1/vms/"+itoa64(int64(vmid))+"/actions/start", "")
		return rec.Code
	}
	if code := start(vm100.VM.VMID); code != http.StatusAccepted {
		t.Fatalf("start vm100 via grant group = %d, harap 202", code)
	}
	if code := start(vm101.VM.VMID); code != http.StatusForbidden {
		t.Fatalf("start vm101 di luar grant = %d, harap 403", code)
	}

	// Keluarkan viewer dari group -> akses tertutup lagi.
	mustStatus(t, h, admin, http.MethodDelete,
		"/api/v1/groups/"+itoa64(group.ID)+"/members/"+itoa64(viewerID), "", http.StatusOK)
	if code := start(vm100.VM.VMID); code != http.StatusForbidden {
		t.Fatalf("start sesudah keluar group = %d, harap 403", code)
	}

	// Hapus group membersihkan grant-nya.
	mustStatus(t, h, admin, http.MethodDelete, "/api/v1/groups/"+itoa64(group.ID), "", http.StatusOK)
	grants, err := store.ListACLForSubject(ctx, "group", group.ID)
	if err != nil || len(grants) != 0 {
		t.Fatalf("grant group sesudah hapus: %+v err=%v", grants, err)
	}
}
