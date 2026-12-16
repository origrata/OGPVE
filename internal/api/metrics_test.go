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

func TestVMMetricsEndpoint(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "metrics-api.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	hash, _ := auth.HashPassword("benar")
	if _, err := store.CreateUser(ctx, "admin", hash, "administrator"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateVM(ctx, db.NewVM{Name: "vm-metrik", Cores: 1, MemoryMB: 512}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := store.InsertMetric(ctx, db.Metric{VMID: 100, CPUPercent: float64(i * 25), DiskReadBytes: int64(i * 1000)}); err != nil {
			t.Fatal(err)
		}
	}
	h := NewServer(store, "http://127.0.0.1:9", nil, nil).Handler()
	cookie := loginCookie(t, h, "admin", "benar")

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/vms/100/metrics?limit=2", cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics -> %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		VMID   int         `json:"vmid"`
		Latest *db.Metric  `json:"latest"`
		Points []db.Metric `json:"points"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.VMID != 100 || len(resp.Points) != 2 || resp.Latest == nil || resp.Latest.CPUPercent != 50 {
		t.Fatalf("respons tidak sesuai: %+v", resp)
	}
	if !strings.Contains(rec.Body.String(), `"cpu_percent":50`) {
		t.Fatalf("cpu_percent hilang: %s", rec.Body.String())
	}

	// VM tidak ada -> 404
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/vms/999/metrics", cookie))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("VM hantu -> %d, harap 404", rec.Code)
	}
}
