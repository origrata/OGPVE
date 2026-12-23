package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"ogpve/internal/db"
)

func TestNetworkBridgeCreateDeleteEndpoints(t *testing.T) {
	h, _, _ := rbacServer(t)
	admin := loginCookie(t, h, "admin", "sandi-admin-123")
	operator := loginCookie(t, h, "operator1", "sandi-operator1-123")
	viewer := loginCookie(t, h, "viewer1", "sandi-viewer1-123")

	// Operator & viewer tidak punya Network.Modify → 403.
	mustStatus(t, h, operator, http.MethodPost, "/api/v1/networks/bridges",
		`{"name":"vmbr1","port":"wlp1s0"}`, http.StatusForbidden)
	mustStatus(t, h, viewer, http.MethodDelete, "/api/v1/networks/bridges/vmbr1", "", http.StatusForbidden)

	// Nama tidak cocok vmbr\d+ → 400. Port tidak aman → 400. Field asing → 400.
	mustStatus(t, h, admin, http.MethodPost, "/api/v1/networks/bridges",
		`{"name":"br0","port":"wlp1s0"}`, http.StatusBadRequest)
	mustStatus(t, h, admin, http.MethodPost, "/api/v1/networks/bridges",
		`{"name":"vmbr1","port":"wlp 1s0"}`, http.StatusBadRequest)
	mustStatus(t, h, admin, http.MethodPost, "/api/v1/networks/bridges",
		`{"name":"vmbr1","port":"wlp1s0","password":"rahasia"}`, http.StatusBadRequest)

	// Admin buat bridge → 202 task network.bridge.create dengan params persis.
	rec := mustStatus(t, h, admin, http.MethodPost, "/api/v1/networks/bridges",
		`{"name":"vmbr1","port":"wlp1s0","vlan_aware":true}`, http.StatusAccepted)
	var task db.Task
	if err := json.Unmarshal(rec.Body.Bytes(), &task); err != nil {
		t.Fatal(err)
	}
	if task.Type != "network.bridge.create" || task.Status != db.TaskQueued {
		t.Fatalf("task create: %+v", task)
	}
	if !strings.Contains(task.ParamsJSON, `"name":"vmbr1"`) || !strings.Contains(task.ParamsJSON, `"port":"wlp1s0"`) || !strings.Contains(task.ParamsJSON, `"vlan_aware":true`) {
		t.Fatalf("params task: %s", task.ParamsJSON)
	}
	if strings.Contains(task.ParamsJSON, "password") {
		t.Fatalf("params task tidak boleh memuat password: %s", task.ParamsJSON)
	}

	// Resource-lock: POST kedua nama sama saat task pertama aktif → 409.
	mustStatus(t, h, admin, http.MethodPost, "/api/v1/networks/bridges",
		`{"name":"vmbr1","port":"enp2s0f0"}`, http.StatusConflict)
	// DELETE nama sama saat task pertama aktif → 409 juga (resource yang sama).
	mustStatus(t, h, admin, http.MethodDelete, "/api/v1/networks/bridges/vmbr1", "", http.StatusConflict)

	// Nama invalid pada DELETE → 400.
	mustStatus(t, h, admin, http.MethodDelete, "/api/v1/networks/bridges/br0", "", http.StatusBadRequest)
}

func TestNetworkBridgeDeleteInUseByVMIs409(t *testing.T) {
	h, store, _ := rbacServer(t)
	ctx := context.Background()
	st, err := store.CreateStorage(ctx, "local", "dir", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	vm, err := store.CreateVM(ctx, db.NewVM{Name: "vm-pengguna", Cores: 1, MemoryMB: 512,
		Disks: []db.NewDisk{{StorageID: st.ID, SizeGB: 1, Format: "raw"}},
		NICs:  []db.NewNIC{{Bridge: "vmbr1"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	admin := loginCookie(t, h, "admin", "sandi-admin-123")
	rec := mustStatus(t, h, admin, http.MethodDelete, "/api/v1/networks/bridges/vmbr1", "", http.StatusConflict)
	if !strings.Contains(rec.Body.String(), "vmbr1") {
		t.Fatalf("pesan 409 harus menyebut bridge/VM: %s", rec.Body.String())
	}
	_ = vm
}
