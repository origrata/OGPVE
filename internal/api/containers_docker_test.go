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

func TestContainerDockerValidation(t *testing.T) {
	h := testServer(t, "http://127.0.0.1:9")
	cookie := loginCookie(t, h, "admin", "benar")
	post := func(body string) *httptest.ResponseRecorder {
		return doJSON(t, h, cookie, http.MethodPost, "/api/v1/containers", body)
	}
	cases := []struct {
		name string
		body string
		code int
	}{
		{"tanpa image", `{"name":"ct-a","runtime":"docker"}`, http.StatusBadRequest},
		{"image tak valid", `{"name":"ct-a","runtime":"docker","docker_image":"---jahat"}`, http.StatusBadRequest},
		{"port tak valid", `{"name":"ct-a","runtime":"docker","docker_image":"busybox:latest","docker_ports":"abc"}`, http.StatusBadRequest},
		{"env tak valid", `{"name":"ct-a","runtime":"docker","docker_image":"busybox:latest","docker_env":"TANPAEQUAL"}`, http.StatusBadRequest},
		{"restart tak dikenal", `{"name":"ct-a","runtime":"docker","docker_image":"busybox:latest","docker_restart":"terbang"}`, http.StatusBadRequest},
		{"command bukan array", `{"name":"ct-a","runtime":"docker","docker_image":"busybox:latest","docker_command":"sleep infinity"}`, http.StatusBadRequest},
		{"runtime tak dikenal", `{"name":"ct-a","runtime":"oci","docker_image":"busybox"}`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		if rec := post(tc.body); rec.Code != tc.code {
			t.Fatalf("%s -> %d, harap %d (%s)", tc.name, rec.Code, tc.code, rec.Body.String())
		}
	}

	rec := post(`{"name":"ct-docker-ok","runtime":"docker","docker_image":"busybox:latest","docker_env":"UJI=ok","docker_ports":"18080:80","docker_command":"[\"sleep\",\"infinity\"]","cores":1,"memory_mb":512}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("create docker valid -> %d %s", rec.Code, rec.Body.String())
	}
	var tk db.Task
	if err := json.Unmarshal(rec.Body.Bytes(), &tk); err != nil {
		t.Fatal(err)
	}
	if tk.Type != "ct.create" {
		t.Fatalf("tipe task = %q", tk.Type)
	}
}

func TestContainerDockerSnapshotCloneLogsGuards(t *testing.T) {
	// Agent palsu untuk logs docker.
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/containers/201/logs" {
			w.Write([]byte(`{"logs":"halo log\n"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer agent.Close()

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
	h := NewServer(store, agent.URL, nil, nil).Handler()
	cookie := loginCookie(t, h, "admin", "benar")

	// Baris dibuat langsung (agent ct.create tidak berjalan di test ini).
	if _, err := store.CreateContainer(context.Background(), db.NewContainer{Name: "ct-lxc", Distro: "ubuntu"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateContainer(context.Background(), db.NewContainer{
		Name: "ct-docker", Runtime: "docker", DockerImage: "busybox:latest", Cores: 1, MemoryMB: 128,
	}); err != nil {
		t.Fatal(err)
	}

	if rec := doJSON(t, h, cookie, http.MethodPost, "/api/v1/containers/201/snapshots", `{"name":"s1"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("snapshot docker -> %d, harap 400 (%s)", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, cookie, http.MethodPost, "/api/v1/containers/201/clone", `{"name":"ct-clone"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("clone docker -> %d, harap 400 (%s)", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, cookie, http.MethodGet, "/api/v1/containers/200/logs", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("logs pada LXC -> %d, harap 400", rec.Code)
	}
	rec := doJSON(t, h, cookie, http.MethodGet, "/api/v1/containers/201/logs?tail=50", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("logs docker -> %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Logs string `json:"logs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Logs != "halo log\n" {
		t.Fatalf("isi logs salah: %+v err=%v", out, err)
	}
}
