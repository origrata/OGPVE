package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"ogpve/internal/db"
	"ogpve/internal/nodeinfo"
)

func fakeAgent(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(nodeinfo.Info{
			Hostname:      "node-uji",
			OSID:          "ubuntu",
			OSVersionID:   "26.04",
			KernelRelease: "7.0.0-48-generic",
			CPU:           nodeinfo.CPUInfo{Model: "Uji CPU", LogicalCores: 4},
			KVM:           nodeinfo.KVMInfo{Available: true, Device: "/dev/kvm"},
			CollectedAt:   "2026-12-16T00:00:00Z",
		})
	}))
}

func testServer(t *testing.T, agentURL string) http.Handler {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return NewServer(store, agentURL, nil).Handler()
}

func TestLocalNodeInfoViaAgent(t *testing.T) {
	agentSrv := fakeAgent(t)
	defer agentSrv.Close()

	rec := httptest.NewRecorder()
	testServer(t, agentSrv.URL).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/nodes/local/info", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	var info nodeinfo.Info
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Hostname != "node-uji" || info.OSVersionID != "26.04" || !info.KVM.Available {
		t.Fatalf("info tidak sesuai: %+v", info)
	}
}

func TestLocalNodeInfoAgentDownIs502(t *testing.T) {
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	deadURL := dead.URL
	dead.Close() // port sekarang menolak koneksi

	rec := httptest.NewRecorder()
	testServer(t, deadURL).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/nodes/local/info", nil))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status %d body %s, harap 502", rec.Code, rec.Body.String())
	}
}

func TestHealthReadyRoot(t *testing.T) {
	h := testServer(t, "http://127.0.0.1:9")
	for _, path := range []string{"/health", "/ready", "/"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s -> %d %s", path, rec.Code, rec.Body.String())
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/tidak-ada", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("rute liar -> %d, harap 404", rec.Code)
	}
}
