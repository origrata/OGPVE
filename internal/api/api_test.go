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

// testServer membuat handler dengan satu user admin ter-seed (admin / benar).
func testServer(t *testing.T, agentURL string) http.Handler {
	t.Helper()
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
	return NewServer(store, agentURL, nil, nil).Handler()
}

func loginCookie(t *testing.T, h http.Handler, username, password string) *http.Cookie {
	t.Helper()
	body := strings.NewReader(`{"username":"` + username + `","password":"` + password + `"}`)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", body))
	if rec.Code != http.StatusOK {
		t.Fatalf("login %s -> %d %s", username, rec.Code, rec.Body.String())
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == SessionCookie {
			return c
		}
	}
	t.Fatal("cookie sesi tidak ada pada respons login")
	return nil
}

func authedRequest(method, path string, cookie *http.Cookie) *http.Request {
	req := httptest.NewRequest(method, path, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	return req
}

func TestLocalNodeInfoViaAgent(t *testing.T) {
	agentSrv := fakeAgent(t)
	defer agentSrv.Close()
	h := testServer(t, agentSrv.URL)

	// Tanpa login: 401.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/nodes/local/info", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("tanpa login -> %d, harap 401", rec.Code)
	}

	// Dengan sesi login: 200 dan isi dari agent.
	cookie := loginCookie(t, h, "admin", "benar")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/nodes/local/info", cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("dengan login -> %d body %s", rec.Code, rec.Body.String())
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

	h := testServer(t, deadURL)
	cookie := loginCookie(t, h, "admin", "benar")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/nodes/local/info", cookie))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status %d body %s, harap 502", rec.Code, rec.Body.String())
	}
}

func TestAuthFlow(t *testing.T) {
	h := testServer(t, "http://127.0.0.1:9")

	// Password salah -> 401, tanpa cookie.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
		strings.NewReader(`{"username":"admin","password":"salah"}`)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("password salah -> %d, harap 401", rec.Code)
	}

	// Login benar -> cookie; /me membalas user publik tanpa hash.
	cookie := loginCookie(t, h, "admin", "benar")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/auth/me", cookie))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"username":"admin"`) {
		t.Fatalf("/me -> %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "password_hash") || strings.Contains(rec.Body.String(), "$argon2id$") {
		t.Fatal("/me membocorkan hash kata sandi!")
	}

	// Logout -> sesi mati; /me berikutnya 401.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/auth/logout", cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("logout -> %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/auth/me", cookie))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("/me setelah logout -> %d, harap 401", rec.Code)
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
