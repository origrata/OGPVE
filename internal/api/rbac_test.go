package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"ogpve/internal/auth"
	"ogpve/internal/db"
)

func rbacServer(t *testing.T) (http.Handler, *db.Store, int64) {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "rbac.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	seed := func(username, role string) int64 {
		hash, _ := auth.HashPassword("sandi-" + username + "-123")
		id, err := store.CreateUser(ctx, username, hash, role)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	adminID := seed("admin", "administrator")
	seed("operator1", "operator")
	seed("viewer1", "viewer")
	h := NewServer(store, "http://127.0.0.1:9", nil, nil).Handler()
	return h, store, adminID
}

func mustStatus(t *testing.T, h http.Handler, cookie *http.Cookie, method, path, body string, want int) *httptest.ResponseRecorder {
	t.Helper()
	rec := doJSON(t, h, cookie, method, path, body)
	if rec.Code != want {
		t.Fatalf("%s %s -> %d (harap %d): %s", method, path, rec.Code, want, rec.Body.String())
	}
	return rec
}

func TestRBACRolesAndAudit(t *testing.T) {
	h, store, adminID := rbacServer(t)
	ctx := context.Background()
	st, err := store.CreateStorage(ctx, "local", "dir", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	storageID := itoa64(st.ID)

	admin := loginCookie(t, h, "admin", "sandi-admin-123")
	operator := loginCookie(t, h, "operator1", "sandi-operator1-123")
	viewer := loginCookie(t, h, "viewer1", "sandi-viewer1-123")

	// Viewer: baca boleh, mutasi tidak.
	mustStatus(t, h, viewer, http.MethodGet, "/api/v1/vms", "", http.StatusOK)
	mustStatus(t, h, viewer, http.MethodPost, "/api/v1/vms",
		`{"name":"vm-viewer","cores":1,"memory_mb":512,"disks":[{"storage_id":`+storageID+`,"size_gb":1,"format":"raw"}]}`,
		http.StatusForbidden)
	mustStatus(t, h, viewer, http.MethodPost, "/api/v1/users",
		`{"username":"penjahat","password":"sandi-penjahat-123","role":"administrator"}`,
		http.StatusForbidden)

	// Operator: buat VM boleh, hapus VM & kelola user tidak.
	rec := mustStatus(t, h, operator, http.MethodPost, "/api/v1/vms",
		`{"name":"vm-operator","cores":1,"memory_mb":512,"disks":[{"storage_id":`+storageID+`,"size_gb":1,"format":"raw"}]}`,
		http.StatusCreated)
	var detail db.VMDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	vmPath := "/api/v1/vms/" + itoa64(int64(detail.VM.VMID))
	mustStatus(t, h, operator, http.MethodDelete, vmPath, "", http.StatusForbidden)
	mustStatus(t, h, operator, http.MethodPost, "/api/v1/users",
		`{"username":"terlarang","password":"sandi-terlarang-123"}`, http.StatusForbidden)
	// Operator boleh start (task terantrekan; tidak ada agent di test ini)
	mustStatus(t, h, operator, http.MethodPost, vmPath+"/actions/start", "", http.StatusAccepted)

	// Admin: kelola user; guard diri sendiri & admin terakhir.
	rec = mustStatus(t, h, admin, http.MethodPost, "/api/v1/users",
		`{"username":"viewer2","password":"sandi-viewer2-123","role":"viewer"}`, http.StatusCreated)
	var created db.PublicUser
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	mustStatus(t, h, admin, http.MethodPost, "/api/v1/users",
		`{"username":"viewer2","password":"sandi-viewer2-123","role":"viewer"}`, http.StatusConflict)
	mustStatus(t, h, admin, http.MethodPut, "/api/v1/users/"+itoa64(adminID),
		`{"role":"viewer"}`, http.StatusForbidden) // ubah role sendiri
	rec = mustStatus(t, h, admin, http.MethodPut, "/api/v1/users/"+itoa64(created.ID),
		`{"role":"operator"}`, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"role":"operator"`) {
		t.Fatalf("role tidak berubah: %s", rec.Body.String())
	}

	// Audit: memuat login, kegagalan 403 viewer, dan pembuatan VM operator.
	rec = mustStatus(t, h, admin, http.MethodGet, "/api/v1/audit?limit=100", "", http.StatusOK)
	body := rec.Body.String()
	for _, want := range []string{"auth.login", "viewer1", "POST /api/v1/vms", "operator1"} {
		if !strings.Contains(body, want) {
			t.Fatalf("audit tidak memuat %q:\n%s", want, body)
		}
	}
	if !strings.Contains(body, `"result":"failure"`) {
		t.Fatalf("audit harus memuat entri kegagalan (403 viewer):\n%s", body)
	}
	// Viewer boleh membaca audit log (Sys.Audit), tetapi tidak daftar user.
	mustStatus(t, h, viewer, http.MethodGet, "/api/v1/audit", "", http.StatusOK)
	mustStatus(t, h, viewer, http.MethodGet, "/api/v1/users", "", http.StatusForbidden)
}
