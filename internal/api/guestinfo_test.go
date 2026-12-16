package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"ogpve/internal/auth"
	"ogpve/internal/db"
)

func TestGuestInfoEndpoint(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "guest-api.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	hash, _ := auth.HashPassword("benar")
	if _, err := store.CreateUser(ctx, "admin", hash, "administrator"); err != nil {
		t.Fatal(err)
	}
	vm, err := store.CreateVM(ctx, db.NewVM{Name: "vm-guest", Cores: 1, MemoryMB: 512})
	if err != nil {
		t.Fatal(err)
	}
	h := NewServer(store, "http://127.0.0.1:9", nil, nil).Handler()
	cookie := loginCookie(t, h, "admin", "benar")
	url := "/api/v1/vms/" + itoa64(int64(vm.VM.VMID)) + "/guest-info"

	// Belum ada cache: available=false, bukan error.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authedRequest(http.MethodGet, url, cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("guest-info kosong -> %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Available bool `json:"available"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Available {
		t.Fatal("sebelum collector mengisi, available harus false")
	}

	// Isi cache seperti collector, lalu endpoint menyajikannya.
	if err := store.UpsertGuestInfo(ctx, db.GuestInfo{
		VMID: vm.VM.VMID, Hostname: "vm-guest", OSName: "Ubuntu 26.04 LTS",
		Interfaces: []db.GuestInterface{{Name: "eth0", IPs: []string{"10.0.2.15"}}},
	}); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, authedRequest(http.MethodGet, url, cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("guest-info terisi -> %d %s", rec.Code, rec.Body.String())
	}
	if !resp.Available {
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	}
	if !resp.Available {
		t.Fatalf("available harus true: %s", rec.Body.String())
	}
}
