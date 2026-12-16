package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ogpve/internal/auth"
	"ogpve/internal/db"
)

func bearerReq(method, path, token string, cookie *http.Cookie) *http.Request {
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	return req
}

func TestAPITokensFlow(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "tokens-api.db"))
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
	adminID := seed("admin", "administrator")
	viewerID := seed("viewer1", "viewer")
	h := NewServer(store, "http://127.0.0.1:9", nil, nil).Handler()
	admin := loginCookie(t, h, "admin", "sandi-admin-123")
	viewer := loginCookie(t, h, "viewer1", "sandi-viewer1-123")

	viewerTokens := "/api/v1/users/" + itoa64(viewerID) + "/tokens"

	// Viewer buat token sendiri.
	rec := doJSON(t, h, viewer, http.MethodPost, viewerTokens, `{"name":"ci","expires_in_days":30}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("buat token -> %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID    int64  `json:"id"`
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if !strings.HasPrefix(created.Token, "ogpve_") {
		t.Fatalf("format token: %s", rec.Body.String())
	}
	// Yang tersimpan hanya hash.
	stored, err := store.GetAPITokenByHash(ctx, auth.HashToken(created.Token))
	if err != nil {
		t.Fatal(err)
	}
	if stored.TokenHash == created.Token || strings.Contains(stored.TokenHash, created.Token) {
		t.Fatal("plaintext token bocor ke DB")
	}

	// Bearer murni (tanpa cookie): baca boleh, mutasi ditolak RBAC viewer.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, bearerReq(http.MethodGet, "/api/v1/vms", created.Token, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET dengan token -> %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, bearerReq(http.MethodPost, "/api/v1/vms", created.Token, nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST vm dengan token viewer -> %d, harap 403", rec.Code)
	}

	// Header Bearer tidak valid MENANG atas cookie valid (fail-closed).
	bad := bearerReq(http.MethodGet, "/api/v1/vms", "ogpve-sampah", viewer)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, bad)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bearer sampah + cookie valid -> %d, harap 401", rec.Code)
	}

	// Viewer tidak bisa membuat token untuk admin.
	adminTokens := "/api/v1/users/" + itoa64(adminID) + "/tokens"
	rec = doJSON(t, h, viewer, http.MethodPost, adminTokens, `{"name":"jahat"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer buat token admin -> %d, harap 403", rec.Code)
	}

	// Admin boleh membuat token untuk user lain.
	mustStatus(t, h, admin, http.MethodPost, viewerTokens, `{"name":"dari-admin"}`, http.StatusCreated)

	// Token kedaluwarsa ditolak.
	expiredRaw := "ogpve-expired-test-token"
	past := time.Now().Add(-time.Hour)
	if _, err := store.CreateAPIToken(ctx, viewerID, "kedaluwarsa", auth.HashToken(expiredRaw), &past); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, bearerReq(http.MethodGet, "/api/v1/vms", expiredRaw, nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("token expired -> %d, harap 401", rec.Code)
	}

	// Cabut token sendiri -> Bearer langsung tak berlaku.
	rec = doJSON(t, h, viewer, http.MethodDelete, viewerTokens+"/"+itoa64(created.ID), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("cabut token -> %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, bearerReq(http.MethodGet, "/api/v1/vms", created.Token, nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("token tercabut -> %d, harap 401", rec.Code)
	}
}
