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

func mfaTestServer(t *testing.T) (http.Handler, *db.Store, []byte, int64, int64) {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "mfa-api.db"))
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
	viewerID := seed("viewer1", "viewer")
	key := []byte("01234567890123456789012345678901") // 32 byte untuk test
	srv := NewServer(store, "http://127.0.0.1:9", nil, nil)
	srv.SetMFAKey(key)
	return srv.Handler(), store, key, adminID, viewerID
}

func loginResp(t *testing.T, h http.Handler, username, password string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	rec := doJSON(t, h, nil, http.MethodPost, "/api/v1/auth/login",
		`{"username":"`+username+`","password":"`+password+`"}`)
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return rec, body
}

func TestMFAOptInFlow(t *testing.T) {
	h, store, _, adminID, viewerID := mfaTestServer(t)
	_ = adminID
	viewerPath := "/api/v1/users/" + itoa64(viewerID)

	// Default: viewer tanpa MFA bisa login sandi saja.
	viewerCookie := loginCookie(t, h, "viewer1", "sandi-viewer1-123")

	viewerAdmin := loginCookie(t, h, "admin", "sandi-admin-123")
	// Viewer tidak boleh enroll dirinya sendiri (hanya administrator).
	mustStatus(t, h, viewerCookie, http.MethodPost, viewerPath+"/mfa/enroll", "", http.StatusForbidden)

	// Admin enroll viewer -> secret sekali tampil, MFA belum aktif.
	rec := mustStatus(t, h, viewerAdmin, http.MethodPost, viewerPath+"/mfa/enroll", "", http.StatusOK)
	var enroll struct {
		Secret string `json:"secret_base32"`
		URI    string `json:"otpauth_uri"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &enroll); err != nil || enroll.Secret == "" || !strings.Contains(enroll.URI, "otpauth://totp/") {
		t.Fatalf("enroll: %s err=%v", rec.Body.String(), err)
	}
	// Masih pending: login sandi tetap jalan.
	_ = loginCookie(t, h, "viewer1", "sandi-viewer1-123")

	// Konfirmasi kode salah -> 401; kode benar oleh pemilik akun -> aktif + recovery codes.
	code, err := auth.GenerateTOTP(enroll.Secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	mustStatus(t, h, viewerCookie, http.MethodPost, viewerPath+"/mfa/confirm", `{"code":"000000"}`, http.StatusUnauthorized)
	rec = mustStatus(t, h, viewerCookie, http.MethodPost, viewerPath+"/mfa/confirm",
		`{"code":"`+code+`"}`, http.StatusOK)
	var confirmResp struct {
		MFAEnabled    bool     `json:"mfa_enabled"`
		RecoveryCodes []string `json:"recovery_codes"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &confirmResp)
	if !confirmResp.MFAEnabled || len(confirmResp.RecoveryCodes) != 8 {
		t.Fatalf("confirm: %s", rec.Body.String())
	}

	// Login sekarang dua langkah: sandi benar -> mfa_required tanpa cookie.
	rec, body := loginResp(t, h, "viewer1", "sandi-viewer1-123")
	if rec.Code != http.StatusOK || body["mfa_required"] != true {
		t.Fatalf("login MFA step1: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Set-Cookie") != "" {
		t.Fatal("belum boleh ada cookie sesi sebelum langkah MFA")
	}
	challengeID, _ := body["challenge_id"].(string)
	if challengeID == "" {
		t.Fatal("challenge_id kosong")
	}
	verify := func(code string) *httptest.ResponseRecorder {
		return doJSON(t, h, nil, http.MethodPost, "/api/v1/auth/mfa/verify",
			`{"challenge_id":"`+challengeID+`","code":"`+code+`"}`)
	}
	if rec := verify("000000"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("kode salah -> %d, harap 401", rec.Code)
	}
	code2, _ := auth.GenerateTOTP(enroll.Secret, time.Now())
	rec = verify(code2)
	if rec.Code != http.StatusOK {
		t.Fatalf("kode benar -> %d %s", rec.Code, rec.Body.String())
	}
	var sessionCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == SessionCookie {
			sessionCookie = c
		}
	}
	if sessionCookie == nil {
		t.Fatal("cookie sesi harus terbit sesudah MFA")
	}
	mustStatus(t, h, sessionCookie, http.MethodGet, "/api/v1/auth/me", "", http.StatusOK)

	// Recovery code sekali pakai.
	_, body = loginResp(t, h, "viewer1", "sandi-viewer1-123")
	challengeID, _ = body["challenge_id"].(string)
	rec = doJSON(t, h, nil, http.MethodPost, "/api/v1/auth/mfa/verify",
		`{"challenge_id":"`+challengeID+`","code":"`+confirmResp.RecoveryCodes[0]+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("recovery code -> %d %s", rec.Code, rec.Body.String())
	}
	_, body = loginResp(t, h, "viewer1", "sandi-viewer1-123")
	challengeID, _ = body["challenge_id"].(string)
	rec = doJSON(t, h, nil, http.MethodPost, "/api/v1/auth/mfa/verify",
		`{"challenge_id":"`+challengeID+`","code":"`+confirmResp.RecoveryCodes[0]+`"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("recovery code terpakai ulang -> %d, harap 401", rec.Code)
	}

	// Admin nonaktifkan MFA viewer -> login sandi saja lagi.
	mustStatus(t, h, viewerAdmin, http.MethodDelete, viewerPath+"/mfa", "", http.StatusOK)
	_ = loginCookie(t, h, "viewer1", "sandi-viewer1-123")

	// Server tanpa kunci: enroll ditolak 503.
	noKey := NewServer(store, "http://127.0.0.1:9", nil, nil).Handler()
	mustStatus(t, noKey, viewerAdmin, http.MethodPost, viewerPath+"/mfa/enroll", "", http.StatusServiceUnavailable)
}
