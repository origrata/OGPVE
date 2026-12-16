package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"ogpve/internal/db"
)

func postTask(t *testing.T, h http.Handler, cookie *http.Cookie, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.AddCookie(cookie)
	h.ServeHTTP(rec, req)
	return rec
}

func TestTasksEnqueueListCancel(t *testing.T) {
	h := testServer(t, "http://127.0.0.1:9")
	cookie := loginCookie(t, h, "admin", "benar")

	// Tipe tak dikenal -> 400.
	rec := postTask(t, h, cookie, "/api/v1/tasks", `{"type":"tidak.ada"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("tipe asing -> %d %s", rec.Code, rec.Body.String())
	}

	// Antrekan refresh inventaris -> 202 queued, id gaya UPID.
	rec = postTask(t, h, cookie, "/api/v1/nodes/local/tasks/inventory-refresh", "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("enqueue -> %d %s", rec.Code, rec.Body.String())
	}
	var task db.Task
	if err := json.Unmarshal(rec.Body.Bytes(), &task); err != nil {
		t.Fatal(err)
	}
	if task.Status != db.TaskQueued || !strings.HasPrefix(task.ID, "UPID:") {
		t.Fatalf("task awal tidak sesuai: %+v", task)
	}

	// Kunci resource: antrean kedua untuk resource sama -> 409.
	rec = postTask(t, h, cookie, "/api/v1/nodes/local/tasks/inventory-refresh", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("enqueue dobel -> %d %s, harap 409", rec.Code, rec.Body.String())
	}

	// List memuat task itu.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/tasks", cookie))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), task.ID) {
		t.Fatalf("list -> %d %s", rec.Code, rec.Body.String())
	}

	// Cancel saat queued -> cancelled; cancel kedua -> 409 terminal.
	rec = postTask(t, h, cookie, "/api/v1/tasks/"+task.ID+"/cancel", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), db.TaskCancelled) {
		t.Fatalf("cancel -> %d %s", rec.Code, rec.Body.String())
	}
	rec = postTask(t, h, cookie, "/api/v1/tasks/"+task.ID+"/cancel", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("cancel terminal -> %d, harap 409", rec.Code)
	}

	// Tanpa login -> 401.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("list tanpa login -> %d, harap 401", rec.Code)
	}
}

func TestTaskStreamTerminalTask(t *testing.T) {
	agentSrv := fakeAgent(t)
	defer agentSrv.Close()
	h := testServer(t, agentSrv.URL)
	cookie := loginCookie(t, h, "admin", "benar")

	// Buat task lalu batalkan (terminal) agar stream langsung memberi snapshot akhir.
	rec := postTask(t, h, cookie, "/api/v1/nodes/local/tasks/inventory-refresh", "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("enqueue -> %d %s", rec.Code, rec.Body.String())
	}
	var task db.Task
	if err := json.Unmarshal(rec.Body.Bytes(), &task); err != nil {
		t.Fatal(err)
	}
	if rec := postTask(t, h, cookie, "/api/v1/tasks/"+task.ID+"/cancel", ""); rec.Code != http.StatusOK {
		t.Fatalf("cancel -> %d", rec.Code)
	}

	srv := httptest.NewServer(h)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/tasks/" + task.ID + "/stream"
	conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": {cookie.String()}},
	})
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.CloseNow()

	_, payload, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("baca snapshot: %v", err)
	}
	if !strings.Contains(string(payload), db.TaskCancelled) {
		t.Fatalf("snapshot tidak memuat status cancelled: %s", payload)
	}
	// Server menutup setelah snapshot terminal.
	if _, _, err := conn.Read(ctx); err == nil {
		t.Fatal("stream harus tertutup setelah task terminal")
	}
}
