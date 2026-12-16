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

func TestFirewallRulesAPIAndToggle(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "fw-api.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	hash, _ := auth.HashPassword("sandi-admin-123")
	if _, err := store.CreateUser(ctx, "admin", hash, "administrator"); err != nil {
		t.Fatal(err)
	}
	hash2, _ := auth.HashPassword("sandi-viewer1-123")
	if _, err := store.CreateUser(ctx, "viewer1", hash2, "viewer"); err != nil {
		t.Fatal(err)
	}
	vm, err := store.CreateVM(ctx, db.NewVM{Name: "vm-fw", Cores: 1, MemoryMB: 512})
	if err != nil {
		t.Fatal(err)
	}
	h := NewServer(store, "http://127.0.0.1:9", nil, nil).Handler()
	admin := loginCookie(t, h, "admin", "sandi-admin-123")
	viewer := loginCookie(t, h, "viewer1", "sandi-viewer1-123")
	base := "/api/v1/vms/" + itoa64(int64(vm.VM.VMID)) + "/firewall"

	// Validasi: port untuk protocol all ditolak; source tidak valid ditolak.
	mustStatus(t, h, admin, http.MethodPost, base+"/rules",
		`{"direction":"in","action":"accept","protocol":"all","dest_port":"22"}`, http.StatusBadRequest)
	mustStatus(t, h, admin, http.MethodPost, base+"/rules",
		`{"direction":"in","action":"accept","protocol":"tcp","source":"bukan-ip","dest_port":"22"}`, http.StatusBadRequest)

	// Viewer tidak boleh menambah aturan (VM.Config.Network).
	mustStatus(t, h, viewer, http.MethodPost, base+"/rules",
		`{"direction":"in","action":"accept","protocol":"tcp","dest_port":"22"}`, http.StatusForbidden)

	rec := mustStatus(t, h, admin, http.MethodPost, base+"/rules",
		`{"direction":"in","action":"accept","protocol":"tcp","source":"10.0.0.0/24","dest_port":"22","comment":"ssh kantor"}`,
		http.StatusCreated)
	var rule db.FirewallRule
	_ = json.Unmarshal(rec.Body.Bytes(), &rule)
	if rule.ID == 0 || rule.VMID != vm.VM.VMID {
		t.Fatalf("rule: %s", rec.Body.String())
	}

	rec = mustStatus(t, h, admin, http.MethodGet, base+"/rules", "", http.StatusOK)
	var listResp struct {
		Rules           []db.FirewallRule `json:"rules"`
		FirewallEnabled bool              `json:"firewall_enabled"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if len(listResp.Rules) != 1 || listResp.FirewallEnabled {
		t.Fatalf("list: %s", rec.Body.String())
	}

	// Toggle aktif: 202 + task vm.firewall terantrekan.
	rec = mustStatus(t, h, admin, http.MethodPost, base, `{"enabled":true}`, http.StatusAccepted)
	var toggleResp struct {
		FirewallEnabled bool     `json:"firewall_enabled"`
		Task            *db.Task `json:"task"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &toggleResp)
	if !toggleResp.FirewallEnabled || toggleResp.Task == nil || toggleResp.Task.Type != "vm.firewall" {
		t.Fatalf("toggle: %s", rec.Body.String())
	}

	// Hapus aturan.
	mustStatus(t, h, admin, http.MethodDelete, base+"/rules/"+itoa64(rule.ID), "", http.StatusOK)
	rec = mustStatus(t, h, admin, http.MethodGet, base+"/rules", "", http.StatusOK)
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if len(listResp.Rules) != 0 {
		t.Fatalf("rules sesudah hapus: %s", rec.Body.String())
	}
}
