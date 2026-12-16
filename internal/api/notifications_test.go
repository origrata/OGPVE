package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"ogpve/internal/auth"
	"ogpve/internal/db"
)

type receivedHook struct {
	event     string
	body      []byte
	signature string
}

func TestNotificationDispatcherAndCRUD(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "notify-api.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	hash, _ := auth.HashPassword("sandi-admin-123")
	if _, err := store.CreateUser(ctx, "admin", hash, "administrator"); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(store, "http://127.0.0.1:9", nil, nil)
	h := srv.Handler()
	admin := loginCookie(t, h, "admin", "sandi-admin-123")

	// Receiver webhook lokal.
	var mu sync.Mutex
	var received []receivedHook
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload struct {
			Event string `json:"event"`
		}
		_ = json.Unmarshal(body, &payload)
		mu.Lock()
		received = append(received, receivedHook{
			event: payload.Event, body: body, signature: r.Header.Get("X-Ogpve-Signature"),
		})
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer receiver.Close()

	// CRUD hook: validasi URL & event, secret tidak pernah tampil di list.
	mustStatus(t, h, admin, http.MethodPost, "/api/v1/notifications/hooks",
		`{"name":"x","url":"ftp://salah"}`, http.StatusBadRequest)
	mustStatus(t, h, admin, http.MethodPost, "/api/v1/notifications/hooks",
		`{"name":"x","url":"http://127.0.0.1/hook","events":"event.ngawur"}`, http.StatusBadRequest)

	rec := mustStatus(t, h, admin, http.MethodPost, "/api/v1/notifications/hooks",
		`{"name":"backup-hook","url":"`+receiver.URL+`/hook","events":"backup.completed","secret":"uji-secret"}`,
		http.StatusCreated)
	if strings.Contains(rec.Body.String(), "uji-secret") {
		t.Fatalf("secret bocor di respons: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"has_secret":true`) {
		t.Fatalf("has_secret harus true: %s", rec.Body.String())
	}
	var hook db.NotificationHook
	_ = json.Unmarshal(rec.Body.Bytes(), &hook)

	// Task backup selesai -> dispatch mengirim backup.completed dengan HMAC benar.
	if err := store.CreateTask(ctx, db.Task{ID: "UPID:uji:1:vm.backup", Type: "vm.backup", ParamsJSON: `{"vmid":100}`}); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishTask(ctx, "UPID:uji:1:vm.backup", db.TaskSuccess, ""); err != nil {
		t.Fatal(err)
	}
	srv.dispatchOnce(ctx)

	mu.Lock()
	got := append([]receivedHook(nil), received...)
	mu.Unlock()
	if len(got) != 1 || got[0].event != "backup.completed" {
		t.Fatalf("received: %+v", got)
	}
	mac := hmac.New(sha256.New, []byte("uji-secret"))
	mac.Write(got[0].body)
	if want := "sha256=" + hex.EncodeToString(mac.Sum(nil)); got[0].signature != want {
		t.Fatalf("signature salah: %s != %s", got[0].signature, want)
	}
	if !strings.Contains(string(got[0].body), `"type":"vm.backup"`) {
		t.Fatalf("payload task hilang: %s", got[0].body)
	}

	// Dispatch kedua: task sudah ter-claim, tidak ada pengiriman ulang.
	srv.dispatchOnce(ctx)
	mu.Lock()
	count := len(received)
	mu.Unlock()
	if count != 1 {
		t.Fatalf("pengiriman ganda: %d", count)
	}

	// Riwayat delivery tercatat dan bisa dibaca admin.
	rec = mustStatus(t, h, admin, http.MethodGet, "/api/v1/notifications/deliveries", "", http.StatusOK)
	if !strings.Contains(rec.Body.String(), "backup-hook") || !strings.Contains(rec.Body.String(), `"event":"backup.completed"`) {
		t.Fatalf("deliveries: %s", rec.Body.String())
	}
}
