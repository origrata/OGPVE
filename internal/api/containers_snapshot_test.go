package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"ogpve/internal/db"
)

// enqueueViaAPI memanggil endpoint, memverifikasi tipe task, lalu menandai
// task selesai agar kunci resource ct:<id> bebas untuk panggilan berikutnya.
func enqueueViaAPI(t *testing.T, h http.Handler, store *db.Store, cookie *http.Cookie, method, path, body, wantType string) {
	t.Helper()
	rec := mustStatus(t, h, cookie, method, path, body, http.StatusAccepted)
	var task struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &task)
	if task.Type != wantType {
		t.Fatalf("%s %s: tipe task = %q (harap %q): %s", method, path, task.Type, wantType, rec.Body.String())
	}
	if err := store.FinishTask(context.Background(), task.ID, db.TaskSuccess, ""); err != nil {
		t.Fatalf("selesaikan task uji %s: %v", task.ID, err)
	}
}

func TestCTSnapshotAndCloneAPI(t *testing.T) {
	h, store, _ := rbacServer(t)
	ctx := context.Background()
	admin := loginCookie(t, h, "admin", "sandi-admin-123")
	viewer := loginCookie(t, h, "viewer1", "sandi-viewer1-123")

	ct, err := store.CreateContainer(ctx, db.NewContainer{Name: "ct-app", Distro: "alpine", Cores: 1, MemoryMB: 512})
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/containers/" + itoa64(int64(ct.CTID))

	// Viewer tidak boleh snapshot/clone (VM.Snapshot / VM.Clone).
	mustStatus(t, h, viewer, http.MethodPost, base+"/snapshots", `{"name":"s1"}`, http.StatusForbidden)
	mustStatus(t, h, viewer, http.MethodPost, base+"/clone", `{"name":"ct-app2"}`, http.StatusForbidden)

	// Nama snapshot tidak valid; container tidak ada.
	mustStatus(t, h, admin, http.MethodPost, base+"/snapshots", `{"name":"nama buruk!"}`, http.StatusBadRequest)
	mustStatus(t, h, admin, http.MethodPost, "/api/v1/containers/9999/snapshots", `{"name":"s1"}`, http.StatusNotFound)

	// Buat snapshot (202 + task benar), lalu nama sama -> 409 (baris uji disiapkan).
	enqueueViaAPI(t, h, store, admin, http.MethodPost, base+"/snapshots", `{"name":"sebelum-upgrade","description":"uji"}`, "ct.snapshot.create")
	if _, err := store.CreateCTSnapshot(ctx, ct.CTID, "lvl1", "snap0", ""); err != nil {
		t.Fatal(err)
	}
	mustStatus(t, h, admin, http.MethodPost, base+"/snapshots", `{"name":"lvl1"}`, http.StatusConflict)

	rec := mustStatus(t, h, admin, http.MethodGet, base+"/snapshots", "", http.StatusOK)
	var listResp struct {
		Snapshots []db.CTSnapshot `json:"snapshots"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if len(listResp.Snapshots) != 1 || listResp.Snapshots[0].Name != "lvl1" || listResp.Snapshots[0].LXCName != "snap0" {
		t.Fatalf("list snapshot: %s", rec.Body.String())
	}

	// Rollback snapshot tak dikenal -> 404; yang dikenal -> 202 ct.snapshot.rollback.
	mustStatus(t, h, admin, http.MethodPost, base+"/snapshots/tidakada/rollback", "", http.StatusNotFound)
	enqueueViaAPI(t, h, store, admin, http.MethodPost, base+"/snapshots/lvl1/rollback", "", "ct.snapshot.rollback")

	// Hapus snapshot -> 202 ct.snapshot.delete.
	enqueueViaAPI(t, h, store, admin, http.MethodDelete, base+"/snapshots/lvl1", "", "ct.snapshot.delete")

	// Clone: nama buruk 400, nama ganda 409, storage tujuan tak dikenal 400, valid 202.
	mustStatus(t, h, admin, http.MethodPost, base+"/clone", `{"name":"nama buruk"}`, http.StatusBadRequest)
	mustStatus(t, h, admin, http.MethodPost, base+"/clone", `{"name":"ct-app"}`, http.StatusConflict)
	mustStatus(t, h, admin, http.MethodPost, base+"/clone", `{"name":"ct-app2","target_storage_id":9999}`, http.StatusBadRequest)
	enqueueViaAPI(t, h, store, admin, http.MethodPost, base+"/clone", `{"name":"ct-app2"}`, "ct.clone")
}
